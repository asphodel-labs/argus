package tui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/glamour/v2"
	"charm.land/glamour/v2/styles"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/asphodel-labs/argus/internal/keymap"
	"github.com/asphodel-labs/argus/internal/model"
)

// Detailer loads the detail of one PR. gh.Client implements it.
type Detailer interface {
	PRDetail(ctx context.Context, owner, repo string, n int) (model.PR, error)
}

// detailLoadedMsg carries the result of one PRDetail call.
type detailLoadedMsg struct {
	id  string
	pr  model.PR
	err error
	// at is the start time of the call.
	at time.Time
}

type detailSummary struct {
	updatedAt    time.Time
	inMergeQueue bool
}

// detailEntry is one cached detail.
type detailEntry struct {
	pr model.PR
	at time.Time
}

// detailItem is one foldable block of the conversation: a review thread, a
// PR comment, or a review with a body.
type detailItem struct {
	key  string
	kind itemKind
	// line is the index of the header line in the content lines.
	line int
}

// itemKind is the kind of a detail item.
type itemKind int

// The kinds of detail items.
const (
	itemThread itemKind = iota
	itemComment
	itemReview
)

// detailTab is a tab of the detail pane.
type detailTab int

// The tabs of the detail pane, in tab bar order.
const (
	tabOverview detailTab = iota
	tabDiscussions
	tabCI
	tabCount
)

// detailPane is the state of the detail pane: the cache, the selected PR,
// the tab, the scroll position, the current item, and the folds.
type detailPane struct {
	me     string
	now    func() time.Time
	styles Styles

	cache   map[string]detailEntry
	loading map[string]bool
	errs    map[string]error
	// Summary at the start of the last detail request for each PR.
	fetchedFor map[string]detailSummary

	sel    model.PR
	hasSel bool

	// tab is the shown tab. It stays when the selected PR changes.
	tab detailTab

	// height is the number of content lines. The tab bar is one more line
	// above them.
	width, height int
	offset        int
	// cur is the index of the current item, or -1.
	cur int
	// folds holds the fold state that the user set with za. Without an
	// entry, a resolved thread is folded and all other items are open.
	folds map[string]bool

	// compose is the inline reply box, or nil. composeEnd is the index of
	// the last line of the box in the content lines, or -1.
	compose    *composeBox
	composeEnd int

	// The content lines and the items for the width. dirty asks for a new
	// layout.
	lines []string
	items []detailItem
	dirty bool

	// The Glamour renderer for glamourWidth, and the last rendered body.
	renderer     *glamour.TermRenderer
	glamourWidth int
	bodyKey      string
	bodyOut      string
}

func newDetailPane(me string, now func() time.Time, st Styles) detailPane {
	if now == nil {
		now = time.Now
	}
	return detailPane{
		me: me, now: now, styles: st,
		cache: map[string]detailEntry{}, loading: map[string]bool{}, errs: map[string]error{},
		fetchedFor: map[string]detailSummary{}, folds: map[string]bool{},
		cur: -1, width: 20, height: 1, dirty: true,
	}
}

func (d *detailPane) setSize(width, height int) {
	if width != d.width {
		d.dirty = true
	}
	d.width, d.height = max(width, 1), max(height-1, 1)
	d.clamp()
}

// entry returns the cached detail of the selected PR.
func (d *detailPane) entry() (detailEntry, bool) {
	if !d.hasSel {
		return detailEntry{}, false
	}
	e, ok := d.cache[d.sel.ID]
	return e, ok
}

// selectPR makes pr the selected PR. A new selection starts at the top
// with no current item.
func (d *detailPane) selectPR(pr model.PR) {
	if !d.hasSel || d.sel.ID != pr.ID {
		d.offset, d.cur = 0, -1
		d.dirty = true
	}
	d.sel, d.hasSel = pr, true
}

// setTab shows tab t from its top. On the Discussions tab the current item
// stays current, and its header is on the screen.
func (d *detailPane) setTab(t detailTab) {
	d.tab = t
	d.offset = 0
	d.dirty = true
	d.layout()
	if t == tabDiscussions && d.cur >= 0 && d.cur < len(d.items) {
		d.offset = d.items[d.cur].line
		d.clamp()
	}
}

// stepTab shows the next (dir 1) or previous (dir -1) tab, with wrap
// around. The Discussions tab gives the focus to the detail pane, and the
// other tabs give it to the list pane.
func (m *Model) stepTab(dir int) {
	t := (m.detail.tab + detailTab(dir) + tabCount) % tabCount
	m.detail.setTab(t)
	m.focus = FocusList
	if t == tabDiscussions {
		m.focus = FocusDetail
	}
}

// stepPR moves the list cursor to the next (dir 1) or previous (dir -1) PR
// row and opens the PR at once. Without such a row nothing changes.
func (m *Model) stepPR(dir int) tea.Cmd {
	l := &m.list
	for i := l.cursor + dir; i >= 0 && i < len(l.rows); i += dir {
		if l.rows[i].kind == rowPR {
			l.setCursor(i)
			return m.openPR(l.rows[i].pr)
		}
	}
	return nil
}

// needsFetch reports whether the selected PR needs a PRDetail call. An
// open (opened true) needs one if the cache has no entry. This includes a
// PR whose last call failed. Otherwise refresh on a newer summary or
// a change in queue membership.
func (d *detailPane) needsFetch(opened bool) bool {
	id := d.sel.ID
	if d.loading[id] {
		return false
	}
	if _, cached := d.cache[id]; opened && !cached {
		return true
	}
	last, fetched := d.fetchedFor[id]
	return fetched && (d.sel.UpdatedAt.After(last.updatedAt) || d.sel.IsInMergeQueue != last.inMergeQueue)
}

// loaded stores the result of a PRDetail call.
func (d *detailPane) loaded(msg detailLoadedMsg) {
	delete(d.loading, msg.id)
	if msg.err != nil {
		d.errs[msg.id] = msg.err
	} else {
		delete(d.errs, msg.id)
		d.cache[msg.id] = detailEntry{pr: msg.pr, at: msg.at}
	}
	if d.hasSel && d.sel.ID == msg.id {
		d.dirty = true
	}
}

// openPR shows pr in the detail pane and marks its row in the list. It
// starts a PRDetail call if the cache has no entry. A second open of the
// shown PR keeps the view and retries a failed call.
func (m *Model) openPR(pr model.PR) tea.Cmd {
	d := &m.detail
	d.selectPR(pr)
	m.list.opened = pr.ID
	if m.detailer == nil || !d.needsFetch(true) {
		return nil
	}
	return m.fetchDetail(pr)
}

// autoLoadMsg comes when the auto load delay for the PR with ID id ends.
type autoLoadMsg struct{ id string }

// followCursor shows the PR under the list cursor in the detail pane when
// the cursor moves to a new PR. It sends no PRDetail call. For an uncached
// PR it starts the auto load timer, and the pane shows "Press enter to
// load." until the timer ends. On a section, group, or footer row the
// pane keeps the last PR. When the cursor leaves a PR row, the marks of
// that PR clear.
func (m *Model) followCursor() tea.Cmd {
	pr, ok := m.list.Selected()
	id := ""
	if ok {
		id = pr.ID
	}
	if id == m.cursorID {
		return nil
	}
	if m.cursorID != "" {
		delete(m.list.marks, m.cursorID)
	}
	m.cursorID = id
	if !ok {
		return nil
	}
	m.detail.selectPR(pr)
	m.list.opened = pr.ID
	if m.autoLoadDelay <= 0 || m.detailer == nil || !m.detail.needsFetch(true) {
		return nil
	}
	return tea.Tick(m.autoLoadDelay, func(time.Time) tea.Msg { return autoLoadMsg{id: id} })
}

// autoLoad loads the PR with ID id if the list cursor is still on it.
func (m *Model) autoLoad(id string) tea.Cmd {
	if id != m.cursorID || !m.detail.hasSel || m.detail.sel.ID != id {
		return nil
	}
	return m.openPR(m.detail.sel)
}

// dropCache clears the cached details, the errors, and the summaries of the
// last calls. It keeps the running calls, so that their results fill the
// cache. It reports whether the shown PR had a cached detail and no running
// call.
func (d *detailPane) dropCache() bool {
	reload := false
	if d.hasSel {
		_, cached := d.cache[d.sel.ID]
		reload = cached && !d.loading[d.sel.ID]
	}
	clear(d.cache)
	clear(d.errs)
	clear(d.fetchedFor)
	d.dirty = true
	return reload
}

// dropEntries is dropCache for the PRs with the IDs ids only. It reports
// whether the shown PR is one of them and had a cached detail and no
// running call.
func (d *detailPane) dropEntries(ids []string) bool {
	reload := false
	for _, id := range ids {
		if d.hasSel && d.sel.ID == id {
			_, cached := d.cache[id]
			reload = cached && !d.loading[id]
			d.dirty = true
		}
		delete(d.cache, id)
		delete(d.errs, id)
		delete(d.fetchedFor, id)
	}
	return reload
}

// reloadShown starts a PRDetail call for the shown PR with its summary from
// the snapshot. A PR that left the snapshot keeps its last summary.
func (m *Model) reloadShown() tea.Cmd {
	if m.detailer == nil || !m.detail.hasSel {
		return nil
	}
	pr, ok := m.list.findPR(m.detail.sel.ID)
	if !ok {
		pr = m.detail.sel
	}
	m.detail.sel = pr
	return m.fetchDetail(pr)
}

// syncDetail gives the opened PR the newest summary from the snapshot. It
// refreshes the detail when needed. A PR that left the snapshot keeps its last summary.
func (m *Model) syncDetail() tea.Cmd {
	d := &m.detail
	if !d.hasSel {
		return nil
	}
	pr, ok := m.list.findPR(d.sel.ID)
	if !ok {
		return nil
	}
	d.sel = pr
	if m.detailer == nil || !d.needsFetch(false) {
		return nil
	}
	return m.fetchDetail(pr)
}

// fetchDetail starts a PRDetail call for pr.
func (m *Model) fetchDetail(pr model.PR) tea.Cmd {
	d := &m.detail
	id := pr.ID
	d.loading[id] = true
	d.fetchedFor[id] = detailSummary{updatedAt: pr.UpdatedAt, inMergeQueue: pr.IsInMergeQueue}
	ctx, det, at := m.ctx, m.detailer, d.now()
	return func() tea.Msg {
		p, err := det.PRDetail(ctx, pr.Repo.Owner, pr.Repo.Name, pr.Number)
		return detailLoadedMsg{id: id, pr: p, err: err, at: at}
	}
}

// handleDetailAction runs an action of the focused detail pane. On the
// Discussions tab, down and up move the current item. On the other tabs,
// they move the list cursor.
func (m *Model) handleDetailAction(a keymap.Action) tea.Cmd {
	d := &m.detail
	d.layout()
	switch a {
	case keymap.ActNextSection, keymap.ActPrevSection:
		return m.handleListAction(a)
	case keymap.ActDown, keymap.ActUp:
		if d.tab != tabDiscussions {
			return m.handleListAction(a)
		}
		if a == keymap.ActDown {
			d.jumpItem(1)
		} else {
			d.jumpItem(-1)
		}
	case keymap.ActTop:
		d.offset = 0
	case keymap.ActBottom:
		d.offset = len(d.lines)
	case keymap.ActHalfPageDown:
		d.offset += max(d.height/2, 1)
	case keymap.ActHalfPageUp:
		d.offset -= max(d.height/2, 1)
	case keymap.ActPageDown:
		d.offset += max(d.height, 1)
	case keymap.ActPageUp:
		d.offset -= max(d.height, 1)
	case keymap.ActToggleFold, keymap.ActSelect:
		d.toggleFold()
		return nil
	case keymap.ActLoad:
		if d.hasSel {
			return m.openPR(d.sel)
		}
		return nil
	default:
		return nil
	}
	d.clamp()
	d.followScroll()
	return nil
}

// followScroll keeps the current item on the screen after a scroll. If the
// header of the current item left the screen, the item at the top of the
// screen becomes current: the last item whose header is at or above the
// offset, else the first item whose header is on the screen. Without such
// an item, the current item does not change.
func (d *detailPane) followScroll() {
	if len(d.items) == 0 {
		return
	}
	top, bottom := d.offset, d.offset+d.height
	if d.cur >= 0 && d.cur < len(d.items) {
		if l := d.items[d.cur].line; l >= top && l < bottom {
			return
		}
	}
	cur := -1
	for i, it := range d.items {
		if it.line > top {
			break
		}
		cur = i
	}
	if cur < 0 && d.items[0].line < bottom {
		cur = 0
	}
	if cur < 0 || cur == d.cur {
		return
	}
	// The marker of the current item is drawn in layout.
	d.cur = cur
	d.dirty = true
	d.layout()
}

// clamp keeps the offset inside the content.
func (d *detailPane) clamp() {
	d.offset = max(min(d.offset, len(d.lines)-d.height), 0)
}

// jumpItem makes the next (dir 1) or previous (dir -1) item current and
// scrolls its header to the top.
func (d *detailPane) jumpItem(dir int) {
	if len(d.items) == 0 {
		return
	}
	d.cur = max(min(d.cur+dir, len(d.items)-1), 0)
	d.dirty = true
	d.layout()
	d.offset = d.items[d.cur].line
}

// toggleFold folds or opens the current item. The header of the item stays
// visible.
func (d *detailPane) toggleFold() {
	if d.cur < 0 || d.cur >= len(d.items) {
		return
	}
	it := d.items[d.cur]
	d.folds[it.key] = !d.isFolded(it.key)
	d.dirty = true
	d.layout()
	if it.line < d.offset {
		d.offset = it.line
	}
	d.clamp()
}

// isFolded returns the fold state of an item. Without a user choice, every
// item starts folded. A thread with the inline box is always open.
func (d *detailPane) isFolded(key string) bool {
	if c := d.compose; c != nil && c.key == key && d.hasSel && d.sel.ID == c.prID {
		return false
	}
	if f, ok := d.folds[key]; ok {
		return f
	}
	return true
}

// tabBar returns the tab bar line. The counts show when the detail is
// loaded.
func (d *detailPane) tabBar() string {
	st := d.styles
	names := []string{"Overview", "Discussions", "CI"}
	if e, ok := d.entry(); ok {
		names[tabDiscussions] += fmt.Sprintf(" (%d)", discussionCount(e.pr))
		names[tabCI] += fmt.Sprintf(" (%d)", len(e.pr.Checks))
	}
	parts := make([]string, len(names))
	for i, n := range names {
		style := st.Muted
		if detailTab(i) == d.tab {
			style = st.Title
		}
		parts[i] = style.Render(n)
	}
	return ansi.Truncate(strings.Join(parts, "  "), d.width, "…")
}

// discussionCount returns the number of threads, PR comments, and reviews
// with a body of pr.
func discussionCount(pr model.PR) int {
	n := len(pr.Threads) + len(pr.Comments)
	for _, r := range pr.Reviews {
		if hasConversationBody(r) {
			n++
		}
	}
	return n
}

// hasConversationBody reports whether the review shows in the
// conversation: it has a body and it is not pending.
func hasConversationBody(r model.Review) bool {
	return strings.TrimSpace(r.Body) != "" && r.State != "PENDING"
}

// view renders the tab bar and the visible lines for the inner width and
// height.
func (d *detailPane) view() string {
	st := d.styles
	if !d.hasSel {
		return st.Muted.Render("No PR open. Move the cursor to a PR in the list.")
	}
	return d.tabBar() + "\n" + d.body()
}

// body renders the visible content lines of the tab, or the load state.
func (d *detailPane) body() string {
	st := d.styles
	d.layout()
	if _, ok := d.entry(); !ok {
		ref := d.sel.Repo.FullName() + "#" + strconv.Itoa(d.sel.Number)
		if err := d.errs[d.sel.ID]; err != nil {
			return strings.Join([]string{
				st.Error.Render(ansi.Truncate("Cannot load "+ref, d.width, "…")),
				ansi.Wrap(firstLine(err.Error()), d.width, ""),
				st.Muted.Render(ansi.Truncate("Press enter on the PR to retry.", d.width, "…")),
			}, "\n")
		}
		if d.loading[d.sel.ID] {
			return st.Muted.Render(ansi.Truncate("Loading "+ref+"…", d.width, "…"))
		}
		return st.Muted.Render(ansi.Truncate(ref+"  Press enter to load.", d.width, "…"))
	}
	end := min(d.offset+d.height, len(d.lines))
	out := make([]string, 0, end-d.offset)
	for _, line := range d.lines[d.offset:end] {
		out = append(out, ansi.Truncate(line, d.width, "…"))
	}
	return strings.Join(out, "\n")
}

// layout makes the content lines of the cached detail for the width.
func (d *detailPane) layout() {
	if !d.dirty {
		return
	}
	d.dirty = false
	d.lines, d.items = nil, nil
	e, ok := d.entry()
	if !ok {
		d.clamp()
		return
	}
	b := &detailBuilder{d: d, width: d.width}
	d.composeEnd = -1
	b.build(e.pr)
	d.lines, d.items = b.lines, b.items
	// Only the Discussions tab has items. The current item stays while
	// another tab shows.
	if d.tab == tabDiscussions && d.cur >= len(d.items) {
		d.cur = len(d.items) - 1
	}
	d.clamp()
}

// renderBody renders the description with Glamour. On a Glamour error it
// returns the plain text.
func (d *detailPane) renderBody(pr model.PR, width int) string {
	key := pr.ID + "\x00" + strconv.Itoa(width) + "\x00" + pr.Body
	if key == d.bodyKey {
		return d.bodyOut
	}
	out := ansi.Wrap(pr.Body, width, "")
	if d.renderer == nil || d.glamourWidth != width {
		r, err := glamour.NewTermRenderer(glamour.WithStandardStyle(styles.DarkStyle), glamour.WithWordWrap(width))
		if err == nil {
			d.renderer, d.glamourWidth = r, width
		}
	}
	if d.renderer != nil && d.glamourWidth == width {
		if r, err := d.renderer.Render(pr.Body); err == nil {
			out = strings.Trim(r, "\n")
		}
	}
	d.bodyKey, d.bodyOut = key, out
	return out
}

// detailBuilder collects the content lines of one PR.
type detailBuilder struct {
	d     *detailPane
	width int
	lines []string
	items []detailItem
}

func (b *detailBuilder) add(lines ...string) {
	for _, l := range lines {
		b.lines = append(b.lines, strings.Split(strings.ReplaceAll(l, "\r", ""), "\n")...)
	}
}

// wrap adds text wrapped to the width, with indent spaces before each line.
func (b *detailBuilder) wrap(text string, indent int) {
	pad := strings.Repeat(" ", indent)
	for _, l := range strings.Split(ansi.Wrap(strings.ReplaceAll(text, "\r", ""), max(b.width-indent, 1), ""), "\n") {
		b.lines = append(b.lines, pad+l)
	}
}

// build adds the content lines of the shown tab.
func (b *detailBuilder) build(pr model.PR) {
	switch b.d.tab {
	case tabDiscussions:
		b.discussions(pr)
	case tabCI:
		b.checks(pr)
	default:
		b.overview(pr)
	}
}

// overview adds the title, the status, the update time, the labels, the
// reviews, the people, the merge state, the stack, and the description.
func (b *detailBuilder) overview(pr model.PR) {
	st := b.d.styles
	b.wrap(st.Title.Render(pr.Title), 0)
	status := model.DeriveStatus(pr, b.d.me)
	ss := st.Status[status]
	b.add(ss.Render(status.Icon()+" "+status.String()) + st.Muted.Render(fmt.Sprintf(" · %s#%d · %s · into %s",
		pr.Repo.FullName(), pr.Number, pr.Author.Login, pr.BaseRef)))
	b.add(updatedLine(pr.UpdatedAt, b.d.now()))
	if len(pr.Labels) > 0 {
		b.add("Labels: " + strings.Join(pr.Labels, ", "))
	}
	b.add("Reviews: " + b.reviewsLine(pr))
	if line := peopleLine(pr); line != "" {
		b.add(line)
	}
	merge := b.mergeLine(pr)
	if pr.IsInMergeQueue && status != model.StatusInMergeQueue {
		merge += " · " + st.Status[model.StatusInMergeQueue].Render(model.StatusInMergeQueue.String())
	}
	b.add("Merge: " + merge)
	b.stack(pr)
	b.add("", st.Title.Render("Description"))
	if strings.TrimSpace(pr.Body) == "" {
		b.add(st.Muted.Render("No description."))
	} else {
		b.add(b.d.renderBody(pr, b.width))
	}
}

// updatedLine returns "Updated <age> (<YYYY-MM-DD HH:MM>)" in local time.
func updatedLine(at, now time.Time) string {
	return "Updated " + age(now.Sub(at)) + " (" + at.Local().Format("2006-01-02 15:04") + ")"
}

// discussions adds the threads, unresolved first, and the conversation.
func (b *detailBuilder) discussions(pr model.PR) {
	st := b.d.styles
	title := fmt.Sprintf("Threads (%d)", len(pr.Threads))
	if pr.ThreadCount > len(pr.Threads) {
		title = fmt.Sprintf("Threads (%d of %d)", len(pr.Threads), pr.ThreadCount)
	}
	b.add(st.Title.Render(title))
	if len(pr.Threads) == 0 {
		b.add(st.Muted.Render("No review threads."))
	}
	// Unresolved threads first. The GitHub order stays inside each group.
	threads := slices.Clone(pr.Threads)
	slices.SortStableFunc(threads, func(a, b model.Thread) int {
		switch {
		case a.IsResolved == b.IsResolved:
			return 0
		case a.IsResolved:
			return 1
		default:
			return -1
		}
	})
	for _, t := range threads {
		b.item(t.ID, itemThread, b.threadHead(t), func() {
			b.hunk(t.Hunk)
			for _, c := range t.Comments {
				b.comment(c.Author.Login, c.CreatedAt, c.Body, c.Reactions)
			}
			b.composer(pr, t.ID)
		})
	}
	b.conversation(pr)
}

// threadHead returns the header of a thread: the location, the state, the
// comment count, and, while the thread is folded, the author, the age, and
// the first line of the last comment. An open state mark has the needs reply
// color when the thread waits for me.
func (b *detailBuilder) threadHead(t model.Thread) string {
	st := b.d.styles
	head := threadRef(t)
	if t.Outdated {
		head += st.Muted.Render(" · outdated")
	}
	state, style := "●", st.Muted
	switch {
	case t.IsResolved:
		state = "✓ resolved"
	case t.WaitsFor(b.d.me):
		style = st.Status[model.StatusNeedsReply]
	}
	count := fmt.Sprintf(" · %d comments", len(t.Comments))
	if len(t.Comments) == 1 {
		count = " · 1 comment"
	}
	head += "  " + style.Render(state) + st.Muted.Render(count)
	if last := t.LastComment(); last != nil && b.d.isFolded(t.ID) {
		head += b.preview(last.Author.Login, last.CreatedAt, last.Body)
	}
	return head
}

// hunkLines is the number of diff hunk lines that an open thread shows.
const hunkLines = 4

// hunk adds the last hunkLines lines of the diff hunk, without the @@ line,
// with the added lines green and the removed lines red.
func (b *detailBuilder) hunk(h string) {
	if strings.TrimSpace(h) == "" {
		return
	}
	st := b.d.styles
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(h, "\r", ""), "\n"), "\n")
	lines = lines[max(len(lines)-hunkLines, 0):]
	for _, l := range lines {
		if strings.HasPrefix(l, "@@") {
			continue
		}
		style := st.Muted
		switch {
		case strings.HasPrefix(l, "+"):
			style = st.MarkGood
		case strings.HasPrefix(l, "-"):
			style = st.MarkBad
		}
		b.add("   " + style.Render(strings.ReplaceAll(l, "\t", "    ")))
	}
}

// preview returns " · author age ago: first line" for a folded header.
func (b *detailBuilder) preview(author string, at time.Time, body string) string {
	out := b.d.styles.Muted.Render(" · " + authorName(author) + " " + age(b.d.now().Sub(at)) + " ago")
	if line := firstText(body); line != "" {
		out += ": " + line
	}
	return out
}

// authorName returns the login, or "ghost" for a deleted user.
func authorName(login string) string {
	if login == "" {
		return "ghost"
	}
	return login
}

// firstText returns the first line of text that is not empty, trimmed.
func firstText(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return ""
}

// item adds a foldable block: the header line and, if the block is open,
// the content from body.
func (b *detailBuilder) item(key string, kind itemKind, head string, body func()) {
	st := b.d.styles
	folded := b.d.isFolded(key)
	arrow := "▾"
	if folded {
		arrow = "▸"
	}
	marker := " "
	if len(b.items) == b.d.cur {
		marker = st.Title.Render("›")
	}
	b.items = append(b.items, detailItem{key: key, kind: kind, line: len(b.lines)})
	b.add(marker + arrow + " " + head)
	if !folded {
		body()
	}
}

// comment adds the author line, the wrapped body, and the reactions of one
// thread comment.
func (b *detailBuilder) comment(author string, at time.Time, body string, reactions []model.Reaction) {
	st := b.d.styles
	line := "   " + lipgloss.NewStyle().Bold(true).Render(authorName(author))
	b.add(line + st.Muted.Render(" · "+age(b.d.now().Sub(at))+" ago"))
	b.commentBody(body, reactions)
}

// commentBody adds the wrapped body and the reactions of one comment.
func (b *detailBuilder) commentBody(body string, reactions []model.Reaction) {
	if strings.TrimSpace(body) != "" {
		b.wrap(body, 5)
	}
	if len(reactions) > 0 {
		parts := make([]string, 0, len(reactions))
		for _, r := range reactions {
			parts = append(parts, fmt.Sprintf("%s %d", reactionEmoji(r.Content), r.Count))
		}
		b.add("     " + b.d.styles.Muted.Render(strings.Join(parts, "  ")))
	}
}

// conversation adds the PR comments and the reviews with a body, in time
// order.
func (b *detailBuilder) conversation(pr model.PR) {
	st := b.d.styles
	type entry struct {
		key, author, verb, body string
		kind                    itemKind
		at                      time.Time
		reactions               []model.Reaction
	}
	var entries []entry
	for _, c := range pr.Comments {
		entries = append(entries, entry{key: c.ID, kind: itemComment, author: c.Author.Login, verb: "commented", body: c.Body, at: c.CreatedAt, reactions: c.Reactions})
	}
	for _, r := range pr.Reviews {
		if !hasConversationBody(r) {
			continue
		}
		entries = append(entries, entry{key: r.ID, kind: itemReview, author: r.Author.Login, verb: "reviewed: " + reviewWord(r.State), body: r.Body, at: r.SubmittedAt})
	}
	slices.SortStableFunc(entries, func(a, b entry) int { return a.at.Compare(b.at) })

	b.add("", st.Title.Render(fmt.Sprintf("Conversation (%d)", len(entries))))
	if len(entries) == 0 {
		b.add(st.Muted.Render("No comments."))
	}
	for _, e := range entries {
		head := authorName(e.author) + " " + e.verb + st.Muted.Render(" · "+age(b.d.now().Sub(e.at))+" ago")
		if line := firstText(e.body); line != "" && b.d.isFolded(e.key) {
			head += ": " + line
		}
		b.item(e.key, e.kind, head, func() { b.commentBody(e.body, e.reactions) })
	}
	b.composer(pr, composeConversation)
}

// reviewsLine returns the review state of each reviewer. An approval or a
// change request stays until the same reviewer approves, asks for changes,
// or GitHub dismisses the review. A comment alone counts only if the
// reviewer has no other state. A pending review is not shown.
func (b *detailBuilder) reviewsLine(pr model.PR) string {
	st := b.d.styles
	var order []string
	state := map[string]string{}
	for _, r := range pr.Reviews {
		login := r.Author.Login
		if login == "" || r.State == "PENDING" {
			continue
		}
		prev, seen := state[login]
		if !seen {
			order = append(order, login)
		}
		if r.State == "COMMENTED" && seen && prev != "COMMENTED" {
			continue
		}
		state[login] = r.State
	}
	if len(order) == 0 {
		return st.Muted.Render("none")
	}
	parts := make([]string, 0, len(order))
	for _, login := range order {
		s := state[login]
		var text string
		switch s {
		case "APPROVED":
			text = st.Status[model.StatusApproved].Render("✓ " + login)
		case "CHANGES_REQUESTED":
			text = st.Status[model.StatusChangesRequested].Render("✎ " + login)
		default:
			text = st.Muted.Render(login + " (" + reviewWord(s) + ")")
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, ", ")
}

// stack adds the stack of the PR: one line for each PR of the stack in
// position order, with a mark on this PR. Without the entries it adds only
// the position.
func (b *detailBuilder) stack(pr model.PR) {
	s := pr.Stack
	if !s.InStack() {
		return
	}
	st := b.d.styles
	b.add(fmt.Sprintf("Stack %d: %d of %d", s.Number, s.Position, s.Size))
	for _, e := range s.Entries {
		mark := "  "
		text := fmt.Sprintf("%d #%d %s", e.Position, e.Number, e.Title)
		if e.Number == pr.Number {
			mark = st.Title.Render("› ")
			text = st.Title.Render(text)
		}
		if e.State != "" && e.State != "OPEN" {
			text += " " + st.Muted.Render(strings.ToLower(e.State))
		}
		b.add("  " + mark + text)
	}
}

// peopleLine returns "Reviewers: … · Assignees: …" with the requested
// reviewers and the assignees of the PR. It leaves out an empty part, and
// it returns "" if both parts are empty.
func peopleLine(pr model.PR) string {
	var parts []string
	if len(pr.RequestedReviewers) > 0 {
		parts = append(parts, "Reviewers: "+actorLogins(pr.RequestedReviewers))
	}
	if len(pr.Assignees) > 0 {
		parts = append(parts, "Assignees: "+actorLogins(pr.Assignees))
	}
	return strings.Join(parts, " · ")
}

func (b *detailBuilder) mergeLine(pr model.PR) string {
	st := b.d.styles
	var text string
	switch pr.Mergeable {
	case model.MergeableYes:
		text = st.Status[model.StatusApproved].Render("✓ mergeable")
	case model.MergeableConflicting:
		text = st.Status[model.StatusConflict].Render("⊘ conflicts")
	default:
		text = st.Muted.Render("? unknown")
	}
	if pr.MergeStateStatus != "" {
		text += st.Muted.Render(" · " + strings.ToLower(string(pr.MergeStateStatus)))
	}
	return text
}

// checks adds the checks title and one line for each check.
func (b *detailBuilder) checks(pr model.PR) {
	st := b.d.styles
	b.add(st.Title.Render(fmt.Sprintf("Checks (%d)", len(pr.Checks))))
	if len(pr.Checks) == 0 {
		b.add(st.Muted.Render("No checks."))
		return
	}
	for _, c := range pr.Checks {
		icon, s := checkIcon(c, st)
		line := " " + s.Render(icon) + " " + c.Name
		if c.App != "" {
			line += st.Muted.Render(" · " + c.App)
		}
		b.add(line)
	}
}

// checkIcon returns the icon and the style of a check: green for success,
// red for a failure, blue while the check runs, and muted for a neutral or
// skipped check.
func checkIcon(c model.Check, st Styles) (string, lipgloss.Style) {
	if c.Status != "COMPLETED" {
		return "⏳", st.Status[model.StatusPendingReview]
	}
	switch c.Conclusion {
	case "SUCCESS":
		return "✓", st.Status[model.StatusApproved]
	case "NEUTRAL", "SKIPPED", "STALE":
		return "○", st.Muted
	default:
		return "✗", st.Status[model.StatusCIFailed]
	}
}

// reviewWord returns the lower-case words of a review state.
func reviewWord(state string) string {
	switch state {
	case "APPROVED":
		return "approved"
	case "CHANGES_REQUESTED":
		return "changes requested"
	case "COMMENTED":
		return "commented"
	case "DISMISSED":
		return "dismissed"
	default:
		return strings.ToLower(state)
	}
}

// reactionEmoji returns the emoji of a GitHub ReactionContent value.
func reactionEmoji(content string) string {
	switch content {
	case "THUMBS_UP":
		return "👍"
	case "THUMBS_DOWN":
		return "👎"
	case "LAUGH":
		return "😄"
	case "HOORAY":
		return "🎉"
	case "CONFUSED":
		return "😕"
	case "HEART":
		return "❤️"
	case "ROCKET":
		return "🚀"
	case "EYES":
		return "👀"
	default:
		return strings.ToLower(content)
	}
}
