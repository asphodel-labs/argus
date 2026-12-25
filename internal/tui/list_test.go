package tui

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/asphodel-labs/argus/internal/model"
	"github.com/asphodel-labs/argus/internal/poller"
)

var listNow = time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)

func fixedNow() time.Time { return listNow }

type prOpt func(*model.PR)

func approved(p *model.PR) { p.ReviewDecision = model.DecisionApproved }
func draft(p *model.PR)    { p.IsDraft = true }
func bot(p *model.PR)      { p.Author.Typename = model.TypenameBot }

// labeled sets the label names.
func labeled(names ...string) prOpt {
	return func(p *model.PR) { p.Labels = names }
}

// updated sets UpdatedAt to the minutes before listNow.
func updated(minutes int) prOpt {
	return func(p *model.PR) { p.UpdatedAt = listNow.Add(-time.Duration(minutes) * time.Minute) }
}

func testPR(id, repo string, n int, title, author string, opts ...prOpt) model.PR {
	owner, name, _ := strings.Cut(repo, "/")
	p := model.PR{
		ID: id, Repo: model.Repo{Owner: owner, Name: name}, Number: n, Title: title,
		Author:    model.Actor{Login: author, Typename: model.TypenameUser},
		CreatedAt: listNow.Add(-72 * time.Hour),
	}
	for _, o := range opts {
		o(&p)
	}
	return p
}

var (
	scopeReview   = poller.Scope{Kind: poller.ScopeNeedsReview}
	scopeMine     = poller.Scope{Kind: poller.ScopeMine}
	scopeAcme     = poller.Scope{Kind: poller.ScopeOrg, Org: "acme"}
	scopePersonal = poller.Scope{Kind: poller.ScopePersonal}
)

// listSnapshot has the four section kinds. The org section has 12 more
// PRs to load. The update times give this list order:
//
//	 0 Needs my review     11 Org acme
//	 1   acme/web          12   acme/web
//	 2     R2              13     O2
//	 3   acme/api          14     O3
//	 4     R1              15   acme/api
//	 5 My PRs              16     O1
//	 6   acme/api          17   load more
//	 7     M2              18 Personal
//	 8   me/tool           19   me/dots
//	 9     M3              20     P1
//	10     M1
func listSnapshot() *poller.Snapshot {
	return &poller.Snapshot{
		RefreshedAt: listNow,
		Sections: []poller.Section{
			{Scope: scopeReview, Total: 2, PRs: []model.PR{
				testPR("R1", "acme/api", 11, "Fix login", "alice", labeled("bug"), updated(30)),
				testPR("R2", "acme/web", 12, "Bump deps", "renovate", bot, updated(10)),
			}},
			{Scope: scopeMine, Total: 3, PRs: []model.PR{
				testPR("M1", "me/tool", 3, "My tool change", "me", draft, updated(60)),
				testPR("M2", "acme/api", 4, "My api change", "me", approved, updated(5)),
				testPR("M3", "me/tool", 5, "Second tool change", "me", labeled("mine-only"), updated(20)),
			}},
			{Scope: scopeAcme, Total: 15, PRs: []model.PR{
				testPR("O1", "acme/api", 21, "Add cache", "bob", approved, labeled("Backend", "bug"), updated(50)),
				testPR("O2", "acme/web", 22, "Draft page", "carol", draft, labeled("ui"), updated(40)),
				testPR("O3", "acme/web", 23, "Dependabot update", "dependabot", bot, updated(45)),
			}},
			{Scope: scopePersonal, Total: 1, PRs: []model.PR{
				testPR("P1", "me/dots", 1, "Dotfiles", "dave", updated(70)),
			}},
		},
	}
}

func newListModel(t *testing.T) *Model {
	t.Helper()
	m := mustNew(t, Options{Poller: newFakePoller(), Styles: testStyles(t), Me: "me", BotLogins: []string{"renovate"}, Now: fixedNow})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.Update(pollerMsg{Snapshot: listSnapshot()})
	return m
}

func newListProgram(t *testing.T, p *fakePoller) *teatest.TestModel {
	t.Helper()
	tm := newTestProgram(t, Options{Poller: p, Me: "me", BotLogins: []string{"renovate"}, Now: fixedNow})
	p.ch <- poller.Update{Snapshot: listSnapshot()}
	waitForText(t, tm, "Fix login")
	return tm
}

func sendKeys(m *Model, keys ...string) {
	for _, k := range keys {
		m.Update(key(k))
	}
}

// rowText returns the plain text of each row.
func rowText(m *Model) []string {
	out := make([]string, len(m.list.rows))
	for i, r := range m.list.rows {
		out[i] = strings.TrimSpace(ansi.Strip(m.list.renderRow(r, 200, m.styles)))
	}
	return out
}

func prIDs(m *Model) []string {
	var ids []string
	for _, r := range m.list.rows {
		if r.kind == rowPR {
			ids = append(ids, r.key)
		}
	}
	return ids
}

func selectedID(t *testing.T, m *Model) string {
	t.Helper()
	pr, ok := m.Selected()
	if !ok {
		t.Fatalf("no PR selected, cursor %d", m.list.cursor)
	}
	return pr.ID
}

func TestListSectionsAndGroups(t *testing.T) {
	m := newListModel(t)
	// Every section groups its PRs by repository. The group with the most
	// recently updated PR comes first, and so does the PR in a group.
	want := []string{
		"▾ Needs my review (2)",
		"▾ acme/web (1)",
		"⏳ #12 Bump deps",
		"▾ acme/api (1)",
		"⏳ #11 Fix login",
		"▾ My PRs (3)",
		"▾ acme/api (1)",
		"✓  #4 My api change",
		"▾ me/tool (2)",
		"⏳ #5 Second tool change",
		"◌  #3 My tool change",
		"▾ Org acme (3)",
		"▾ acme/web (2)",
		"◌  #22 Draft page",
		"⏳ #23 Dependabot update",
		"▾ acme/api (1)",
		"✓  #21 Add cache",
		"… 12 more  [m] load more",
		"▾ Personal (1)",
		"▾ me/dots (1)",
		"⏳ #1 Dotfiles",
	}
	got := rowText(m)
	if len(got) != len(want) {
		t.Fatalf("rows:\n%s", strings.Join(got, "\n"))
	}
	for i := range want {
		if !strings.HasPrefix(got[i], want[i]) {
			t.Errorf("row %d = %q, want prefix %q", i, got[i], want[i])
		}
	}
	// The age is the time since the last update, not since the creation.
	if !strings.HasSuffix(got[4], "alice 30m") {
		t.Errorf("PR row %q has no author and age", got[4])
	}
	// PR rows do not show the repository.
	if strings.Contains(got[4], "acme/api") {
		t.Errorf("PR row %q shows the repository", got[4])
	}
}

func TestListSectionOrderFollowsKind(t *testing.T) {
	m := newListModel(t)
	snap := listSnapshot()
	slices.Reverse(snap.Sections)
	m.Update(pollerMsg{Snapshot: snap})
	var titles []string
	for _, r := range m.list.rows {
		if r.kind == rowSection {
			titles = append(titles, r.title)
		}
	}
	want := []string{"Needs my review", "My PRs", "Org acme", "Personal"}
	if !slices.Equal(titles, want) {
		t.Fatalf("sections = %v, want %v", titles, want)
	}
}

func TestListStatusColor(t *testing.T) {
	m := newListModel(t)
	r := m.list.rows[slices.IndexFunc(m.list.rows, func(r listRow) bool { return r.kind == rowPR && r.pr.ID == "M1" })]
	if r.status != model.StatusDraft {
		t.Fatalf("status = %v, want draft", r.status)
	}
	line := m.list.renderPR(r, 80, m.styles)
	if !strings.Contains(line, m.styles.Status[model.StatusDraft].Render("◌")) {
		t.Fatalf("row has no draft color: %q", line)
	}
}

func TestListRowFitsWidth(t *testing.T) {
	m := newListModel(t)
	for _, w := range []int{10, 30, 60} {
		for _, r := range m.list.rows {
			if got := lipgloss.Width(m.list.renderRow(r, w, m.styles)); got > w {
				t.Fatalf("row %q width %d > %d", r.key, got, w)
			}
		}
	}
}

func TestListFilters(t *testing.T) {
	m := newListModel(t)
	all := prIDs(m)

	sendKeys(m, "a")
	if got := prIDs(m); slices.Contains(got, "s:org acme/O1") || !slices.Contains(got, "s:my PRs/M2") {
		t.Fatalf("hide approved: %v", got)
	}
	sendKeys(m, "a", "d")
	if got := prIDs(m); slices.Contains(got, "s:org acme/O2") || !slices.Contains(got, "s:my PRs/M1") {
		t.Fatalf("hide drafts: %v", got)
	}
	sendKeys(m, "d", "b")
	want := []string{"s:needs my review/R2", "s:my PRs/M2", "s:my PRs/M3", "s:my PRs/M1", "s:org acme/O3"}
	if got := prIDs(m); !slices.Equal(got, want) {
		t.Fatalf("only bots: %v, want %v", got, want)
	}
	if got := m.Status().Filters; got != "only bots" {
		t.Fatalf("status filters = %q", got)
	}
	sendKeys(m, "b")
	if got := prIDs(m); slices.Contains(got, "s:needs my review/R2") || slices.Contains(got, "s:org acme/O3") {
		t.Fatalf("no bots: %v", got)
	}
	sendKeys(m, "b")
	if got := prIDs(m); !slices.Equal(got, all) || m.Status().Filters != "" {
		t.Fatalf("filters off: %v, status %q", got, m.Status().Filters)
	}
}

func TestListFilterCountInHeader(t *testing.T) {
	m := newListModel(t)
	sendKeys(m, "d")
	if got := rowText(m); !slices.Contains(got, "▾ Org acme (2 of 3)") {
		t.Fatalf("rows:\n%s", strings.Join(got, "\n"))
	}
}

func TestListAuthorPicker(t *testing.T) {
	p := newFakePoller()
	tm := newListProgram(t, p)
	tm.Send(key("u"))
	waitForText(t, tm, "Author filter", "all authors", "dependabot")
	// Entries: all authors, alice, bob, carol, dave, dependabot, renovate.
	tm.Send(key("j"))
	tm.Send(key("j"))
	tm.Send(key("enter"))
	waitForText(t, tm, "author bob")
	tm.Send(key("q"))
	m := finalModel(t, tm)
	if m.Filters().Author != "bob" {
		t.Fatalf("author = %q, want bob", m.Filters().Author)
	}
	want := []string{"s:my PRs/M2", "s:my PRs/M3", "s:my PRs/M1", "s:org acme/O1"}
	if got := prIDs(m); !slices.Equal(got, want) {
		t.Fatalf("author bob: %v, want %v", got, want)
	}
	if m.Dialogs() != 0 {
		t.Fatalf("dialogs = %d, want 0", m.Dialogs())
	}
}

func TestAuthorPickerClear(t *testing.T) {
	m := newListModel(t)
	m.Update(authorFilterMsg{login: "bob"})
	_, cmd := m.Update(key("u"))
	m.Update(cmd())
	d, ok := m.dialogs[0].(*filterPicker)
	if !ok || d.entries[d.cursor] != "bob" {
		t.Fatal("picker does not start on the current author")
	}
	sendKeys(m, "k", "k", "k", "k", "k")
	_, cmd = m.Update(key("enter"))
	for _, msg := range cmd().(tea.BatchMsg) {
		m.Update(msg())
	}
	if m.Filters().Author != "" || m.Dialogs() != 0 {
		t.Fatalf("author = %q, dialogs %d", m.Filters().Author, m.Dialogs())
	}
}

func TestListLabelPicker(t *testing.T) {
	m := newListModel(t)
	_, cmd := m.Update(key("L"))
	m.Update(cmd())
	d, ok := m.dialogs[0].(*filterPicker)
	if !ok {
		t.Fatal("L does not open the label picker")
	}
	// My PRs labels (mine-only) are not offered.
	if want := []string{"", "Backend", "bug", "ui"}; !slices.Equal(d.entries, want) {
		t.Fatalf("entries = %q, want %q", d.entries, want)
	}
	if v := d.View(80); !strings.Contains(v, "Label filter") || !strings.Contains(v, "› all labels") {
		t.Fatalf("picker view:\n%s", v)
	}
	sendKeys(m, "j", "j")
	_, cmd = m.Update(key("enter"))
	for _, msg := range cmd().(tea.BatchMsg) {
		m.Update(msg())
	}
	if m.Filters().Label != "bug" || m.Dialogs() != 0 {
		t.Fatalf("label = %q, dialogs %d", m.Filters().Label, m.Dialogs())
	}
	// O1 has "Backend, bug". My PRs keep all PRs.
	want := []string{"s:needs my review/R1", "s:my PRs/M2", "s:my PRs/M3", "s:my PRs/M1", "s:org acme/O1"}
	if got := prIDs(m); !slices.Equal(got, want) {
		t.Fatalf("label bug: %v, want %v", got, want)
	}
	if got := ansi.Strip(m.Status().Render(200, m.styles)); !strings.Contains(got, "filters: label bug") {
		t.Fatalf("status bar = %q", got)
	}
	// The match ignores the case.
	m.Update(labelFilterMsg{name: "BACKEND"})
	if got := prIDs(m); !slices.Equal(got, []string{"s:my PRs/M2", "s:my PRs/M3", "s:my PRs/M1", "s:org acme/O1"}) {
		t.Fatalf("label BACKEND: %v", got)
	}
}

func TestListLabelSort(t *testing.T) {
	m := newListModel(t)
	m.Update(pollerMsg{Snapshot: &poller.Snapshot{
		RefreshedAt: listNow,
		Sections: []poller.Section{
			{Scope: scopeMine, Total: 2, PRs: []model.PR{
				testPR("M1", "me/tool", 1, "No label", "me", updated(1)),
				testPR("M2", "me/tool", 2, "Label a", "me", labeled("a"), updated(10)),
			}},
			{Scope: scopeAcme, Total: 7, PRs: []model.PR{
				testPR("W1", "acme/web", 1, "Web", "bob", labeled("zzz"), updated(1)),
				testPR("A1", "acme/api", 2, "UI", "bob", labeled("ui"), updated(10)),
				testPR("A2", "acme/api", 3, "None", "bob", updated(5)),
				testPR("A3", "acme/api", 4, "Old bug", "bob", labeled("Bug", "x"), updated(30)),
				testPR("A4", "acme/api", 5, "New bug", "bob", labeled("bug"), updated(20)),
				testPR("S1", "acme/api", 6, "Stack one", "bob", labeled("zzz"), inStack("st", 1, 2), updated(50)),
				testPR("S2", "acme/api", 7, "Stack two", "bob", labeled("aaa"), inStack("st", 2, 2), updated(40)),
			}},
		},
	}})
	byTime := []string{
		"s:my PRs/M1", "s:my PRs/M2",
		"s:org acme/W1", "s:org acme/A2", "s:org acme/A1", "s:org acme/A4", "s:org acme/A3", "s:org acme/S1", "s:org acme/S2",
	}
	if got := prIDs(m); !slices.Equal(got, byTime) {
		t.Fatalf("update order: %v, want %v", got, byTime)
	}
	sendKeys(m, "s")
	// The repo groups keep their order. The stack goes to the place of S2
	// ("aaa"). A4 and A3 have the same key: the newer A4 comes first. A2
	// has no label and comes last.
	byLabel := []string{
		"s:my PRs/M2", "s:my PRs/M1",
		"s:org acme/W1", "s:org acme/S1", "s:org acme/S2", "s:org acme/A4", "s:org acme/A3", "s:org acme/A1", "s:org acme/A2",
	}
	if got := prIDs(m); !slices.Equal(got, byLabel) {
		t.Fatalf("label order: %v, want %v", got, byLabel)
	}
	if got := ansi.Strip(m.Status().Render(200, m.styles)); !strings.Contains(got, "sort: label") {
		t.Fatalf("status bar = %q", got)
	}
	sendKeys(m, "s")
	if got := prIDs(m); !slices.Equal(got, byTime) {
		t.Fatalf("second s: %v, want %v", got, byTime)
	}
	if got := ansi.Strip(m.Status().Render(200, m.styles)); strings.Contains(got, "sort: label") {
		t.Fatalf("status bar = %q", got)
	}
}

func TestListLoadMore(t *testing.T) {
	p := newFakePoller()
	tm := newListProgram(t, p)
	// Move to O2 in the org section: Needs my review, My PRs, Org acme.
	for _, k := range []string{"}", "}", "j", "j", "m"} {
		tm.Send(key(k))
	}
	waitForText(t, tm, "loading more PRs of Org acme")

	snap := listSnapshot()
	org := &snap.Sections[2]
	org.PRs = append(org.PRs, testPR("O4", "acme/api", 24, "Loaded later", "erin"))
	p.ch <- poller.Update{Snapshot: snap}
	// The renderer redraws only the changed cells, so wait for the new row.
	waitForText(t, tm, "#24 Loaded")
	tm.Send(key("q"))
	m := finalModel(t, tm)
	if got := rowText(m); !slices.Contains(got, "… 11 more  [m] load more") {
		t.Fatalf("rows after load more:\n%s", strings.Join(got, "\n"))
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.loadMore) != 1 || p.loadMore[0] != scopeAcme {
		t.Fatalf("LoadMore calls = %v, want [acme]", p.loadMore)
	}
	if got := selectedID(t, m); got != "O2" {
		t.Fatalf("selected %s after load more, want O2", got)
	}
}

func TestListLoadMoreAllLoaded(t *testing.T) {
	m := newListModel(t)
	p := m.poller.(*fakePoller)
	for _, keys := range [][]string{{}, {"}"}, {"}", "}", "}"}} {
		sendKeys(m, "g", "g")
		sendKeys(m, keys...)
		sendKeys(m, "m")
		if !strings.HasPrefix(m.Status().Message(), "all PRs of ") {
			t.Fatalf("keys %v: message %q", keys, m.Status().Message())
		}
	}
	if len(p.loadMore) != 0 {
		t.Fatalf("LoadMore calls = %v, want none", p.loadMore)
	}
}

func TestListSelectionAfterRefresh(t *testing.T) {
	p := newFakePoller()
	tm := newListProgram(t, p)
	// Select O3 (Dependabot update): ] ] to the org header, then j j j.
	for _, k := range []string{"}", "}", "j", "j", "j"} {
		tm.Send(key(k))
	}
	snap := listSnapshot()
	org := &snap.Sections[2]
	org.PRs = append([]model.PR{testPR("O9", "acme/web", 29, "New on top", "frank", updated(0))}, org.PRs...)
	p.ch <- poller.Update{Snapshot: snap}
	waitForText(t, tm, "New on top")
	tm.Send(key("q"))
	if got := selectedID(t, finalModel(t, tm)); got != "O3" {
		t.Fatalf("selected %s after refresh, want O3", got)
	}
}

func TestListSelectionFallbacks(t *testing.T) {
	m := newListModel(t)
	// R1 is in Needs my review. A refresh moves it to the org section.
	sendKeys(m, "j", "j", "j", "j")
	if selectedID(t, m) != "R1" {
		t.Fatal("setup: R1 not selected")
	}
	snap := listSnapshot()
	r1 := snap.Sections[0].PRs[0]
	snap.Sections[0].PRs = snap.Sections[0].PRs[1:]
	snap.Sections[2].PRs = append(snap.Sections[2].PRs, r1)
	m.Update(pollerMsg{Snapshot: snap})
	if got := m.list.rows[m.list.cursor]; got.pr.ID != "R1" || got.scope != scopeAcme {
		t.Fatalf("cursor on %q, want R1 in the org section", got.key)
	}

	// A PR that is gone keeps the cursor index.
	idx := m.list.cursor
	snap = listSnapshot()
	snap.Sections[0].PRs = snap.Sections[0].PRs[1:]
	m.Update(pollerMsg{Snapshot: snap})
	if m.list.cursor != idx {
		t.Fatalf("cursor = %d, want %d", m.list.cursor, idx)
	}
}

func TestListNavigation(t *testing.T) {
	m := newListModel(t)
	last := len(m.list.rows) - 1
	page := m.list.height
	steps := []struct {
		keys []string
		want int
	}{
		{[]string{"j", "j"}, 2},
		{[]string{"k"}, 1},
		{[]string{"G"}, last},
		{[]string{"j"}, last},
		{[]string{"g", "g"}, 0},
		{[]string{"k"}, 0},
		{[]string{"}"}, 5},
		{[]string{"}"}, 11},
		{[]string{"{"}, 5},
		{[]string{"{"}, 0},
		{[]string{"{"}, 0},
		{[]string{"ctrl+d"}, 18},
		{[]string{"ctrl+d"}, last},
		{[]string{"ctrl+u", "ctrl+u"}, 0},
		{[]string{"g", "x", "j"}, 1},
		{[]string{"down", "down", "up"}, 2},
		{[]string{"end"}, last},
		{[]string{"home"}, 0},
		{[]string{"pgdown"}, min(page, last)},
		{[]string{"pgup"}, 0},
	}
	for i, s := range steps {
		sendKeys(m, s.keys...)
		if m.list.cursor != s.want {
			t.Fatalf("step %d %v: cursor = %d, want %d", i, s.keys, m.list.cursor, s.want)
		}
	}
}

func TestListFold(t *testing.T) {
	m := newListModel(t)
	sendKeys(m, "}", "z", "a")
	if m.list.cursor != 5 || m.list.rows[5].title != "My PRs" {
		t.Fatalf("cursor = %d, want the My PRs row", m.list.cursor)
	}
	got := rowText(m)
	if got[5] != "▸ My PRs (3)" || !strings.HasPrefix(got[6], "▾ Org acme") {
		t.Fatalf("folded rows:\n%s", strings.Join(got, "\n"))
	}
	sendKeys(m, "z", "a")
	if got := rowText(m); got[6] != "▾ acme/api (1)" {
		t.Fatalf("unfolded rows:\n%s", strings.Join(got, "\n"))
	}
}

func TestListFoldRepoGroup(t *testing.T) {
	m := newListModel(t)
	// za on a PR row folds its repository group: M2 is in acme/api.
	sendKeys(m, "}", "j", "j", "z", "a")
	if m.list.cursor != 6 {
		t.Fatalf("cursor = %d, want the acme/api row 6", m.list.cursor)
	}
	got := rowText(m)
	if got[6] != "▸ acme/api (1)" || got[7] != "▾ me/tool (2)" {
		t.Fatalf("folded rows:\n%s", strings.Join(got, "\n"))
	}
	// The acme/api groups of the other sections stay open.
	if ids := prIDs(m); !slices.Contains(ids, "s:needs my review/R1") || !slices.Contains(ids, "s:org acme/O1") {
		t.Fatalf("the fold changed another section: %v", ids)
	}
	// The fold stays after a refresh.
	m.Update(pollerMsg{Snapshot: listSnapshot()})
	if got := rowText(m); got[6] != "▸ acme/api (1)" || m.list.cursor != 6 {
		t.Fatalf("rows after refresh, cursor %d:\n%s", m.list.cursor, strings.Join(got, "\n"))
	}
	// za on the group row opens it.
	sendKeys(m, "z", "a")
	if got := rowText(m); got[6] != "▾ acme/api (1)" || !strings.Contains(got[7], "✓  #4 My api change") {
		t.Fatalf("unfolded rows:\n%s", strings.Join(got, "\n"))
	}
}

func TestListEnterAndSpaceOpenPR(t *testing.T) {
	p := newFakePoller()
	det := &fakeDetailer{prs: map[string]model.PR{}}
	for _, sec := range listSnapshot().Sections {
		for _, pr := range sec.PRs {
			det.prs[pr.ID] = pr
		}
	}
	tm := newTestProgram(t, Options{Poller: p, Detail: det, Me: "me", BotLogins: []string{"renovate"}, Now: fixedNow})
	p.ch <- poller.Update{Snapshot: listSnapshot()}
	waitForText(t, tm, "Fix login")
	// Move through R2 to R1 while details preload.
	for _, k := range []string{"j", "j", "j", "j"} {
		tm.Send(key(k))
	}
	tm.Send(key("enter"))
	waitForText(t, tm, "acme/api#11 · alice")
	// enter moved the focus to the detail pane; tab moves it back.
	// <Space>l opens the PR under the cursor (M2) and keeps the focus.
	tm.Send(key("tab"))
	tm.Send(key("j"))
	tm.Send(key("j"))
	tm.Send(key("j"))
	tm.Send(key("space"))
	tm.Send(key("l"))
	waitForText(t, tm, "acme/api#4 · me")
	tm.Send(key("q"))
	m := finalModel(t, tm)
	counts := map[string]int{}
	for _, id := range det.calls {
		counts[id]++
	}
	if counts["R1"] != 1 || counts["M2"] != 1 {
		t.Fatalf("detail calls %v, want R1 and M2 once each", det.calls)
	}
	if pr, ok := m.Opened(); !ok || pr.ID != "M2" || m.Focus() != FocusList {
		t.Fatalf("opened %q %v, focus %v", pr.ID, ok, m.Focus())
	}
}

func TestListScrollKeepsCursorVisible(t *testing.T) {
	m := newListModel(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 8})
	// Pane height 7, list height 5: 4 row lines and the legend line.
	sendKeys(m, "G")
	if m.list.offset != len(m.list.rows)-4 {
		t.Fatalf("offset = %d, want %d", m.list.offset, len(m.list.rows)-4)
	}
	view := ansi.Strip(m.list.view(40, m.styles, true))
	if !strings.Contains(view, "›    ●  ⏳ #1 Dotfiles") {
		t.Fatalf("cursor row not visible:\n%s", view)
	}
	sendKeys(m, "g", "g")
	if m.list.offset != 0 {
		t.Fatalf("offset = %d after gg", m.list.offset)
	}
}

func TestListKeysIgnoredUnderHelpAndDetailFocus(t *testing.T) {
	m := newListModel(t)
	sendKeys(m, "?", "j", "?", "l", "j", "a")
	if m.list.cursor != 0 || m.Filters() != (Filters{}) {
		t.Fatal("list keys work under the help overlay or with the detail focus")
	}
}

func TestFiltersString(t *testing.T) {
	f := Filters{HideApproved: true, HideDrafts: true, Bots: BotsNone, Author: "bob", Label: "bug"}
	if got := f.String(); got != "no approved, no drafts, no bots, author bob, label bug" {
		t.Fatalf("String = %q", got)
	}
}

func TestAge(t *testing.T) {
	cases := map[time.Duration]string{
		-time.Minute:    "0m",
		5 * time.Minute: "5m",
		3 * time.Hour:   "3h",
		47 * time.Hour:  "47h",
		72 * time.Hour:  "3d",
	}
	for d, want := range cases {
		if got := age(d); got != want {
			t.Errorf("age(%v) = %q, want %q", d, got, want)
		}
	}
}

// TestListEmptyScopes checks a snapshot with no orgs and no PRs: the list
// shows the empty sections, and the keys do not fail.
func TestListEmptyScopes(t *testing.T) {
	m := mustNew(t, Options{Poller: newFakePoller(), Styles: testStyles(t), Me: "me", Now: fixedNow})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.Update(pollerMsg{Snapshot: &poller.Snapshot{RefreshedAt: listNow, Sections: []poller.Section{
		{Scope: scopeReview}, {Scope: scopeMine}, {Scope: scopePersonal},
	}}})
	want := []string{"Needs my review (0)", "My PRs (0)", "Personal (0)"}
	got := rowText(m)
	if len(got) != len(want) {
		t.Fatalf("rows:\n%s", strings.Join(got, "\n"))
	}
	for i := range want {
		if !strings.Contains(got[i], want[i]) {
			t.Errorf("row %d = %q, want %q", i, got[i], want[i])
		}
	}
	sendKeys(m, "j", "G", "k", "g", "g", "z", "a", "enter", "m", "/", "esc")
	if _, ok := m.Selected(); ok {
		t.Fatal("a PR is selected in an empty list")
	}
	if !strings.Contains(m.View().Content, "My PRs") {
		t.Fatalf("view:\n%s", m.View().Content)
	}
}

func TestListOrgHidesReviewAndMinePRs(t *testing.T) {
	m := newListModel(t)
	snap := listSnapshot()
	// R1 is in Needs my review and M2 is in My PRs. The org search finds both.
	snap.Sections[2].PRs = append(snap.Sections[2].PRs, snap.Sections[0].PRs[0], snap.Sections[1].PRs[1])
	m.Update(pollerMsg{Snapshot: snap})

	orgKey := sectionKey(scopeAcme)
	var org []string
	for _, r := range m.list.rows {
		if r.kind == rowPR && r.scope == scopeAcme {
			org = append(org, r.pr.ID)
		}
	}
	if want := []string{"O2", "O3", "O1"}; !slices.Equal(org, want) {
		t.Errorf("org PRs = %v, want %v", org, want)
	}
	for _, id := range []string{"R1", "M2"} {
		if !slices.ContainsFunc(m.list.rows, func(r listRow) bool { return r.kind == rowPR && r.pr.ID == id }) {
			t.Errorf("%s is not in the list", id)
		}
	}
	if got := rowText(m)[11]; got != "▾ Org acme (3 of 5)" {
		t.Errorf("org header = %q", got)
	}
	for _, e := range m.list.finderEntries() {
		if e.section == orgKey {
			if e.pr.ID == "R1" || e.pr.ID == "M2" {
				t.Errorf("finder puts %s in the org section", e.pr.ID)
			}
		}
	}
}

// commented returns a copy of p with one more comment by the author.
func commented(p model.PR, author string) model.PR {
	p.CommentCount++
	p.NewestAuthor = model.Actor{Login: author}
	return p
}

func TestListMarksAccumulate(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	a.HeadSHA = "aaa"
	b := testPR("B", "acme/api", 2, "Second", "bob")
	m := newPolledModel(t, nil, detailSnapshot(a, b))
	if len(m.list.marks) != 0 {
		t.Fatalf("marks %v after the first snapshot, want none", m.list.marks)
	}

	// The cursor stays on the section row, so no mark clears.
	a1 := commented(a, "alice")
	poll(m, refreshedSnapshot(time.Minute, a1, b))
	a2 := a1
	a2.HeadSHA = "bbb"
	poll(m, refreshedSnapshot(2*time.Minute, a2, b))
	want := map[string]markSet{"A": {Activity: true, Commits: true}}
	if !maps.Equal(m.list.marks, want) {
		t.Fatalf("marks %v, want %v", m.list.marks, want)
	}

	// A load more keeps RefreshedAt and adds no marks.
	b1 := commented(b, "bob")
	poll(m, refreshedSnapshot(2*time.Minute, a2, b1))
	if !maps.Equal(m.list.marks, want) {
		t.Fatalf("marks %v after a load more, want %v", m.list.marks, want)
	}
}

func TestListMarksClearWhenCursorLeaves(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	b := testPR("B", "acme/api", 2, "Second", "bob")
	m := newPolledModel(t, nil, detailSnapshot(a, b))

	// Rows: section, group, A, B. Put the cursor on A.
	press(m, "j", "j")
	if id := selectedID(t, m); id != "A" {
		t.Fatalf("cursor on %s, want A", id)
	}
	poll(m, refreshedSnapshot(time.Minute, commented(a, "alice"), commented(b, "bob")))
	if id := selectedID(t, m); id != "A" {
		t.Fatalf("cursor on %s after the refresh, want A", id)
	}
	if !m.list.marks["A"].Activity || !m.list.marks["B"].Activity {
		t.Fatalf("marks %v, want Activity on A and B", m.list.marks)
	}

	// A key that keeps the cursor on A keeps the marks of A.
	press(m, "space", "l")
	if !m.list.marks["A"].Activity {
		t.Fatalf("marks %v, want Activity on A while the cursor is on it", m.list.marks)
	}

	// The cursor leaves A: the marks of A clear, the marks of B stay.
	press(m, "j")
	if _, ok := m.list.marks["A"]; ok {
		t.Fatalf("marks %v, want no marks on A", m.list.marks)
	}
	if !m.list.marks["B"].Activity {
		t.Fatalf("marks %v, want Activity on B", m.list.marks)
	}

	// The cursor leaves B for a section row: the marks of B clear.
	press(m, "g", "g")
	if len(m.list.marks) != 0 {
		t.Fatalf("marks %v, want none", m.list.marks)
	}
}

func TestListMarkClearsInAllSections(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	two := func(at time.Time, p model.PR) *poller.Snapshot {
		return &poller.Snapshot{RefreshedAt: at, Sections: []poller.Section{
			{Scope: scopeReview, Total: 1, PRs: []model.PR{p}},
			{Scope: scopeMine, Total: 1, PRs: []model.PR{p}},
		}}
	}
	m := newPolledModel(t, nil, two(listNow, a))
	poll(m, two(listNow.Add(time.Minute), commented(a, "alice")))
	if !m.list.marks["A"].Activity {
		t.Fatalf("marks %v, want Activity on A", m.list.marks)
	}

	// Rows: section, group, A, section, group, A. The cursor visits the
	// first row of A and leaves it.
	press(m, "j", "j", "j")
	if _, ok := m.list.Selected(); ok {
		t.Fatalf("cursor %d is on a PR row, want the second section row", m.list.cursor)
	}
	if _, ok := m.list.marks["A"]; ok {
		t.Fatalf("marks %v, want no marks on A", m.list.marks)
	}
	press(m, "j", "j")
	if id := selectedID(t, m); id != "A" {
		t.Fatalf("cursor on %s, want A in the second section", id)
	}
	if _, ok := m.list.marks["A"]; ok {
		t.Fatalf("marks %v, want no marks on A in the second section", m.list.marks)
	}
}

// prRow returns the PR row of the ID in the first section that has it.
func prRow(t *testing.T, m *Model, id string) listRow {
	t.Helper()
	i := slices.IndexFunc(m.list.rows, func(r listRow) bool { return r.kind == rowPR && r.pr.ID == id })
	if i < 0 {
		t.Fatalf("no row for PR %s", id)
	}
	return m.list.rows[i]
}

func TestListMarkColumns(t *testing.T) {
	st := testStyles(t)
	dot := "•"
	tests := []struct {
		name  string
		mk    markSet
		field string
		style lipgloss.Style
	}{
		{"new", markSet{New: true}, "•   ", st.MarkNew},
		{"activity", markSet{Activity: true}, " •  ", st.MarkActivity},
		{"commits", markSet{Commits: true}, "  • ", st.MarkCommits},
		{"state good", markSet{State: stateGood}, "   •", st.MarkGood},
		{"state bad", markSet{State: stateBad}, "   •", st.MarkBad},
		{"all", markSet{New: true, Activity: true, Commits: true, State: stateBad}, "••••", st.MarkBad},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newListModel(t)
			m.list.marks = map[string]markSet{"R1": tt.mk}
			line := m.list.renderPR(prRow(t, m, "R1"), 120, m.styles)
			if got := ansi.Strip(line); !strings.HasPrefix(got, tt.field+"   ⏳ #11 Fix login") {
				t.Fatalf("row = %q, want the mark field %q", got, tt.field)
			}
			if !strings.Contains(line, tt.style.Render(dot)) {
				t.Fatalf("row %q has no dot in the mark color", line)
			}
		})
	}
}

func TestListUnmarkedRowKeepsAlignment(t *testing.T) {
	m := newListModel(t)
	m.list.marks = map[string]markSet{"R1": {New: true, Activity: true, Commits: true, State: stateGood}}
	marked := ansi.Strip(m.list.renderPR(prRow(t, m, "R1"), 120, m.styles))
	plain := ansi.Strip(m.list.renderPR(prRow(t, m, "R2"), 120, m.styles))
	if !strings.HasPrefix(plain, "       ⏳ #12 Bump deps") {
		t.Fatalf("unmarked row = %q", plain)
	}
	if a, b := strings.Index(marked, "⏳"), strings.Index(plain, "⏳"); lipgloss.Width(marked[:a]) != lipgloss.Width(plain[:b]) {
		t.Fatalf("icon columns differ:\n%q\n%q", marked, plain)
	}
	if lipgloss.Width(marked) != lipgloss.Width(plain) {
		t.Fatalf("row widths differ:\n%q\n%q", marked, plain)
	}
}

func TestListFoldedRowShowsMarkDot(t *testing.T) {
	m := newListModel(t)
	// Fold the Needs my review section and the acme/api group of My PRs.
	sendKeys(m, "z", "a", "}", "j", "z", "a")
	got := rowText(m)
	if got[0] != "▸ Needs my review (2)" || got[2] != "▸ acme/api (1)" {
		t.Fatalf("folded rows with no marks:\n%s", strings.Join(got, "\n"))
	}

	// R1 is in Needs my review. M2 is in the acme/api group of My PRs. M3
	// is in the open me/tool group, so it gives no dot.
	m.list.marks = map[string]markSet{"R1": {Activity: true}, "M2": {New: true}, "M3": {Commits: true}}
	got = rowText(m)
	if got[0] != "▸ Needs my review (2) •" || got[2] != "▸ acme/api (1) •" {
		t.Fatalf("folded rows with marks:\n%s", strings.Join(got, "\n"))
	}
	if got[1] != "▾ My PRs (3)" || got[3] != "▾ me/tool (2)" {
		t.Fatalf("open rows show a dot:\n%s", strings.Join(got, "\n"))
	}

	// A mark on a PR of another group does not give a dot.
	m.list.marks = map[string]markSet{"M3": {Commits: true}}
	if got := rowText(m); got[2] != "▸ acme/api (1)" {
		t.Fatalf("folded group row = %q, want no dot", got[2])
	}
}

func TestListMarkLegend(t *testing.T) {
	m := newListModel(t)
	m.Update(tea.WindowSizeMsg{Width: 200, Height: 40})
	lines := strings.Split(ansi.Strip(m.list.view(80, m.styles, true)), "\n")
	if len(lines) != m.list.height {
		t.Fatalf("view has %d lines, want the pane height %d", len(lines), m.list.height)
	}
	want := "•new •activity •commits •passed/approved •failed/changes"
	if got := lines[len(lines)-1]; got != want {
		t.Errorf("last line = %q, want %q", got, want)
	}

	// A pane of two lines has no room for the legend.
	m.list.setHeight(2)
	if v := ansi.Strip(m.list.view(80, m.styles, true)); strings.Contains(v, "•new") {
		t.Errorf("legend in a two-line pane:\n%s", v)
	}

	// The legend is cut to the width.
	if got := ansi.Strip(markLegend(10, m.styles)); lipgloss.Width(got) > 10 || !strings.HasSuffix(got, "…") {
		t.Errorf("legend at width 10 = %q", got)
	}
}

func TestListCursorRowHasSelectionBackground(t *testing.T) {
	m := newListModel(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	sendKeys(m, "j")
	on, _, _ := strings.Cut(m.styles.Selection.Render(" "), " ")
	lines := strings.Split(m.list.view(40, m.styles, true), "\n")
	row := lines[m.list.cursor-m.list.offset]
	if !strings.HasPrefix(row, on) || ansi.StringWidth(row) != 40 {
		t.Fatalf("cursor row %q: want the selection background over 40 columns", row)
	}
	if strings.Count(row, ansi.ResetStyle) != strings.Count(row, ansi.ResetStyle+on)+1 {
		t.Fatalf("cursor row %q: a reset drops the selection background", row)
	}
	for i, line := range lines {
		if i != m.list.cursor-m.list.offset && strings.Contains(line, on) {
			t.Fatalf("row %d %q has the selection background", i, line)
		}
	}
}

func TestListCursorRepo(t *testing.T) {
	m := newListModel(t)
	// Fold the acme/web group of Needs my review: row 1.
	sendKeys(m, "j", "z", "a")
	for _, tc := range []struct {
		name   string
		cursor int
		want   string
		ok     bool
	}{
		{"section row", 0, "", false},
		{"folded group row", 1, "acme/web", true},
		{"open group row", 2, "acme/api", true},
		{"PR row", 3, "acme/api", true},
		{"footer row", 16, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m.list.setCursor(tc.cursor)
			repo, ok := m.list.cursorRepo()
			if ok != tc.ok || (ok && repo.FullName() != tc.want) {
				t.Fatalf("cursor %d (%q): repo %q %v, want %q %v",
					tc.cursor, rowText(m)[tc.cursor], repo.FullName(), ok, tc.want, tc.ok)
			}
		})
	}
}

func TestListFindNextAndPrev(t *testing.T) {
	m := newListModel(t)
	sendKeys(m, "n")
	if msg := m.Status().Message(); msg != "no find query; press / to find a PR" {
		t.Fatalf("n without a query: message %q", msg)
	}
	openFinder(t, m)
	typeQuery(m, "tool")
	sendKeys(m, "esc")
	// "tool" matches M3 (row 9) and M1 (row 10).
	for i, s := range []struct {
		key  string
		want int
	}{
		{"n", 9}, {"n", 10}, {"n", 9}, {"N", 10}, {"N", 9},
	} {
		sendKeys(m, s.key)
		if m.list.cursor != s.want {
			t.Fatalf("step %d %s: cursor %d, want %d", i, s.key, m.list.cursor, s.want)
		}
	}
	if pr, ok := m.Opened(); !ok || pr.ID != "M3" {
		t.Fatalf("the detail does not follow the cursor: %v %v", pr.ID, ok)
	}
	// n works in the detail pane too, and the focus stays.
	sendKeys(m, "l", "n")
	if m.list.cursor != 10 || m.Focus() != FocusDetail {
		t.Fatalf("n in the detail pane: cursor %d, focus %v", m.list.cursor, m.Focus())
	}
	// The finder keeps the last query.
	openFinder(t, m)
	if q := m.topDialog().(*finder).query; q != "tool" {
		t.Fatalf("finder query %q, want tool", q)
	}
	clearQuery(m)
	typeQuery(m, "zzzz")
	sendKeys(m, "esc", "N")
	if msg := m.Status().Message(); msg != "no visible PR matches zzzz" || m.list.cursor != 10 {
		t.Fatalf("no match: message %q, cursor %d", msg, m.list.cursor)
	}
}

func TestFollowUpRow(t *testing.T) {
	m := newListModel(t)
	row := prRow(t, m, "R2")
	render := func() string { return ansi.Strip(m.list.renderPR(row, 100, m.styles)) }
	normal := render()
	row.pr.FollowUp = true
	due := render()
	if !strings.Contains(due, "🔁 "+row.pr.Title) || strings.Contains(due, "Follow-up needed") {
		t.Fatal(due)
	}
	if !strings.Contains(due, row.status.Icon()) || lipgloss.Width(due) != 100 {
		t.Fatal(due)
	}
	row.pr.FollowUp = false
	if render() != normal || strings.Contains(normal, "🔁") || strings.Contains(normal, "Follow-up needed") {
		t.Fatal(normal)
	}
}

func TestListLabelPickerColors(t *testing.T) {
	opts := labelOptions(t, t.TempDir(), map[string]string{"ui": "#00aa00"})
	opts.Poller = newFakePoller()
	m := mustNew(t, opts)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.Update(pollerMsg{Snapshot: listSnapshot()})
	view := func(k string) string {
		_, cmd := m.Update(key(k))
		m.Update(cmd())
		defer m.Update(CloseDialogMsg{})
		return m.topDialog().View(80)
	}
	got := view("L")
	auto := m.labels.store.Colors([]string{"backend", "bug"})
	const keys = "[j/k] move  [enter] select  [esc] cancel"
	want := "Label filter\n\n› all labels\n  " + colored(strconv.Itoa(auto["backend"]), "Backend") +
		"\n  " + colored(strconv.Itoa(auto["bug"]), "bug") + "\n  " + colored("#00aa00", "ui") + "\n\n" + keys
	if got != want {
		t.Errorf("label picker = %q, want %q", got, want)
	}
	if plain := ansi.Strip(got); plain != "Label filter\n\n› all labels\n  Backend\n  bug\n  ui\n\n"+keys {
		t.Errorf("plain label picker = %q", plain)
	}
	if got := view("u"); got != ansi.Strip(got) {
		t.Errorf("the author picker has colors: %q", got)
	}
}
