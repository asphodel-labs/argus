package tui

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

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
	PRFileDiff(context.Context, model.PR, model.ChangedFile) (string, bool, error)
	PRFiles(context.Context, model.Repo, int) ([]model.ChangedFile, error)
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
	base, head   string
	updatedAt    time.Time
	inMergeQueue bool
}

// detailEntry is one cached detail.
type detailEntry struct {
	verification *checkJob
	changes      *filesLoadedMsg
	summary      detailSummary
	pr           model.PR
	at           time.Time
}

// detailItem is a foldable file or discussion block.
type detailItem struct {
	headerRows int
	sourceRows []int // first display row of each logical file line, including headers
	fallback   bool
	key        string
	kind       itemKind
	// line is the index of the header line in the content lines.
	line int
	end  int // exclusive, after the rendered header and unfolded body
}

// itemKind is the kind of a detail item.
type itemKind int

// The kinds of detail items.
const (
	itemThread itemKind = iota
	itemComment
	itemReview
	itemFile
)

type fileKey struct{ pr, path string }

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

	cache    map[string]detailEntry
	finished int
	running  map[string]*detailSummary
	pending  map[string]model.PR
	order    []string
	errs     map[string]error

	sel    model.PR
	hasSel bool

	// tab is the shown tab. It stays when the selected PR changes.
	tab detailTab

	// height is the number of content lines. The tab bar is one more line
	// above them.
	width, height int
	offset        int
	// Discussions and Overview have independent selections (-1 for none).
	cur, fileCur int
	diffWrap     bool
	fileFolds    map[fileKey]bool
	fileLoads    map[string]*revisionLoads
	// folds holds the fold state that the user set with za. Without an
	// entry, discussion items start folded.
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
		cache: map[string]detailEntry{}, running: map[string]*detailSummary{}, errs: map[string]error{},
		pending: map[string]model.PR{}, folds: map[string]bool{},
		cur: -1, fileCur: -1, fileFolds: map[fileKey]bool{}, fileLoads: map[string]*revisionLoads{}, width: 20, height: 1, dirty: true,
	}
}

func (d *detailPane) setSize(width, height int) {
	width, height = max(width, 1), max(height-1, 1)
	if width != d.width || height != d.height {
		d.width, d.height = width, height
		d.reflow()
	}
	d.clamp()
}

// reflow keeps the logical line at the top even on a wrapped continuation.
func (d *detailPane) reflow() {
	d.dirty = true
	if d.tab != tabOverview {
		return
	}
	for i, it := range d.items {
		if d.offset < it.line || d.offset >= it.end || len(it.sourceRows) == 0 {
			continue
		}
		after, _ := slices.BinarySearch(it.sourceRows, d.offset+1)
		line := after - 1
		d.layout()
		if i < len(d.items) && d.items[i].key == it.key {
			next := d.items[i]
			// A height change can replace the two diff headers with one stats row.
			if it.fallback != next.fallback {
				if next.fallback {
					line--
				} else if line > 0 {
					line++
				}
			}
			d.offset = next.sourceRows[max(0, min(line, len(next.sourceRows)-1))]
			d.clamp()
		}
		return
	}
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
		d.offset, d.cur, d.fileCur = 0, -1, -1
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

// Entering detail preserves its tab and scroll position.
func (m *Model) stepTab(dir int) {
	if m.focus == FocusList {
		if dir > 0 {
			m.focus = FocusDetail
		}
		return
	}
	next := m.detail.tab + detailTab(dir)
	if next < tabOverview {
		m.focus = FocusList
	} else if next < tabCount {
		m.detail.setTab(next)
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

func summaryOf(pr model.PR) detailSummary {
	return detailSummary{base: pr.BaseSHA, head: pr.HeadSHA, updatedAt: pr.UpdatedAt, inMergeQueue: pr.IsInMergeQueue}
}

func (s detailSummary) matches(pr model.PR) bool {
	return s.base == pr.BaseSHA && s.head == pr.HeadSHA && s.updatedAt.Equal(pr.UpdatedAt) && s.inMergeQueue == pr.IsInMergeQueue
}

// A nil summary reserves the slot until a superseded call finishes.
func (d *detailPane) enqueue(pr model.PR, force bool) {
	id := pr.ID
	if active, busy := d.running[id]; busy {
		if !force && active != nil && active.matches(pr) {
			return
		}
		d.running[id] = nil
	} else if entry, ok := d.cache[id]; !force && ok && entry.summary.matches(pr) {
		return
	}
	if rev := d.fileLoads[id]; rev != nil {
		if pr.HeadSHA != rev.head || (pr.BaseSHA != "" && pr.BaseSHA != rev.base) {
			delete(d.fileLoads, id)
		} else {
			// Preserve completed patches on a metadata change, but detach
			// outstanding commands from the superseded detail.
			next := &revisionLoads{base: rev.base, head: rev.head, files: make(map[string]fileDiffMsg)}
			for path, f := range rev.files {
				if !f.pending && f.err == nil {
					f.revision = next
					next.files[path] = f
				}
			}
			d.fileLoads[id] = next
		}
	}
	delete(d.cache, id)
	if d.sel.ID == id {
		d.dirty = true
	}
	delete(d.errs, id)
	if _, ok := d.pending[id]; !ok {
		d.order = append(d.order, id)
	}
	d.pending[id] = pr
}

// syncDetail rebuilds pending work in snapshot order, including folded rows.
func (m *Model) syncDetail() tea.Cmd {
	d, snap := &m.detail, m.list.snapshot
	if snap == nil || m.detailer == nil {
		return nil
	}
	_, selectedPending := d.pending[d.sel.ID]
	clear(d.pending)
	d.order = d.order[:0]
	seen := make(map[string]bool)
	for _, section := range snap.Sections {
		for _, pr := range section.PRs {
			if seen[pr.ID] {
				continue
			}
			seen[pr.ID] = true
			if d.hasSel && d.sel.ID == pr.ID {
				d.sel = pr
			}
			d.enqueue(pr, slices.Contains(snap.Changed, pr.ID))
			// A previous session may have ended between PRDetail and PRFiles.
			if e, ok := d.cache[pr.ID]; ok && e.pr.ChangeTotals != nil && (e.changes == nil || e.changes.err != nil) && d.running[pr.ID] == nil {
				d.pending[pr.ID] = pr
				d.order = append(d.order, pr.ID)
			}
		}
	}
	// A finder result or a recently closed PR can still be shown off-list.
	if d.hasSel && !seen[d.sel.ID] {
		seen[d.sel.ID] = true
		changed := slices.Contains(snap.Changed, d.sel.ID)
		if selectedPending || changed {
			d.enqueue(d.sel, changed)
		}
	}
	for id := range d.running {
		if !seen[id] {
			d.running[id] = nil
		}
	}
	for id := range d.errs {
		if !seen[id] {
			delete(d.errs, id)
		}
	}
	for id := range d.fileLoads {
		if !seen[id] {
			delete(d.fileLoads, id)
		}
	}
	for id := range d.cache {
		if !seen[id] {
			delete(d.cache, id)
		}
	}
	return m.startDetails()
}

func (m *Model) openPR(pr model.PR) tea.Cmd {
	d := &m.detail
	d.selectPR(pr)
	m.list.opened = pr.ID
	if m.detailer == nil {
		return nil
	}
	d.enqueue(pr, false)
	return m.startDetails()
}

// Non-PR rows leave the last detail visible.
func (m *Model) followCursor() bool {
	pr, ok := m.list.Selected()
	if pr.ID == m.cursorID {
		return false
	}
	delete(m.list.marks, m.cursorID)
	m.cursorID = pr.ID
	if ok {
		m.detail.selectPR(pr)
		m.list.opened = pr.ID
	}
	return ok
}

// Reserve slots on the update loop before Bubble Tea runs the commands.
func (m *Model) startDetails() tea.Cmd {
	d := &m.detail
	var cmds []tea.Cmd
	for len(d.running) < 2 {
		next := -1
		for i, id := range d.order {
			if _, busy := d.running[id]; busy {
				continue
			}
			if next < 0 {
				next = i
			}
			if id == d.sel.ID {
				next = i
				break
			}
		}
		if next < 0 {
			break
		}
		id := d.order[next]
		pr := d.pending[id]
		d.order = slices.Delete(d.order, next, next+1)
		delete(d.pending, id)
		summary := summaryOf(pr)
		d.running[id] = &summary
		if e, ok := d.cache[id]; ok {
			cmds = append(cmds, m.fetchFiles(id, e.pr))
			continue
		}
		ctx, det, at := m.ctx, m.detailer, d.now()
		cmds = append(cmds, func() tea.Msg {
			p, err := det.PRDetail(ctx, pr.Repo.Owner, pr.Repo.Name, pr.Number)
			return detailLoadedMsg{id: id, pr: p, err: err, at: at}
		})
	}
	if len(d.running) == 0 && len(d.pending) == 0 {
		d.finished = 0
	}
	return tea.Batch(cmds...)
}

func (d *detailPane) preloadProgress() (int, int) {
	return d.finished, d.finished + len(d.pending) + len(d.running)
}

func (m *Model) detailLoaded(msg detailLoadedMsg) tea.Cmd {
	d := &m.detail
	summary, running := d.running[msg.id]
	if running {
		d.finished++
	}
	if summary != nil {
		if msg.err != nil {
			d.errs[msg.id] = msg.err
		} else {
			if loads := d.fileLoads[msg.id]; loads == nil || loads.base != msg.pr.BaseSHA || loads.head != msg.pr.HeadSHA {
				d.fileLoads[msg.id] = &revisionLoads{base: msg.pr.BaseSHA, head: msg.pr.HeadSHA}
				for k := range d.fileFolds {
					if k.pr == msg.id {
						delete(d.fileFolds, k)
					}
				}
			}
			d.cache[msg.id] = detailEntry{pr: msg.pr, at: msg.at, summary: *summary}
			m.saveCache()
		}
		if d.sel.ID == msg.id {
			d.dirty = true
		}
	}
	if summary != nil && msg.err == nil && msg.pr.ChangeTotals != nil {
		return m.fetchFiles(msg.id, msg.pr)
	}
	delete(d.running, msg.id)
	return m.startDetails()
}

func (m *Model) fetchFiles(id string, pr model.PR) tea.Cmd {
	ctx, det := m.ctx, m.detailer
	return func() tea.Msg {
		files, err := det.PRFiles(ctx, pr.Repo, pr.Number)
		return filesLoadedMsg{id: id, files: files, err: err}
	}
}

type filesLoadedMsg struct {
	id    string
	files []model.ChangedFile
	err   error
}

func (m *Model) filesLoaded(msg filesLoadedMsg) tea.Cmd {
	d := &m.detail
	if _, running := d.running[msg.id]; running {
		d.finished++
	}
	if e, ok := d.cache[msg.id]; ok && d.running[msg.id] != nil {
		e.changes = &msg
		d.cache[msg.id] = e
		if msg.err == nil {
			m.saveCache()
		}
		if d.sel.ID == msg.id {
			d.dirty = true
		}
	}
	delete(d.running, msg.id)
	return m.startDetails()
}

func (m *Model) handleDetailAction(a keymap.Action) tea.Cmd {
	d := &m.detail
	d.layout()
	switch a {
	case keymap.ActNextSection, keymap.ActPrevSection:
		return m.handleListAction(a)
	case keymap.ActDown:
		d.stepItem(1)
		return nil
	case keymap.ActUp:
		d.stepItem(-1)
		return nil
	case keymap.ActNextItem:
		d.jumpItem(1)
	case keymap.ActPrevItem:
		d.jumpItem(-1)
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
	case keymap.ActToggleDiffWrap:
		if d.tab == tabOverview {
			d.diffWrap = !d.diffWrap
			d.reflow()
		}
		return nil
	case keymap.ActToggleFold, keymap.ActSelect:
		return m.toggleFold()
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

func (d *detailPane) itemCursor() *int {
	if d.tab == tabOverview {
		return &d.fileCur
	}
	return &d.cur
}

// followScroll keeps the current item on the screen after a scroll. If the
// header of the current item left the screen, the item at the top of the
// screen becomes current: the last item whose header is at or above the
// offset, else the first item whose header is on the screen. Without such
// an item, the current item does not change.
func (d *detailPane) followScroll() {
	cursor := d.itemCursor()
	if len(d.items) == 0 {
		return
	}
	top, bottom := d.offset, d.offset+d.height
	if *cursor >= 0 && *cursor < len(d.items) {
		if l := d.items[*cursor].line; l >= top && l < bottom {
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
	if cur < 0 || cur == *cursor {
		return
	}
	// The marker of the current item is drawn in layout.
	d.selectItem(cur)
}

// clamp keeps the offset inside the content.
func (d *detailPane) clamp() {
	d.offset = max(min(d.offset, len(d.lines)-d.height), 0)
}

// stepItem reads the visible item one line at a time. At its edge,
// reveal only as much of the adjacent item as needed to enter it.
func (d *detailPane) stepItem(dir int) {
	cur := *d.itemCursor()
	bottom := d.offset + d.height
	if cur < 0 && len(d.items) > 0 && d.items[0].line < bottom {
		d.followScroll()
		return
	}
	// Outside the items, read surrounding text until an item comes into view.
	if cur < 0 || cur >= len(d.items) || d.items[cur].line >= bottom || d.items[cur].end <= d.offset {
		d.offset += dir
		d.clamp()
		d.followScroll()
		return
	}
	it := d.items[cur]
	switch {
	case dir > 0 && it.end <= bottom && cur+1 < len(d.items):
		next := d.items[cur+1]
		d.offset = max(d.offset, next.line+min(next.headerRows, d.height)-d.height)
		d.selectItem(cur + 1)
	case dir < 0 && it.line >= d.offset && cur > 0:
		prev := d.items[cur-1]
		if prev.end <= d.offset {
			d.offset = max(prev.line, prev.end-d.height)
		}
		d.selectItem(cur - 1)
	default:
		d.offset += dir
		d.clamp()
	}
}

func (d *detailPane) selectItem(i int) {
	*d.itemCursor() = i
	d.dirty = true
	d.layout()
}

// jumpItem makes the next (dir 1) or previous (dir -1) item current and
// scrolls its header to the top.
func (d *detailPane) jumpItem(dir int) {
	cursor := d.itemCursor()
	if len(d.items) == 0 {
		return
	}
	next := max(*cursor+dir, 0)
	if next == *cursor || next >= len(d.items) {
		return
	}
	d.selectItem(next)
	d.offset = d.items[*cursor].line
}

// A new base or head replaces this cache. Commands carry its pointer so
// late responses cannot populate a newer revision of the same PR.
type revisionLoads struct {
	base, head string
	files      map[string]fileDiffMsg
}

type fileDiffMsg struct {
	id, path        string
	revision        *revisionLoads
	patch           string
	binary, pending bool
	err             error
}

func (m *Model) fileDiffLoaded(msg fileDiffMsg) {
	d := &m.detail
	if d.fileLoads[msg.id] != msg.revision {
		return
	}
	msg.revision.files[msg.path] = msg
	if msg.err == nil {
		m.saveCache()
	}
	if d.sel.ID != msg.id || d.tab != tabOverview {
		return
	}
	// Keep the current file at the same screen row if a load above it finishes.
	i := d.fileCur
	anchor := !d.dirty && i >= 0 && i < len(d.items) && d.items[i].line < d.offset+d.height && d.items[i].end > d.offset
	d.dirty = true
	if anchor {
		row := d.items[i].line - d.offset
		d.layout()
		d.offset = d.items[i].line - row
		d.clamp()
	}
}

func (m *Model) loadFile(i int) tea.Cmd {
	d := &m.detail
	e, ok := d.entry()
	if !ok || e.changes == nil {
		return nil
	}
	f := e.changes.files[i]
	if _, _, reason := checkPatch(f); f.Binary || reason == "" {
		return nil
	}
	id := d.sel.ID
	rev := d.fileLoads[id]
	if rev.files == nil {
		rev.files = make(map[string]fileDiffMsg)
	}
	if cached, ok := rev.files[f.Filename]; ok && cached.err == nil {
		return nil
	}
	msg := fileDiffMsg{id: id, path: f.Filename, revision: rev, pending: true}
	rev.files[f.Filename] = msg
	ctx, det := m.ctx, m.detailer
	return func() tea.Msg {
		msg.patch, msg.binary, msg.err = det.PRFileDiff(ctx, e.pr, f)
		msg.pending = false
		return msg
	}
}

// toggleFold folds or opens the current item. The header of the item stays
// visible.
func (m *Model) toggleFold() tea.Cmd {
	d := &m.detail
	var cmd tea.Cmd
	cursor := d.itemCursor()
	if *cursor < 0 || *cursor >= len(d.items) {
		return nil
	}
	it := d.items[*cursor]
	if it.kind == itemFile {
		key := fileKey{d.sel.ID, it.key}
		folded, set := d.fileFolds[key]
		opening := folded || !set && it.fallback
		d.fileFolds[key] = !opening
		if opening && it.fallback {
			cmd = m.loadFile(*cursor)
		}
	} else {
		d.folds[it.key] = !d.isFolded(it.key)
	}
	d.dirty = true
	d.layout()
	if it.line < d.offset || it.line >= d.offset+d.height {
		d.offset = it.line
	}
	d.clamp()
	return cmd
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
		_, running := d.running[d.sel.ID]
		_, pending := d.pending[d.sel.ID]
		if running || pending {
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
	if cursor := d.itemCursor(); d.tab != tabCI && *cursor >= len(d.items) {
		*cursor = len(d.items) - 1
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
		if pr.ChangeTotals != nil {
			b.changes(*pr.ChangeTotals, b.d.cache[pr.ID].changes)
		}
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
				b.comment(c, t.IsResolved)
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
	if t.IsResolved {
		head = st.Muted.Render(head)
	}
	if t.Outdated {
		head += st.Muted.Render(" · outdated")
	}
	state, style := "●", st.Muted
	switch {
	case t.IsResolved:
		state = "✓ Resolved"
	case t.WaitsFor(b.d.me):
		style = st.Status[model.StatusNeedsReply]
	}
	count := fmt.Sprintf(" · %d comments", len(t.Comments))
	if len(t.Comments) == 1 {
		count = " · 1 comment"
	}
	head += "  " + style.Render(state) + st.Muted.Render(count)
	if last := t.LastComment(); last != nil && b.d.isFolded(t.ID) {
		head += b.preview(last.Author.Login, last.CreatedAt, last.Body, t.IsResolved)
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
func (b *detailBuilder) preview(author string, at time.Time, body string, resolved bool) string {
	out := b.d.styles.Muted.Render(" · " + authorName(author) + " " + age(b.d.now().Sub(at)) + " ago")
	if line := firstText(body); line != "" {
		line = ": " + line
		if resolved {
			line = b.d.styles.Muted.Render(line)
		}
		out += line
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
	b.items = append(b.items, detailItem{key: key, kind: kind, headerRows: 1, line: len(b.lines)})
	b.add(marker + arrow + " " + head)
	if !folded {
		body()
	}
	b.items[len(b.items)-1].end = len(b.lines)
}

// comment adds the author line, the wrapped body, and the reactions of one
// thread comment.
func (b *detailBuilder) comment(c model.Comment, resolved bool) {
	st := b.d.styles
	author := lipgloss.NewStyle().Bold(true)
	if resolved {
		author = st.Muted
	}
	line := "   " + author.Render(authorName(c.Author.Login))
	b.add(line + st.Muted.Render(" · "+age(b.d.now().Sub(c.CreatedAt))+" ago"))
	b.commentBody(c.Body, c.Reactions)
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
	if e, ok := b.d.entry(); ok && e.verification != nil {
		b.add(st.Muted.Render("Stale checks · awaiting verification"))
	}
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

func countMismatch(reported *int, actual int) bool {
	return reported != nil && *reported != actual
}

func changeCount(n *int, prefix string) string {
	if n == nil {
		return prefix + "unavailable"
	}
	return prefix + strconv.Itoa(*n)
}

func (b *detailBuilder) changes(t model.ChangeTotals, result *filesLoadedMsg) {
	b.add("", b.d.styles.Title.Render("Changes"))
	if result == nil {
		b.wrap("Loading changes…", 0)
		return
	}
	files := result.files
	partial := countMismatch(t.ChangedFiles, len(files))
	switch {
	case result.err != nil:
		b.wrap("Cannot load changes.", 0)
	case !partial && len(files) == 0 && !countMismatch(t.Additions, 0) && !countMismatch(t.Deletions, 0):
		b.add("No changes.")
		return
	case !partial:
		reason := b.diff(t, files)
		if reason == "" {
			return
		}
		b.wrap(reason, 0)
	}
	if partial || result.err != nil && len(files) > 0 {
		b.wrap("Partial file list.", 0)
	}
	b.wrap(fmt.Sprintf("PR totals: files %s, additions %s, deletions %s", changeCount(t.ChangedFiles, ""), changeCount(t.Additions, ""), changeCount(t.Deletions, "")), 0)
	for i, f := range files {
		key := fileKey{b.d.sel.ID, f.Filename}
		folded, set := b.d.fileFolds[key]
		folded = folded || !set
		var load fileDiffMsg
		if rev := b.d.fileLoads[key.pr]; rev != nil {
			load = rev.files[key.path]
		}
		marker, arrow := " ", "▸"
		if i == b.d.fileCur {
			marker = "›"
		}
		if !folded {
			arrow = "▾"
		}
		name := cleanDiffLine(f.Filename)
		if f.Binary || load.binary {
			name += " (binary)"
		}
		it := detailItem{kind: itemFile, key: f.Filename, line: len(b.lines), fallback: true}
		it.sourceRows = []int{it.line}
		header := marker + arrow + " " + name + "  " + changeCount(f.Additions, "+") + " " + changeCount(f.Deletions, "-")
		b.add(b.diffRows(header)...)
		it.headerRows = len(b.lines) - it.line
		if !folded {
			b.fileBody(&it, f, load)
		}
		it.end = len(b.lines)
		b.items = append(b.items, it)
	}
}

func (b *detailBuilder) fileBody(it *detailItem, f model.ChangedFile, load fileDiffMsg) {
	patch := f.Patch
	_, _, reason := checkPatch(f)
	switch {
	case f.Binary || load.binary:
		b.wrap("Binary file. No text diff.", 0)
		return
	case reason == "": // Complete GitHub patch.
	case load.pending:
		b.wrap("Loading diff…", 0)
		return
	case load.err != nil:
		b.wrap("Cannot load diff: "+cleanDiffLine(load.err.Error())+". Fold and reopen to retry.", 0)
		return
	case load.revision == nil:
		b.wrap(reason+" Fold and reopen to load.", 0)
		return
	case load.patch == "":
		b.wrap("No text changes.", 0)
		return
	default:
		patch = load.patch
	}
	var lines []diffLine
	for line := range strings.SplitSeq(strings.TrimSuffix(patch, "\n"), "\n") {
		lines = append(lines, diffLine{text: cleanDiffLine(line), file: f.Filename})
	}
	b.addDiff(it, lines)
}

func cleanDiffLine(line string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '�'
		}
		return r
	}, strings.ReplaceAll(strings.TrimSuffix(line, "\r"), "\t", "    "))
}

// Count fully expanded logical lines before folding or wrapping.
func (b *detailBuilder) diff(t model.ChangeTotals, files []model.ChangedFile) string {
	var lines []diffLine
	var added, deleted int
	limit := 20 * b.d.height
	var starts []int
	for _, f := range files {
		a, d, reason := checkPatch(f)
		if reason != "" {
			return reason
		}
		added += a
		deleted += d
		old, newName := "a/"+f.Filename, "b/"+f.Filename
		if f.PreviousFilename != "" {
			old = "a/" + f.PreviousFilename
		}
		switch f.Status {
		case "added":
			old = "/dev/null"
		case "removed":
			newName = "/dev/null"
		}
		marker, arrow := " ", "▾"
		if len(starts) == b.d.fileCur {
			marker = "›"
		}
		if b.d.fileFolds[fileKey{b.d.sel.ID, f.Filename}] {
			arrow = "▸"
		}
		starts = append(starts, len(lines))
		lines = append(lines, diffLine{text: marker + arrow + " " + cleanDiffLine("--- "+old)}, diffLine{text: cleanDiffLine("+++ " + newName)})
		for line := range strings.SplitSeq(strings.TrimSuffix(f.Patch, "\n"), "\n") {
			if len(lines) > limit {
				break
			}
			lines = append(lines, diffLine{text: cleanDiffLine(line), file: f.Filename})
		}
	}
	if countMismatch(t.Additions, added) || countMismatch(t.Deletions, deleted) {
		return "Incomplete patches."
	}
	if len(lines) > limit {
		return "Diff exceeds 20 screens."
	}
	starts = append(starts, len(lines))
	for i, f := range files {
		start := starts[i]
		it := detailItem{key: f.Filename, kind: itemFile, line: len(b.lines)}
		b.addDiff(&it, lines[start:start+2])
		it.headerRows = len(b.lines) - it.line
		if !b.d.fileFolds[fileKey{b.d.sel.ID, f.Filename}] {
			b.addDiff(&it, lines[start+2:starts[i+1]])
		}
		it.end = len(b.lines)
		b.items = append(b.items, it)
	}
	return ""
}

func (b *detailBuilder) diffRows(text string) []string {
	if b.d.diffWrap {
		return strings.Split(ansi.Hardwrap(text, b.width, true), "\n")
	}
	return []string{ansi.Truncate(text, b.width, "…")}
}

func (b *detailBuilder) addDiff(it *detailItem, lines []diffLine) {
	row := len(b.lines)
	for i := range lines {
		it.sourceRows = append(it.sourceRows, row)
		lines[i].rows = b.diffRows(lines[i].text)
		row += len(lines[i].rows)
	}
	b.add(renderDiff(lines, b.d.styles)...)
}

var hunkHeader = regexp.MustCompile(`^@@ -[0-9]+(,[0-9]+)? \+[0-9]+(,[0-9]+)? @@`)

func hunkSize(count string) int {
	if count == "" {
		return 1
	}
	n, _ := strconv.Atoi(count[1:])
	return n
}

func checkPatch(f model.ChangedFile) (int, int, string) {
	if f.Binary {
		return 0, 0, "Binary patch unavailable."
	}
	if f.Patch == "" {
		return 0, 0, "Patch unavailable."
	}
	a, d, ok := patchCounts(f.Patch)
	if !ok || f.Truncated || countMismatch(f.Additions, a) || countMismatch(f.Deletions, d) {
		return 0, 0, "Incomplete patch."
	}
	return a, d, ""
}

func patchCounts(patch string) (added, deleted int, valid bool) {
	var oldLeft, newLeft int
	for line := range strings.SplitSeq(strings.TrimSuffix(patch, "\n"), "\n") {
		switch {
		case strings.HasPrefix(line, "@@"):
			match := hunkHeader.FindStringSubmatch(line)
			if match == nil || oldLeft != 0 || newLeft != 0 {
				return 0, 0, false
			}
			valid = true
			oldLeft, newLeft = hunkSize(match[1]), hunkSize(match[2])
		case !valid:
			return 0, 0, false
		case strings.HasPrefix(line, "+"):
			added++
			newLeft--
		case strings.HasPrefix(line, "-"):
			deleted++
			oldLeft--
		case strings.HasPrefix(line, " "):
			oldLeft--
			newLeft--
		case line == `\ No newline at end of file`:
		default:
			return 0, 0, false
		}
	}
	return added, deleted, valid && oldLeft == 0 && newLeft == 0
}
