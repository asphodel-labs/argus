package tui

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/teatest/v2"
	"github.com/cli/go-gh/v2/pkg/api"

	"github.com/asphodel-labs/argus/internal/gh"
	"github.com/asphodel-labs/argus/internal/model"
	"github.com/asphodel-labs/argus/internal/poller"
)

// fakeDetailer returns the PR or the error for each PR id and counts the
// calls.
type fakeDetailer struct {
	mu    sync.Mutex
	prs   map[string]model.PR
	errs  map[string]error
	calls []string
}

func (f *fakeDetailer) PRDetail(_ context.Context, owner, repo string, n int) (model.PR, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, pr := range f.prs {
		if pr.Repo.Owner == owner && pr.Repo.Name == repo && pr.Number == n {
			f.calls = append(f.calls, id)
			if err := f.errs[id]; err != nil {
				return model.PR{}, err
			}
			return pr, nil
		}
	}
	return model.PR{}, gh.ErrNotFound
}

func (f *fakeDetailer) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeDetailer) setErr(id string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.errs == nil {
		f.errs = map[string]error{}
	}
	f.errs[id] = err
}

// fixtureTransport answers each request with one recorded response.
type fixtureTransport struct{ body []byte }

func (t fixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewReader(t.body)),
		Request:    r,
	}, nil
}

// recordedClient returns a gh client that answers each query with the
// recorded file from the gh testdata.
func recordedClient(t *testing.T, file string) *gh.Client {
	t.Helper()
	body, err := os.ReadFile("../gh/testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	c, err := gh.New(api.ClientOptions{Host: "github.com", AuthToken: "test-token", Transport: fixtureTransport{body: body}})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// clock is a time source that the tests move.
type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

// detailSnapshot has one section with the PRs.
func detailSnapshot(prs ...model.PR) *poller.Snapshot {
	return &poller.Snapshot{RefreshedAt: listNow, Sections: []poller.Section{
		{Scope: scopeReview, Total: len(prs), PRs: prs},
	}}
}

// newDetailModel returns a model with the snapshot and the cursor on the
// section row. It has no poller, so the commands run without a channel.
func newDetailModel(t *testing.T, det Detailer, now func() time.Time, snap *poller.Snapshot) *Model {
	t.Helper()
	m := mustNew(t, Options{Detail: det, Styles: testStyles(t), Me: "me", Now: now})
	run(m, m.update(tea.WindowSizeMsg{Width: 160, Height: 80}))
	m.list.setSnapshot(snap)
	return m
}

// run runs the command and gives each message to the model, until no
// command is left. It skips the timer of a status message.
func run(m *Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			run(m, c)
		}
	case clearMessageMsg:
	default:
		_, next := m.Update(msg)
		run(m, next)
	}
}

// press gives each key to the model and runs the commands. While a key
// prefix waits, the command is the which-key timer, so press skips it.
func press(m *Model, keys ...string) {
	for _, k := range keys {
		_, cmd := m.Update(key(k))
		if len(m.keys.Pending()) == 0 {
			run(m, cmd)
		}
	}
}

// detailText returns the plain text of the detail pane without the tab bar.
func detailText(m *Model) string {
	got := ansi.Strip(m.detail.view())
	if m.detail.hasSel {
		_, got, _ = strings.Cut(got, "\n")
	}
	return got
}

// tabText shows tab t and returns the plain text of the detail pane without
// the tab bar.
func tabText(m *Model, t detailTab) string {
	m.detail.setTab(t)
	return detailText(m)
}

// openAll opens every item of the detail pane.
func openAll(m *Model) {
	d := &m.detail
	d.layout()
	for _, it := range d.items {
		d.folds[it.key] = false
	}
	d.dirty = true
	d.layout()
}

// fullPR is the summary of the recorded PR in detail_full.json.
func fullPR() model.PR {
	p := testPR("PR_full", "acme/api", 42, "Add retry to the uploader", "alice")
	p.UpdatedAt = time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	return p
}

func TestDetailRenderRecordedPR(t *testing.T) {
	m := newDetailModel(t, recordedClient(t, "detail_full.json"), fixedNow, detailSnapshot(fullPR()))
	press(m, "j", "j", "enter")
	// Every item starts folded to a summary line.
	got := tabText(m, tabDiscussions)
	for _, want := range []string{
		"Threads (2)",
		"▸ upload/retry.go:17  ● · 2 comments · alice 3d ago: It matches the server limit.",
		"▸ upload/old.go:40 · outdated  ✓ Resolved · 1 comment · ghost 5d ago: Outdated note.",
		"Conversation (2)",
		"▸ renovate-bot commented · 6d ago: Bot comment.",
		"▸ bob reviewed: changes requested · 4d ago: Please add a test.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("folded detail has no %q:\n%s", want, got)
		}
	}
	for _, absent := range []string{"Why three?", "👍 2", "🚀 1"} {
		if strings.Contains(got, absent) {
			t.Errorf("folded detail has %q:\n%s", absent, got)
		}
	}

	openAll(m)
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 200})
	if bar := strings.SplitN(ansi.Strip(m.detail.view()), "\n", 2)[0]; bar != "Overview  Discussions (4)  CI (2)" {
		t.Errorf("tab bar = %q", bar)
	}
	got = tabText(m, tabOverview)
	for _, want := range []string{
		"Add retry to the uploader",
		"✗ CI failed · acme/api#42 · alice · into main",
		// detail_full.json has updatedAt 2026-11-15T12:00:00Z, 24h before fixedNow.
		"Updated 24h (" + time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC).Local().Format("2006-01-02 15:04") + ")",
		"Labels: bug, backend\nReviews: ✎ bob\nReviewers: carol, acme/core, copilot · Assignees: alice, dave\nMerge: ✓ mergeable · blocked",
		"Stack 40: 2 of 3",
		"    1 #41 Add the backoff helper merged",
		"  › 2 #42 Add retry to the uploader",
		"    3 #43 Use the retry in the CLI",
		"Description", "Retry the upload three times.", "No API change.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("Overview has no %q:\n%s", want, got)
		}
	}
	for _, absent := range []string{"Checks", "Threads", "Conversation", "upload/retry.go"} {
		if strings.Contains(got, absent) {
			t.Errorf("Overview has %q:\n%s", absent, got)
		}
	}
	got = tabText(m, tabCI)
	for _, want := range []string{"Checks (2)", "✗ test · github-actions", "⏳ lint · github-actions"} {
		if !strings.Contains(got, want) {
			t.Errorf("CI has no %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Description") || strings.Contains(got, "Threads") {
		t.Errorf("CI has more than the checks:\n%s", got)
	}
	got = tabText(m, tabDiscussions)
	if strings.Contains(got, "Checks") || strings.Contains(got, "Description") {
		t.Errorf("Discussions has the checks or the description:\n%s", got)
	}
	for _, want := range []string{
		"▾ upload/retry.go:17  ● · 2 comments\n", "bob · 4d ago", "Why three?", "👍 2", "It matches the server limit.",
		"▾ upload/old.go:40 · outdated  ✓ Resolved · 1 comment\n", "Outdated note.",
		"▾ renovate-bot commented · 6d ago\n", "Bot comment.", "🚀 1",
		"▾ bob reviewed: changes requested · 4d ago\n", "Please add a test.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("detail has no %q:\n%s", want, got)
		}
	}
	// The pending review of me is not in the reviews line.
	if strings.Contains(got, "me (") {
		t.Errorf("detail has a pending review:\n%s", got)
	}
	// The conversation is in time order: the bot comment is older.
	if strings.Index(got, "Bot comment.") > strings.Index(got, "Please add a test.") {
		t.Errorf("conversation is not in time order:\n%s", got)
	}
}

func TestPeopleLine(t *testing.T) {
	alice := model.Actor{ID: "U_a", Login: "alice"}
	team := model.Actor{ID: "T_1", Login: "acme/core", Typename: model.TypenameTeam}
	for _, c := range []struct {
		name      string
		reviewers []model.Actor
		assignees []model.Actor
		want      string
	}{
		{"both", []model.Actor{alice, team}, []model.Actor{alice}, "Reviewers: alice, acme/core · Assignees: alice"},
		{"reviewers only", []model.Actor{team}, nil, "Reviewers: acme/core"},
		{"assignees only", nil, []model.Actor{alice}, "Assignees: alice"},
		{"none", nil, nil, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := peopleLine(model.PR{RequestedReviewers: c.reviewers, Assignees: c.assignees}); got != c.want {
				t.Errorf("peopleLine = %q, want %q", got, c.want)
			}
		})
	}
}

func TestDetailNoPeopleLine(t *testing.T) {
	m := newDetailModel(t, recordedClient(t, "detail_no_checks.json"), fixedNow, detailSnapshot(fullPR()))
	press(m, "j", "j", "enter")
	got := detailText(m)
	if strings.Contains(got, "Reviewers:") || strings.Contains(got, "Assignees:") {
		t.Errorf("detail has a people line:\n%s", got)
	}
	// The PR of detail_no_checks.json has no labels.
	if strings.Contains(got, "Labels:") {
		t.Errorf("detail has a labels line:\n%s", got)
	}
}

func TestDetailColors(t *testing.T) {
	st := testStyles(t)
	m := newDetailModel(t, recordedClient(t, "detail_full.json"), fixedNow, detailSnapshot(fullPR()))
	press(m, "j", "j", "enter")
	got := m.detail.view()
	m.detail.setTab(tabCI)
	got += m.detail.view()
	for _, want := range []string{
		st.Status[model.StatusCIFailed].Render("✗"),
		st.Status[model.StatusPendingReview].Render("⏳"),
		st.Status[model.StatusChangesRequested].Render("✎ bob"),
		st.Status[model.StatusApproved].Render("✓ mergeable"),
	} {
		if !strings.Contains(got, want) {
			t.Errorf("detail has no styled %q", ansi.Strip(want))
		}
	}
}

func TestCheckIcon(t *testing.T) {
	st := testStyles(t)
	cases := []struct {
		status, conclusion string
		icon               string
		style              string
	}{
		{"COMPLETED", "SUCCESS", "✓", st.Status[model.StatusApproved].Render("x")},
		{"COMPLETED", "FAILURE", "✗", st.Status[model.StatusCIFailed].Render("x")},
		{"COMPLETED", "ERROR", "✗", st.Status[model.StatusCIFailed].Render("x")},
		{"COMPLETED", "TIMED_OUT", "✗", st.Status[model.StatusCIFailed].Render("x")},
		{"COMPLETED", "SKIPPED", "○", st.Muted.Render("x")},
		{"COMPLETED", "NEUTRAL", "○", st.Muted.Render("x")},
		{"IN_PROGRESS", "", "⏳", st.Status[model.StatusPendingReview].Render("x")},
		{"PENDING", "", "⏳", st.Status[model.StatusPendingReview].Render("x")},
	}
	for _, c := range cases {
		icon, s := checkIcon(model.Check{Status: c.status, Conclusion: c.conclusion}, st)
		if icon != c.icon || s.Render("x") != c.style {
			t.Errorf("%s/%s: icon %q, want %q; or the style is wrong", c.status, c.conclusion, icon, c.icon)
		}
	}
}

func TestDetailReviewsLine(t *testing.T) {
	rv := func(login, state string) model.Review {
		return model.Review{Author: model.Actor{Login: login}, State: state}
	}
	cases := []struct {
		name    string
		reviews []model.Review
		want    string
	}{
		{"none", nil, "none"},
		{"comment after approval keeps approval", []model.Review{rv("bob", "APPROVED"), rv("bob", "COMMENTED")}, "✓ bob"},
		{"new state replaces old", []model.Review{rv("bob", "CHANGES_REQUESTED"), rv("bob", "APPROVED")}, "✓ bob"},
		{"comment only", []model.Review{rv("carol", "COMMENTED")}, "carol (commented)"},
		{"dismissed", []model.Review{rv("bob", "APPROVED"), rv("bob", "DISMISSED")}, "bob (dismissed)"},
		{"pending is hidden", []model.Review{rv("me", "PENDING")}, "none"},
		{"order of first review", []model.Review{rv("bob", "COMMENTED"), rv("carol", "APPROVED"), rv("bob", "CHANGES_REQUESTED")}, "✎ bob, ✓ carol"},
	}
	d := newDetailPane("me", fixedNow, testStyles(t))
	b := &detailBuilder{d: &d, width: 80}
	for _, c := range cases {
		if got := ansi.Strip(b.reviewsLine(model.PR{Reviews: c.reviews})); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestDetailNoSelection(t *testing.T) {
	m := newDetailModel(t, &fakeDetailer{}, fixedNow, detailSnapshot(fullPR()))
	// The cursor is on the section row.
	if got := detailText(m); got != "No PR open. Move the cursor to a PR in the list." {
		t.Fatalf("detail = %q, want no selection", got)
	}
}

func TestDetailLoadingState(t *testing.T) {
	m := newDetailModel(t, &fakeDetailer{}, fixedNow, detailSnapshot(fullPR()))
	// Do not run the command, so the call does not return.
	press(m, "j")
	m.Update(key("j"))
	m.Update(key("enter"))
	if got := ansi.Strip(m.detail.view()); got != "Overview  Discussions  CI\nLoading acme/api#42…" {
		t.Fatalf("detail = %q, want the tab bar and the loading state", got)
	}
}

func TestDetailCacheHit(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	b := testPR("B", "acme/api", 2, "Second", "bob")
	det := &fakeDetailer{prs: map[string]model.PR{"A": a, "B": b}}
	clk := &clock{now: listNow}
	m := newDetailModel(t, det, clk.Now, detailSnapshot(a, b))

	// Rows: section, group, A, B.
	press(m, "j", "j", "space", "l", "j", "space", "l")
	if n := det.callCount(); n != 2 {
		t.Fatalf("calls = %d, want 2", n)
	}
	// The cache has no time limit: an hour later it still serves A.
	clk.now = clk.now.Add(time.Hour)
	press(m, "k", "space", "l")
	if n := det.callCount(); n != 2 {
		t.Fatalf("calls after a cache hit = %d, want 2", n)
	}
	if got := detailText(m); !strings.Contains(got, "First") {
		t.Fatalf("detail does not show A:\n%s", got)
	}
	// Keys that move the focus or the cursor send no call.
	press(m, "l", "j", "k", "h", "j", "enter")
	if n := det.callCount(); n != 2 {
		t.Fatalf("calls after keys on cached PRs = %d, want 2", n)
	}
}

func TestEnterFocusesDetailSpaceKeepsList(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	b := testPR("B", "acme/api", 2, "Second", "bob")
	det := &fakeDetailer{prs: map[string]model.PR{"A": a, "B": b}}
	m := newDetailModel(t, det, (&clock{now: listNow}).Now, detailSnapshot(a, b))

	// Rows: section, group, A, B.
	press(m, "j", "j", "space", "l")
	if pr, ok := m.Opened(); !ok || pr.ID != "A" || m.Focus() != FocusList {
		t.Fatalf("after space: opened %q %v, focus %v; want A, list", pr.ID, ok, m.Focus())
	}
	press(m, "j", "enter")
	if pr, ok := m.Opened(); !ok || pr.ID != "B" || m.Focus() != FocusDetail {
		t.Fatalf("after enter: opened %q %v, focus %v; want B, detail", pr.ID, ok, m.Focus())
	}
}

func TestDetailCursorMoveLoadsImmediately(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	b := testPR("B", "acme/api", 2, "Second", "bob")
	det := &fakeDetailer{prs: map[string]model.PR{"A": a, "B": b}}
	m := newDetailModel(t, det, fixedNow, detailSnapshot(a, b))

	press(m, "j", "j", "j", "k", "G", "g", "g", "ctrl+d", "ctrl+u")
	if n := det.callCount(); n != 2 {
		t.Fatalf("calls after cursor moves = %d, want 2", n)
	}
	// Rows: section, group, A, B. The detail pane follows the cursor.
	press(m, "g", "g", "j", "j", "space", "l", "j")
	if pr, ok := m.Opened(); !ok || pr.ID != "B" || selectedID(t, m) != "B" {
		t.Fatalf("opened %q %v, cursor on %s; want B open and the cursor on B", pr.ID, ok, selectedID(t, m))
	}
	// B is already cached.
	if got := detailText(m); !strings.Contains(got, "Second") || det.callCount() != 2 {
		t.Fatalf("calls %d, detail:\n%s", det.callCount(), got)
	}
	if m.Focus() != FocusList {
		t.Fatal("space moved the focus")
	}
	// The list marks the opened row.
	if got := rowText(m); strings.HasPrefix(got[2], "● ") || !strings.HasPrefix(got[3], "● ") {
		t.Fatalf("rows:\n%s", strings.Join(got, "\n"))
	}
	// Back on A, the cache serves the detail with no call.
	press(m, "k")
	if got := detailText(m); !strings.Contains(got, "First") || det.callCount() != 2 {
		t.Fatalf("calls %d, detail:\n%s", det.callCount(), got)
	}
	// The section and group rows keep the last PR.
	press(m, "k", "k")
	if pr, ok := m.Opened(); !ok || pr.ID != "A" || !strings.Contains(detailText(m), "First") {
		t.Fatalf("opened %q %v on the section row, want A", pr.ID, ok)
	}
	if n := det.callCount(); n != 2 {
		t.Fatalf("calls = %d, want 2", n)
	}
}

func TestDetailEnterSharesCursorLoad(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	det := &fakeDetailer{prs: map[string]model.PR{"A": a}}
	m := newDetailModel(t, det, fixedNow, detailSnapshot(a))
	press(m, "j")
	_, load := m.Update(key("j"))
	if got := detailText(m); got != "Loading acme/api#1…" || det.callCount() != 0 {
		t.Fatalf("calls %d, detail %q", det.callCount(), got)
	}
	press(m, "enter")
	run(m, load)
	if got := detailText(m); !strings.Contains(got, "First") || det.callCount() != 1 {
		t.Fatalf("calls %d, detail:\n%s", det.callCount(), got)
	}
	// enter on the cached PR sends no call.
	press(m, "h", "enter", "h", "space", "l")
	if n := det.callCount(); n != 1 {
		t.Fatalf("calls = %d, want 1", n)
	}
}

func TestDetailMouseAndFinderLoad(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	b := testPR("B", "acme/api", 2, "Second", "bob")
	det := &fakeDetailer{prs: map[string]model.PR{"A": a, "B": b}}
	m := newDetailModel(t, det, fixedNow, detailSnapshot(a, b))

	// Rows: section, group, A, B. In a list of two lines the wheel moves
	// the cursor to A and starts loading.
	run(m, m.update(tea.WindowSizeMsg{Width: 160, Height: 5}))
	_, load := m.Update(tea.MouseWheelMsg{X: 5, Y: 1, Button: tea.MouseWheelDown})
	run(m, load)
	if pr, ok := m.Opened(); !ok || pr.ID != "A" || det.callCount() != 1 {
		t.Fatalf("opened %q %v, calls %d after the wheel; want A and one call", pr.ID, ok, det.callCount())
	}
	// A click on the row of A reuses A. The top border takes line 0.
	run(m, m.update(tea.WindowSizeMsg{Width: 160, Height: 80}))
	click(m, 5, rowIndex(t, m, m.list.rows[2].key)+1)
	if got := det.calls; len(got) != 1 || got[0] != "A" {
		t.Fatalf("calls %v after a click, want [A]", got)
	}
	// A finder pick of B loads B.
	_, cmd := m.Update(finderPickMsg{entry: finderEntry{pr: b}})
	run(m, cmd)
	if got := det.calls; len(got) != 2 || got[1] != "B" {
		t.Fatalf("calls %v after a pick, want [A B]", got)
	}
	if pr, ok := m.Opened(); !ok || pr.ID != "B" || selectedID(t, m) != "B" {
		t.Fatalf("opened %q %v, want B under the cursor", pr.ID, ok)
	}
}

func TestDetailNewerSummaryReloads(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	det := &fakeDetailer{prs: map[string]model.PR{"A": a}}
	m := newDetailModel(t, det, fixedNow, detailSnapshot(a))
	press(m, "j", "j", "enter")

	// A refresh with the same summary keeps the cache.
	m.list.setSnapshot(detailSnapshot(a))
	run(m, m.syncDetail())
	if n := det.callCount(); n != 1 {
		t.Fatalf("calls = %d, want 1", n)
	}
	// A newer summary loads the detail again.
	newer := a
	newer.UpdatedAt = listNow.Add(time.Minute)
	newer.Title = "First, changed"
	det.prs["A"] = newer
	m.list.setSnapshot(detailSnapshot(newer))
	run(m, m.syncDetail())
	if n := det.callCount(); n != 2 {
		t.Fatalf("calls = %d, want 2", n)
	}
	if got := detailText(m); !strings.Contains(got, "First, changed") {
		t.Fatalf("detail does not show the new title:\n%s", got)
	}
}

// closedPoller has a closed update channel, so that run does not wait for
// the next update.
type closedPoller struct{ ch chan poller.Update }

func newClosedPoller() *closedPoller {
	ch := make(chan poller.Update)
	close(ch)
	return &closedPoller{ch: ch}
}

func (p *closedPoller) Updates() <-chan poller.Update { return p.ch }
func (p *closedPoller) RefreshNow()                   {}
func (p *closedPoller) LoadMore(poller.Scope)         {}

// newPolledModel returns a model that gets the first snapshot from the
// poller, with the cursor on the section row.
func newPolledModel(t *testing.T, det Detailer, snap *poller.Snapshot) *Model {
	t.Helper()
	m := mustNew(t, Options{Detail: det, Poller: newClosedPoller(), Styles: testStyles(t), Me: "me", Now: fixedNow})
	run(m, m.update(tea.WindowSizeMsg{Width: 160, Height: 80}))
	poll(m, snap)
	return m
}

// poll gives the snapshot to the model as a poller update.
func poll(m *Model, snap *poller.Snapshot) {
	_, cmd := m.Update(pollerMsg{Snapshot: snap})
	run(m, cmd)
}

// refreshedSnapshot is detailSnapshot with a later RefreshedAt.
func refreshedSnapshot(d time.Duration, prs ...model.PR) *poller.Snapshot {
	s := detailSnapshot(prs...)
	s.RefreshedAt = listNow.Add(d)
	return s
}

func TestDetailPreloadFirstSnapshot(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	det := &fakeDetailer{prs: map[string]model.PR{"A": a}}
	m := newPolledModel(t, det, detailSnapshot(a))
	if m.detail.hasSel {
		t.Fatal("preload opened a PR")
	}
	if n := det.callCount(); n != 1 {
		t.Fatalf("calls = %d, want 1", n)
	}
}

func TestDetailFullRefreshReusesCache(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	b := testPR("B", "acme/api", 2, "Second", "bob")
	det := &fakeDetailer{prs: map[string]model.PR{"A": a, "B": b}}
	m := newPolledModel(t, det, detailSnapshot(a, b))

	// Rows: section, group, A, B. Load A and B, and show B.
	press(m, "j", "j", "space", "l", "j", "space", "l")
	if n := det.callCount(); n != 2 {
		t.Fatalf("calls = %d, want 2", n)
	}

	// A full refresh with the same summaries reuses both entries.
	poll(m, refreshedSnapshot(time.Minute, a, b))
	if got := det.calls; len(got) != 2 {
		t.Fatalf("calls %v after a refresh, want [A B]", got)
	}

	// A full refresh with a newer summary of B sends one call.
	newer := b
	newer.UpdatedAt = listNow.Add(2 * time.Minute)
	newer.Title = "Second, changed"
	det.prs["B"] = newer
	poll(m, refreshedSnapshot(2*time.Minute, a, newer))
	if got := det.calls; len(got) != 3 || got[2] != "B" {
		t.Fatalf("calls %v after a refresh with a newer summary, want [A B B]", got)
	}
	if got := detailText(m); !strings.Contains(got, "Second, changed") {
		t.Fatalf("detail does not show the new title:\n%s", got)
	}

	// A stays cached. The newer B sorts first, so A is below it.
	press(m, "j")
	if id := selectedID(t, m); id != "A" {
		t.Fatalf("cursor on %s, want A", id)
	}
	if got := detailText(m); !strings.Contains(got, "First") || det.callCount() != 3 {
		t.Fatalf("calls %d, detail %q", det.callCount(), got)
	}
}

func TestDetailRefreshDuringCall(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	det := &fakeDetailer{prs: map[string]model.PR{"A": a}}
	m := newDetailModel(t, det, fixedNow, detailSnapshot(a))
	m.poller = newClosedPoller()
	m.snapshot = m.list.snapshot

	// Press enter on A and keep the call running.
	press(m, "j")
	_, call := m.Update(key("j"))
	press(m, "enter")
	if call == nil {
		t.Fatal("cursor started no call")
	}
	poll(m, refreshedSnapshot(time.Minute, a))
	if got := detailText(m); got != "Loading acme/api#1…" || det.callCount() != 0 {
		t.Fatalf("calls %d, detail %q during the call", det.callCount(), got)
	}
	run(m, call)
	if got := detailText(m); !strings.Contains(got, "First") || det.callCount() != 1 {
		t.Fatalf("calls %d, detail:\n%s", det.callCount(), got)
	}
}

func TestDetailLoadMoreKeepsCache(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	b := testPR("B", "acme/api", 2, "Second", "bob")
	det := &fakeDetailer{prs: map[string]model.PR{"A": a, "B": b}}
	m := newPolledModel(t, det, detailSnapshot(a))
	press(m, "j", "j", "space", "l")

	// A load more keeps RefreshedAt and adds B.
	poll(m, detailSnapshot(a, b))
	if n := det.callCount(); n != 2 {
		t.Fatalf("calls = %d, want 2", n)
	}
	press(m, "j", "k")
	if got := detailText(m); !strings.Contains(got, "First") || det.callCount() != 2 {
		t.Fatalf("calls %d, detail:\n%s", det.callCount(), got)
	}
}

func TestDetailRefreshErrorKeepsState(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	b := testPR("B", "acme/api", 2, "Second", "bob")
	det := &fakeDetailer{prs: map[string]model.PR{"A": a}}
	m := newPolledModel(t, det, detailSnapshot(a, b))
	poll(m, refreshedSnapshot(time.Minute, a, commented(b, "bob")))
	press(m, "j", "j", "space", "l")

	// A failed refresh keeps the snapshot, the cache, and the marks.
	_, cmd := m.Update(pollerMsg{Err: errors.New("HTTP 502")})
	run(m, cmd)
	if m.snapshot.RefreshedAt != listNow.Add(time.Minute) {
		t.Fatalf("snapshot RefreshedAt %v, want the last refresh", m.snapshot.RefreshedAt)
	}
	if got := detailText(m); !strings.Contains(got, "First") || det.callCount() != 1 {
		t.Fatalf("calls %d, detail:\n%s", det.callCount(), got)
	}
	if !m.list.marks["B"].Activity {
		t.Fatalf("marks %v, want Activity on B", m.list.marks)
	}
}

func TestDetailShownPRLeavesList(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	b := testPR("B", "acme/api", 2, "Second", "bob")
	det := &fakeDetailer{prs: map[string]model.PR{"A": a, "B": b}}
	m := newPolledModel(t, det, detailSnapshot(a, b))

	// Rows: section, group, A, B. Load A, then a refresh drops A.
	press(m, "j", "j", "space", "l")
	poll(m, refreshedSnapshot(time.Minute, commented(b, "bob")))

	// The cursor keeps its index and lands on B. The pane follows B and
	// does not show the detail of A.
	if id := selectedID(t, m); id != "B" {
		t.Fatalf("cursor on %s, want B", id)
	}
	if got := detailText(m); !strings.Contains(got, "Second") {
		t.Fatalf("detail %q", got)
	}
	// The comment mark alone does not change UpdatedAt.
	if got := det.calls; len(got) != 2 || got[1] != "B" {
		t.Fatalf("calls %v after the refresh, want [A B]", got)
	}
	if !m.list.marks["B"].Activity {
		t.Fatalf("marks %v, want Activity on B while the cursor is on it", m.list.marks)
	}
}

func TestDetailShownPRLeavesListReusesCursorPR(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	b := testPR("B", "acme/api", 2, "Second", "bob")
	det := &fakeDetailer{prs: map[string]model.PR{"A": a, "B": b}}
	m := newPolledModel(t, det, detailSnapshot(a, b))

	// Rows: section, group, A, B. Load B, then load and show A.
	press(m, "j", "j", "j", "space", "l", "k", "space", "l")
	if got := det.calls; len(got) != 2 || got[1] != "B" {
		t.Fatalf("calls %v, want [A B]", got)
	}

	// A refresh drops A. The cursor lands on B, which had a cached detail,
	// so the refresh reuses B.
	poll(m, refreshedSnapshot(time.Minute, b))
	if id := selectedID(t, m); id != "B" {
		t.Fatalf("cursor on %s, want B", id)
	}
	if got := det.calls; len(got) != 2 {
		t.Fatalf("calls %v after the refresh, want [A B]", got)
	}
	if got := detailText(m); !strings.Contains(got, "Second") {
		t.Fatalf("detail does not show B:\n%s", got)
	}
}

func TestDetailRefreshCursorOnSectionRow(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	b := testPR("B", "acme/api", 2, "Second", "bob")
	det := &fakeDetailer{prs: map[string]model.PR{"A": a, "B": b}}
	m := newPolledModel(t, det, detailSnapshot(a, b))

	// Rows: section, group, A, B. Load A, then move to the section row. The
	// pane keeps A.
	press(m, "j", "j", "space", "l", "k", "k")

	// The refresh keeps A, which the pane still shows.
	poll(m, refreshedSnapshot(time.Minute, a, b))
	if pr, ok := m.Opened(); !ok || pr.ID != "A" {
		t.Fatalf("opened %q %v, want A", pr.ID, ok)
	}
	if got := det.calls; len(got) != 2 || got[1] != "B" {
		t.Fatalf("calls %v after the refresh, want [A B]", got)
	}
	if got := detailText(m); !strings.Contains(got, "First") {
		t.Fatalf("detail does not show A:\n%s", got)
	}
}

func TestDetailErrorState(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	b := testPR("B", "acme/api", 2, "Second", "bob")
	det := &fakeDetailer{prs: map[string]model.PR{"A": a, "B": b}}
	det.setErr("A", errors.New("PR detail acme/api#1: HTTP 502\nmore text"))
	m := newDetailModel(t, det, fixedNow, detailSnapshot(a, b))

	press(m, "j", "j")
	got := detailText(m)
	for _, want := range []string{"Cannot load acme/api#1", "HTTP 502", "Press enter on the PR to retry."} {
		if !strings.Contains(got, want) {
			t.Errorf("error state has no %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "more text") {
		t.Errorf("error state shows more than the first line:\n%s", got)
	}
	// Other messages do not repeat the failed call.
	press(m, "k", "j")
	if n := det.callCount(); n != 1 {
		t.Fatalf("calls = %d, want 1", n)
	}
	// A second open retries; a success clears the error.
	det.setErr("A", nil)
	press(m, "enter")
	if n := det.callCount(); n != 2 {
		t.Fatalf("calls = %d, want 2", n)
	}
	if got := detailText(m); !strings.Contains(got, "First") || strings.Contains(got, "Cannot load") {
		t.Fatalf("detail after the retry:\n%s", got)
	}
}

// headerLine returns the content line of the item header that contains s.
func headerLine(t *testing.T, m *Model, s string) string {
	t.Helper()
	for _, it := range m.detail.items {
		if l := ansi.Strip(m.detail.lines[it.line]); strings.Contains(l, s) {
			return l
		}
	}
	t.Fatalf("no item header with %q", s)
	return ""
}

func TestDetailThreadFold(t *testing.T) {
	m := newDetailModel(t, recordedClient(t, "detail_full.json"), fixedNow, detailSnapshot(fullPR()))
	press(m, "j", "j", "enter", "l")

	// za without a current item does nothing.
	press(m, "z", "a")
	if strings.Contains(detailText(m), "Why three?") {
		t.Fatal("za without a current item opened a thread")
	}
	press(m, "J")
	if got := headerLine(t, m, "upload/retry.go"); !strings.HasPrefix(got, "›▸") {
		t.Fatalf("first thread is not current and folded: %q", got)
	}
	press(m, "z", "a")
	if got := detailText(m); !strings.Contains(got, "Why three?") {
		t.Fatalf("za did not open the thread:\n%s", got)
	}
	// The open header has no preview: the comments show below it.
	if got := headerLine(t, m, "upload/retry.go"); !strings.HasPrefix(got, "›▾") || strings.Contains(got, "server limit") {
		t.Fatalf("open thread header: %q", got)
	}
	press(m, "z", "a")
	if strings.Contains(detailText(m), "Why three?") {
		t.Fatal("second za did not fold the thread")
	}

	// za opens the resolved thread.
	press(m, "J")
	if got := headerLine(t, m, "upload/old.go"); !strings.HasPrefix(got, "›▸") {
		t.Fatalf("resolved thread header: %q", got)
	}
	press(m, "z", "a")
	if got := headerLine(t, m, "upload/old.go"); !strings.HasPrefix(got, "›▾") {
		t.Fatalf("za did not open the resolved thread: %q", got)
	}
}

func TestDetailThreadNavigation(t *testing.T) {
	m := newDetailModel(t, recordedClient(t, "detail_full.json"), fixedNow, detailSnapshot(fullPR()))
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 12})
	press(m, "j", "j", "enter", "l")
	openAll(m)
	d := &m.detail
	if len(d.items) != 4 {
		t.Fatalf("items = %d, want 2 threads and 2 conversation entries", len(d.items))
	}

	press(m, "J")
	if d.cur != 0 || d.offset != d.items[0].line {
		t.Fatalf("after J: cur %d offset %d, want 0 and %d", d.cur, d.offset, d.items[0].line)
	}
	if first := strings.Split(detailText(m), "\n")[0]; !strings.Contains(first, "upload/retry.go") {
		t.Fatalf("top line = %q, want the first thread", first)
	}
	press(m, "J")
	if want := min(d.items[1].line, len(d.lines)-d.height); d.cur != 1 || d.offset != want {
		t.Fatalf("after JJ: cur %d offset %d, want 1 and %d", d.cur, d.offset, want)
	}
	press(m, "K")
	if d.cur != 0 {
		t.Fatalf("after K: cur %d, want 0", d.cur)
	}
	press(m, "K")
	if d.cur != 0 {
		t.Fatalf("K on the first item: cur %d, want 0", d.cur)
	}
	press(m, "J", "J", "J", "J", "J")
	if d.cur != 3 {
		t.Fatalf("J past the end: cur %d, want 3", d.cur)
	}
	// The last item is near the end, so the offset stops at the bottom.
	if want := len(d.lines) - d.height; d.offset != want {
		t.Fatalf("offset = %d, want the bottom %d", d.offset, want)
	}
}

func TestDetailScroll(t *testing.T) {
	m := newDetailModel(t, recordedClient(t, "detail_full.json"), fixedNow, detailSnapshot(fullPR()))
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 12})
	press(m, "j", "j", "enter", "l")
	openAll(m)
	d := &m.detail
	d.layout()
	bottom := len(d.lines) - d.height
	steps := []struct {
		keys []string
		want int
	}{
		{[]string{"G"}, bottom},
		{[]string{"g", "g"}, 0},
		{[]string{"ctrl+d"}, d.height / 2},
		{[]string{"ctrl+u", "ctrl+u"}, 0},
		{[]string{"end"}, bottom},
		{[]string{"home"}, 0},
		{[]string{"pgdown"}, min(d.height, bottom)},
		{[]string{"pgup"}, 0},
	}
	for i, s := range steps {
		press(m, s.keys...)
		if d.offset != s.want {
			t.Fatalf("step %d %v: offset %d, want %d", i, s.keys, d.offset, s.want)
		}
	}
	// The detail keys do not move the list cursor.
	if id := selectedID(t, m); id != "PR_full" {
		t.Fatalf("selected = %s, want PR_full", id)
	}
}

func TestDetailNewSelectionResetsView(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	a.Threads = []model.Thread{{ID: "T1", Path: "a.go", Line: 1}}
	b := testPR("B", "acme/api", 2, "Second", "bob")
	det := &fakeDetailer{prs: map[string]model.PR{"A": a, "B": b}}
	m := newDetailModel(t, det, fixedNow, detailSnapshot(a, b))
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 10})
	press(m, "j", "j", "enter", "l", "J", "h", "h", "j", "enter")
	if m.detail.cur != -1 || m.detail.offset != 0 {
		t.Fatalf("after a new selection: cur %d offset %d, want -1 and 0", m.detail.cur, m.detail.offset)
	}
}

func TestDetailFitsWidth(t *testing.T) {
	pr := fullPR()
	pr.Title = strings.Repeat("long title ", 20)
	pr.Body = strings.Repeat("word ", 100) + "\n\n" + strings.Repeat("x", 300)
	pr.Comments = []model.Comment{{ID: "C1", Author: model.Actor{Login: "bob"}, Body: strings.Repeat("y", 300), CreatedAt: listNow}}
	det := &fakeDetailer{prs: map[string]model.PR{"PR_full": pr}}
	m := newDetailModel(t, det, fixedNow, detailSnapshot(fullPR()))
	press(m, "j", "j", "enter")
	for _, l := range strings.Split(m.detail.view(), "\n") {
		if w := ansi.StringWidth(l); w > m.detail.width {
			t.Fatalf("line width %d > %d: %q", w, m.detail.width, ansi.Strip(l))
		}
	}
	if !strings.Contains(tabText(m, tabDiscussions), "yyyy") {
		t.Fatal("the comment is not shown")
	}
}

func TestDetailTeatestFold(t *testing.T) {
	p := newFakePoller()
	tm := teatest.NewTestModel(t, mustNew(t, Options{
		Poller: p, Detail: recordedClient(t, "detail_full.json"), Styles: testStyles(t), Me: "me", Now: fixedNow,
	}), teatest.WithInitialTermSize(160, 60))
	p.ch <- poller.Update{Snapshot: detailSnapshot(fullPR())}
	waitForText(t, tm, "Needs my review")
	tm.Send(key("j"))
	tm.Send(key("j"))
	tm.Send(key("enter"))
	waitForText(t, tm, "Retry the upload three times.")
	for _, k := range []string{"l", "J", "J", "z", "a"} {
		tm.Send(key(k))
	}
	waitForText(t, tm, "Outdated note.")
	tm.Send(key("q"))
	m := finalModel(t, tm)
	if m.detail.cur != 1 {
		t.Fatalf("cur = %d, want 1", m.detail.cur)
	}
}

func TestDetailMergeQueueChangesWithoutTimestamp(t *testing.T) {
	pr := testPR("A", "acme/api", 1, "First", "alice")
	pr.ReviewDecision = model.DecisionApproved
	det := &fakeDetailer{prs: map[string]model.PR{"A": pr}}
	m := newDetailModel(t, det, fixedNow, detailSnapshot(pr))
	press(m, "j", "j", "enter")

	for _, queued := range []bool{true, false} {
		pr.IsInMergeQueue = queued
		det.prs["A"] = pr
		m.list.setSnapshot(detailSnapshot(pr))
		run(m, m.syncDetail())
		if got := detailText(m); strings.Contains(got, "⇥ In merge queue") != queued {
			t.Fatalf("queued = %v, detail:\n%s", queued, got)
		}
	}
}

func TestDetailScrollKeys(t *testing.T) {
	m := newDetailModel(t, recordedClient(t, "detail_full.json"), fixedNow, detailSnapshot(fullPR()))
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 12})
	press(m, "j", "j", "enter")
	if m.Focus() != FocusDetail {
		t.Fatal("enter does not focus the detail pane")
	}
	d := &m.detail
	d.layout()
	last := len(d.lines) - d.height
	half := max(d.height/2, 1)
	if last < d.height {
		t.Fatalf("the detail has %d lines; the test needs more than two pages", len(d.lines))
	}
	for i, s := range []struct {
		keys []string
		want int
	}{
		{[]string{"G"}, last},
		{[]string{"g", "g"}, 0},
		{[]string{"ctrl+d"}, half},
		{[]string{"ctrl+u"}, 0},
		{[]string{"pgdown"}, d.height},
		{[]string{"pgup"}, 0},
		{[]string{"end"}, last},
		{[]string{"home"}, 0},
	} {
		press(m, s.keys...)
		if d.offset != s.want {
			t.Fatalf("step %d %v: offset %d, want %d", i, s.keys, d.offset, s.want)
		}
	}
	if m.list.cursor != 2 {
		t.Fatalf("detail keys moved the list cursor to %d", m.list.cursor)
	}
}

func TestLoadKeyInBothPanes(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	det := &fakeDetailer{prs: map[string]model.PR{"A": a}}
	m := newDetailModel(t, det, fixedNow, detailSnapshot(a))

	// On the section row, <Space>l in the list loads nothing.
	press(m, "space", "l")
	if n := det.callCount(); n != 0 {
		t.Fatalf("calls on the section row = %d, want 0", n)
	}
	// Rows: section, group, A. In the detail pane, <Space>l loads the shown
	// PR, and the focus stays.
	press(m, "j", "j", "l", "space", "l")
	if n := det.callCount(); n != 1 || m.Focus() != FocusDetail {
		t.Fatalf("calls %d, focus %v; want 1, detail", n, m.Focus())
	}
	if _, ok := m.detail.cache["A"]; !ok {
		t.Fatal("the detail of A is not loaded")
	}
}

// threadPR returns a PR with the threads and the comments for the summary
// line tests.
func threadPR() model.PR {
	pr := fullPR()
	at := listNow.Add(-2 * time.Hour)
	c := func(login, body string) model.Comment {
		return model.Comment{ID: login + body, Author: model.Actor{Login: login}, Body: body, CreatedAt: at}
	}
	pr.Threads = []model.Thread{
		{ID: "R1", Path: "done.go", Line: 3, IsResolved: true, Comments: []model.Comment{c("bob", "ok")}},
		{ID: "W", Path: "wait.go", Line: 7, Comments: []model.Comment{c("me", "why?"), c("bob", "\n\n  First line  \nsecond line")}},
		{ID: "M", Path: "mine.go", Line: 9, Comments: []model.Comment{c("bob", "why?"), c("ME", "because")}},
		{ID: "O", Path: "old.go", OriginalLine: 12, Outdated: true, Comments: []model.Comment{c("bob", "old")}},
		{ID: "F", Path: "file.go", Comments: []model.Comment{c("bob", "file note")}},
		{ID: "E", Path: "empty.go", Line: 1},
	}
	pr.ThreadCount = 9
	pr.Comments = []model.Comment{c("carol", "\nLooks good.\nMore text.")}
	return pr
}

func TestDetailThreadSummary(t *testing.T) {
	det := &fakeDetailer{prs: map[string]model.PR{"PR_full": threadPR()}}
	m := newDetailModel(t, det, fixedNow, detailSnapshot(fullPR()))
	press(m, "j", "j", "enter", "l")
	got := detailText(m)
	for _, want := range []string{
		"Threads (6 of 9)",
		"▸ wait.go:7  ● · 2 comments · bob 2h ago: First line\n",
		"▸ mine.go:9  ● · 2 comments · ME 2h ago: because\n",
		"▸ old.go:12 · outdated  ● · 1 comment · bob 2h ago: old\n",
		"▸ file.go  ● · 1 comment · bob 2h ago: file note\n",
		"▸ empty.go:1  ● · 0 comments\n",
		"▸ done.go:3  ✓ Resolved · 1 comment · bob 2h ago: ok\n",
		"▸ carol commented · 2h ago: Looks good.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("detail has no %q:\n%s", want, got)
		}
	}
	// Unresolved threads come first, in the GitHub order.
	order := []string{"wait.go", "mine.go", "old.go", "file.go", "empty.go", "done.go"}
	for i := 1; i < len(order); i++ {
		if strings.Index(got, order[i-1]) > strings.Index(got, order[i]) {
			t.Errorf("%s is after %s:\n%s", order[i-1], order[i], got)
		}
	}
}

func TestDetailThreadSummaryReplyColor(t *testing.T) {
	st := testStyles(t)
	det := &fakeDetailer{prs: map[string]model.PR{"PR_full": threadPR()}}
	m := newDetailModel(t, det, fixedNow, detailSnapshot(fullPR()))
	press(m, "j", "j", "enter", "l")
	m.detail.layout()
	reply := st.Status[model.StatusNeedsReply].Render("●")
	for _, tc := range []struct {
		path string
		want bool
	}{
		{"wait.go", true},   // the last comment is from bob
		{"mine.go", false},  // the last comment is mine, in another case
		{"empty.go", false}, // no comments
		{"done.go", false},  // resolved
	} {
		var line string
		for _, it := range m.detail.items {
			if l := m.detail.lines[it.line]; strings.Contains(ansi.Strip(l), tc.path) {
				line = l
			}
		}
		if got := strings.Contains(line, reply); got != tc.want {
			t.Errorf("%s: reply color %v, want %v: %q", tc.path, got, tc.want, line)
		}
	}
}

func TestDetailThreadsTitleAllLoaded(t *testing.T) {
	m := newDetailModel(t, recordedClient(t, "detail_full.json"), fixedNow, detailSnapshot(fullPR()))
	press(m, "j", "j", "enter", "l")
	if got := detailText(m); !strings.Contains(got, "Threads (2)\n") {
		t.Fatalf("title is not Threads (2):\n%s", got)
	}
}

func TestDetailThreadHunk(t *testing.T) {
	st := testStyles(t)
	long := "@@ -1,6 +1,6 @@\n a\n b\n c\n-\told\n+\tnew\n d"
	for _, tc := range []struct {
		name, hunk string
		want       []string
		absent     []string
	}{
		{"long hunk shows the last 4 lines", long, []string{"    c", "   -    old", "   +    new", "    d"}, []string{"   a", "   b"}},
		{"short hunk skips the @@ line", "@@ -1 +1 @@\n-x\n+y", []string{"   -x", "   +y"}, []string{"@@"}},
		{"no hunk", "", nil, []string{"@@"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr := fullPR()
			pr.Threads = []model.Thread{{ID: "T", Path: "a.go", Line: 1, Hunk: tc.hunk,
				Comments: []model.Comment{{ID: "C", Author: model.Actor{Login: "bob"}, Body: "note", CreatedAt: listNow}}}}
			det := &fakeDetailer{prs: map[string]model.PR{"PR_full": pr}}
			m := newDetailModel(t, det, fixedNow, detailSnapshot(fullPR()))
			press(m, "j", "j", "enter", "l")
			openAll(m)
			d := &m.detail
			head := d.items[0].line
			// The code lines come between the header and the first comment.
			var code []string
			for _, l := range d.lines[head+1:] {
				if strings.Contains(ansi.Strip(l), "bob ·") {
					break
				}
				code = append(code, ansi.Strip(l))
			}
			if len(code) != len(tc.want) {
				t.Fatalf("code lines = %q, want %q", code, tc.want)
			}
			for i, w := range tc.want {
				if code[i] != w {
					t.Errorf("line %d = %q, want %q", i, code[i], w)
				}
			}
			got := strings.Join(d.lines, "\n")
			for _, a := range tc.absent {
				if strings.Contains(ansi.Strip(strings.Join(code, "\n")), a) {
					t.Errorf("code has %q", a)
				}
			}
			if tc.hunk == long {
				for _, want := range []string{st.MarkGood.Render("+    new"), st.MarkBad.Render("-    old")} {
					if !strings.Contains(got, want) {
						t.Errorf("no styled %q", ansi.Strip(want))
					}
				}
			}
		})
	}
}

// longThreadPR returns a PR with a long thread A and a short thread B.
func longThreadPR() model.PR {
	pr := fullPR()
	var long []model.Comment
	for i := range 10 {
		long = append(long, model.Comment{ID: "A" + strconv.Itoa(i), Author: model.Actor{Login: "bob"}, Body: "line " + strconv.Itoa(i), CreatedAt: listNow})
	}
	pr.Threads = []model.Thread{
		{ID: "A", Path: "a.go", Line: 1, Comments: long},
		{ID: "B", Path: "b.go", Line: 2, Comments: []model.Comment{{ID: "B0", Author: model.Actor{Login: "bob"}, Body: "short", CreatedAt: listNow}}},
	}
	// The PR comments make the content long enough to scroll B to the top.
	for i := range 10 {
		pr.Comments = append(pr.Comments, model.Comment{ID: "C" + strconv.Itoa(i), Author: model.Actor{Login: "carol"}, Body: "a\nb\nc", CreatedAt: listNow})
	}
	return pr
}

func TestDetailCursorFollowsScroll(t *testing.T) {
	det := &fakeDetailer{prs: map[string]model.PR{"PR_full": longThreadPR()}}
	m := newDetailModel(t, det, fixedNow, detailSnapshot(fullPR()))
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 12})
	press(m, "j", "j", "enter", "l")
	openAll(m)
	d := &m.detail
	a, b := d.items[0].line, d.items[1].line

	press(m, "J")
	if d.cur != 0 || d.offset != a {
		t.Fatalf("after J: cur %d offset %d, want 0 and %d", d.cur, d.offset, a)
	}
	// A scroll inside the long thread keeps the cursor on it, though its
	// header left the screen.
	press(m, "ctrl+d")
	if d.cur != 0 {
		t.Fatalf("ctrl+d inside thread A: cur %d, want 0", d.cur)
	}
	// Stop as soon as the header of B enters the viewport.
	for i := 0; d.offset+d.height <= b && i < 100; i++ {
		press(m, "j")
	}
	if d.cur != 1 {
		t.Fatalf("scroll to thread B: cur %d, want 1", d.cur)
	}
	if got := headerLine(t, m, "b.go"); !strings.HasPrefix(got, "›") {
		t.Fatalf("the marker is not on thread B: %q", got)
	}
	if got := headerLine(t, m, "a.go"); strings.HasPrefix(got, "›") {
		t.Fatalf("the marker stays on thread A: %q", got)
	}
	// A scroll back until B leaves the screen at the bottom moves the
	// cursor back.
	for i := 0; d.offset+d.height > b && i < 100; i++ {
		press(m, "ctrl+u")
	}
	if d.cur != 0 {
		t.Fatalf("ctrl+u back: cur %d, want 0", d.cur)
	}
	if got := headerLine(t, m, "a.go"); !strings.HasPrefix(got, "›") {
		t.Fatalf("the marker is not on thread A: %q", got)
	}
	// gg shows no header: the cursor does not change.
	press(m, "g", "g")
	if d.offset != 0 || d.cur != 0 {
		t.Fatalf("gg: offset %d cur %d, want 0 and 0", d.offset, d.cur)
	}
}

func TestDetailCursorStartsAtScroll(t *testing.T) {
	det := &fakeDetailer{prs: map[string]model.PR{"PR_full": longThreadPR()}}
	m := newDetailModel(t, det, fixedNow, detailSnapshot(fullPR()))
	press(m, "j", "j", "enter", "l")
	d := &m.detail
	// A message that is not a detail scroll keeps the state with no item.
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 79})
	run(m, m.syncDetail())
	if d.cur != -1 {
		t.Fatalf("after a resize: cur %d, want -1", d.cur)
	}
	// The pane shows every header, so the first scroll key selects the
	// first header on the screen.
	press(m, "ctrl+d")
	if d.cur != 0 {
		t.Fatalf("after ctrl+d: cur %d, want 0", d.cur)
	}
}

func TestDetailCursorFollowsScrollOutsideList(t *testing.T) {
	// The PR is not in the list, as a finder result.
	det := &fakeDetailer{prs: map[string]model.PR{"PR_full": longThreadPR()}}
	m := newDetailModel(t, det, fixedNow, detailSnapshot())
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 12})
	run(m, m.openPR(fullPR()))
	m.focus = FocusDetail
	m.detail.setTab(tabDiscussions)
	openAll(m)
	d := &m.detail
	for i := 0; d.offset < d.items[1].line && i < 100; i++ {
		press(m, "ctrl+d")
	}
	if d.cur != 1 {
		t.Fatalf("cur %d, want 1", d.cur)
	}
}

func TestDetailEnterTogglesFold(t *testing.T) {
	m := newDetailModel(t, recordedClient(t, "detail_full.json"), fixedNow, detailSnapshot(fullPR()))
	press(m, "j", "j", "enter", "l")
	before := detailText(m)
	// enter with no current item does nothing.
	press(m, "enter")
	if got := detailText(m); got != before || m.detail.cur != -1 {
		t.Fatalf("enter with no item changed the view: cur %d", m.detail.cur)
	}
	press(m, "J", "enter")
	if !strings.Contains(detailText(m), "Why three?") {
		t.Fatal("enter did not open the thread")
	}
	press(m, "enter")
	if strings.Contains(detailText(m), "Why three?") {
		t.Fatal("second enter did not fold the thread")
	}
}

func TestNextPrevPR(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	a.Threads = []model.Thread{{ID: "T1", Path: "a.go", Line: 1}}
	b := testPR("B", "acme/api", 2, "Second", "bob")
	det := &fakeDetailer{prs: map[string]model.PR{"A": a, "B": b}}
	snap := &poller.Snapshot{RefreshedAt: listNow, Sections: []poller.Section{
		{Scope: scopeReview, Total: 1, PRs: []model.PR{a}},
		{Scope: scopePersonal, Total: 2, PRs: []model.PR{b}},
	}}
	m := newDetailModel(t, det, fixedNow, snap)

	// Rows: section, group, A, section, group, B, load more.
	if m.list.rows[6].kind != rowFooter {
		t.Fatal("missing load-more row")
	}
	press(m, "j", "j", "enter", "l", "J")

	if m.detail.tab != tabDiscussions || m.detail.cur != 0 || m.Focus() != FocusDetail {
		t.Fatalf("setup: tab %v cur %d focus %v", m.detail.tab, m.detail.cur, m.Focus())
	}
	press(m, "]")
	if id := selectedID(t, m); id != "B" || m.list.cursor != 5 {
		t.Fatalf("after ]: cursor %d on %s, want 5 on B", m.list.cursor, id)
	}
	if pr, ok := m.Opened(); !ok || pr.ID != "B" || det.callCount() != 2 {
		t.Fatalf("after ]: opened %q, calls %d; want B and 2", pr.ID, det.callCount())
	}
	if m.detail.tab != tabDiscussions || m.Focus() != FocusDetail {
		t.Fatalf("after ]: tab %v focus %v, want Discussions and detail", m.detail.tab, m.Focus())
	}
	// No wrap at the end.
	press(m, "]")
	if m.list.cursor != 5 {
		t.Fatalf("] on the last PR: cursor %d", m.list.cursor)
	}
	press(m, "[")
	if id := selectedID(t, m); id != "A" || m.list.cursor != 2 || det.callCount() != 2 {
		t.Fatalf("after [: cursor %d on %s, calls %d; want 2 on A and 2 calls", m.list.cursor, id, det.callCount())
	}
	press(m, "[")
	if m.list.cursor != 2 {
		t.Fatalf("[ on the first PR: cursor %d", m.list.cursor)
	}
	for tab := tabOverview; tab < tabCount; tab++ {
		m.detail.setTab(tab)
		for _, focus := range []Focus{FocusDetail, FocusList} {
			m.focus = focus
			for _, step := range []struct {
				key, id string
				cursor  int
			}{{"[", "A", 2}, {"]", "B", 5}, {"]", "B", 5}, {"[", "A", 2}} {
				m.Update(key(step.key))
				if pr, ok := m.Opened(); !ok || pr.ID != step.id || m.list.cursor != step.cursor || m.focus != focus || m.detail.tab != tab {
					t.Fatalf("tab %v focus %v key %s: opened %s cursor %d tab %v focus %v", tab, focus, step.key, pr.ID, m.list.cursor, m.detail.tab, m.focus)
				}
			}
		}
	}
	for _, focus := range []Focus{FocusDetail, FocusList} {
		m.focus = focus
		press(m, "}")
		if m.list.cursor != 3 || m.focus != focus {
			t.Fatal("next section")
		}
		press(m, "{")
		if m.list.cursor != 0 || m.focus != focus {
			t.Fatal("previous section")
		}
	}
}

func TestTabSwitchShowsTop(t *testing.T) {
	det := &fakeDetailer{prs: map[string]model.PR{"PR_full": longThreadPR()}}
	m := newDetailModel(t, det, fixedNow, detailSnapshot(fullPR()))
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 12})
	press(m, "j", "j", "enter", "l", "J", "J")
	d := &m.detail
	if d.cur != 1 || d.offset == 0 {
		t.Fatalf("setup: cur %d offset %d", d.cur, d.offset)
	}
	press(m, "l")
	if d.tab != tabCI || d.offset != 0 || d.cur != 1 {
		t.Fatalf("CI: tab %v offset %d cur %d, want the top and cur 1", d.tab, d.offset, d.cur)
	}
	// Back on Discussions the current item stays, and its header shows.
	press(m, "h")
	if d.cur != 1 || d.offset != min(d.items[1].line, len(d.lines)-d.height) {
		t.Fatalf("Discussions: cur %d offset %d, want 1 and the header of item 1", d.cur, d.offset)
	}
	if got := headerLine(t, m, "b.go"); !strings.HasPrefix(got, "›") {
		t.Fatalf("item 1 is not current: %q", got)
	}
}

// TestCurrentItemOutsideDiscussions checks the keys that read the current
// item on Overview and CI, where the pane has no items. They do nothing,
// and the current item stays for the Discussions tab.
func TestCurrentItemOutsideDiscussions(t *testing.T) {
	env := newActionModel(t, actionPR())
	m := env.m
	env.press("l", "J", "J")
	d := &m.detail
	if d.cur != 1 {
		t.Fatalf("setup: cur %d, want 1", d.cur)
	}
	listWidth, _ := m.layout()
	for _, tab := range []detailTab{tabOverview, tabCI} {
		d.setTab(tab)
		m.focus = FocusList
		for _, k := range []string{"r", "x", "+"} {
			env.press(k)
			if msg := m.Status().Message(); msg != map[detailTab]string{tabOverview: "open Discussions with l then l", tabCI: "open Discussions with l then h"}[tab] || m.Dialogs() != 0 {
				t.Fatalf("tab %v %s: message %q, dialogs %d", tab, k, msg, m.Dialogs())
			}
		}
		m.focus = FocusDetail
		env.press("z", "a", "enter", "ctrl+d", "pgdown", "G", "ctrl+u", "g", "g")
		wheel(m, listWidth+2, 3, tea.MouseWheelDown)
		click(m, listWidth+2, 2)
		if d.cur != 1 || len(d.items) != 0 || m.Dialogs() != 0 {
			t.Fatalf("tab %v: cur %d items %d dialogs %d, want 1, 0, 0", tab, d.cur, len(d.items), m.Dialogs())
		}
	}
	d.setTab(tabDiscussions)
	if d.cur != 1 || len(env.gh.Calls()) != 0 {
		t.Fatalf("back on Discussions: cur %d calls %v, want 1 and no calls", d.cur, env.gh.Calls())
	}
	if !strings.HasPrefix(ansi.Strip(d.lines[d.items[1].line]), "›") {
		t.Fatalf("item 1 is not current: %q", ansi.Strip(d.lines[d.items[1].line]))
	}
}

func TestDetailPreloadFinderRefresh(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	b := testPR("B", "acme/api", 2, "Second", "bob")
	c := testPR("C", "acme/api", 3, "Third", "carol")
	x := testPR("X", "acme/api", 4, "Older", "dan")
	det := &fakeDetailer{prs: map[string]model.PR{"A": a, "B": b, "C": c, "X": x}}
	m := newPolledModel(t, det, detailSnapshot())
	m.list.setSnapshot(detailSnapshot(a, b, c))
	batch := m.syncDetail()().(tea.BatchMsg)
	m.handleFinderPick(finderEntry{pr: x})
	poll(m, refreshedSnapshot(time.Minute, a, b, c))
	_, next := m.Update(batch[0]())
	if m.detail.running["X"] == nil || next == nil {
		t.Fatalf("finder lost priority, pending %v", m.detail.order)
	}
	poll(m, refreshedSnapshot(2*time.Minute, a, b, c))
	run(m, next)
	run(m, batch[1])
	if strings.Join(det.calls, "") != "AXCB" || m.Focus() != FocusDetail || !strings.Contains(detailText(m), "Older") {
		t.Fatalf("calls %v, focus %v, detail %q", det.calls, m.Focus(), detailText(m))
	}
}

func TestDetailPreloadStaleFailure(t *testing.T) {
	for _, change := range []string{"timestamp", "queue"} {
		t.Run(change, func(t *testing.T) {
			a := testPR("A", "acme/api", 1, "First", "alice")
			det := &fakeDetailer{prs: map[string]model.PR{"A": a}}
			m := newPolledModel(t, det, detailSnapshot(a))
			press(m, "j", "j")
			if change == "timestamp" {
				a.UpdatedAt = a.UpdatedAt.Add(time.Minute)
			} else {
				a.IsInMergeQueue = !a.IsInMergeQueue
			}
			det.setErr("A", errors.New("offline"))
			m.list.setSnapshot(refreshedSnapshot(time.Minute, a))
			cmd := m.syncDetail()
			if _, ok := m.detail.entry(); ok || !strings.Contains(detailText(m), "Loading") {
				t.Fatal("stale detail available during reload")
			}
			run(m, cmd)
			if _, ok := m.detail.entry(); ok || !strings.Contains(detailText(m), "offline") {
				t.Fatalf("detail after failure %q", detailText(m))
			}
		})
	}
}

func TestDetailPreloadRemovedShown(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	b := testPR("B", "acme/api", 2, "Second", "bob")
	det := &fakeDetailer{prs: map[string]model.PR{"A": a, "B": b}}
	m := newPolledModel(t, det, detailSnapshot(a, b))
	press(m, "j", "j", "k", "k")
	a.Title = "Merged first"
	det.prs["A"] = a
	poll(m, changedSnapshot([]string{"A", "B"}))
	if strings.Join(det.calls, "") != "ABA" || !strings.Contains(detailText(m), a.Title) {
		t.Fatalf("calls %v, detail %q", det.calls, detailText(m))
	}
}

func TestDetailPreloadPriority(t *testing.T) {
	det := &fakeDetailer{prs: map[string]model.PR{}}
	var prs []model.PR
	for i, id := range []string{"A", "B", "C", "D", "E", "F"} {
		pr := testPR(id, "acme/api", i+1, id, "alice")
		det.prs[id] = pr
		prs = append(prs, pr)
	}
	snap := detailSnapshot(prs...)
	m := newDetailModel(t, det, fixedNow, snap)
	m.list.toggleFold()
	snap.Sections = append(snap.Sections, poller.Section{PRs: prs[:1]})
	batch := m.syncDetail()().(tea.BatchMsg)
	if len(batch) != 2 || len(m.detail.pending) != 4 {
		t.Fatalf("started %d, pending %v", len(batch), m.detail.order)
	}
	m.list.toggleFold()
	press(m, "j", "j", "j", "j", "j", "j", "space", "l")
	if selectedID(t, m) != "E" || det.callCount() != 0 {
		t.Fatalf("selection %s calls %v", m.cursorID, det.calls)
	}
	m.list.setSnapshot(detailSnapshot(prs[:5]...))
	run(m, m.syncDetail())
	run(m, batch[0])
	run(m, batch[1])
	if strings.Join(det.calls, "") != "AECDB" || m.detail.sel.ID != "E" || m.Focus() != FocusList {
		t.Fatalf("calls %v, opened %s, focus %v", det.calls, m.detail.sel.ID, m.Focus())
	}
}

func TestDetailPreloadObsolete(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	det := &fakeDetailer{prs: map[string]model.PR{"A": a}}
	m := newDetailModel(t, det, fixedNow, detailSnapshot(a))
	old := m.syncDetail()()
	for i := 1; i <= 2; i++ {
		a.UpdatedAt = listNow.Add(time.Duration(i) * time.Minute)
		m.list.setSnapshot(detailSnapshot(a))
		run(m, m.syncDetail())
		checkPreload(t, m, 0, 2)
	}
	det.prs["A"] = a
	_, next := m.Update(old)
	checkPreload(t, m, 1, 2)
	if _, ok := m.detail.cache["A"]; ok || next == nil {
		t.Fatal("obsolete detail accepted or follow-up missing")
	}
	run(m, next)
	run(m, m.syncDetail())
	if det.callCount() != 2 || !m.detail.cache["A"].summary.matches(a) {
		t.Fatalf("calls %v", det.calls)
	}
	for _, invalidate := range []func() tea.Cmd{
		func() tea.Cmd { m.list.setSnapshot(changedSnapshot([]string{"A"}, a)); return m.syncDetail() },
		func() tea.Cmd { return m.refreshDetail("A") },
	} {
		before := det.callCount()
		pending := invalidate()
		run(m, invalidate())
		run(m, pending)
		if det.callCount() != before+2 {
			t.Fatalf("calls %v", det.calls)
		}
	}
}

func TestDetailPreloadFailure(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	b := testPR("B", "acme/api", 2, "Second", "bob")
	c := testPR("C", "acme/api", 3, "Third", "carol")
	det := &fakeDetailer{prs: map[string]model.PR{"A": a, "B": b, "C": c}}
	det.setErr("A", errors.New("offline"))
	m := newPolledModel(t, det, detailSnapshot(a, b, c))
	if strings.Join(det.calls, "") != "ACB" || m.detail.errs["A"] == nil {
		t.Fatalf("calls %v", det.calls)
	}
	det.setErr("A", nil)
	poll(m, refreshedSnapshot(time.Minute, a, b, c))
	if strings.Join(det.calls, "") != "ACBA" || m.detail.errs["A"] != nil {
		t.Fatalf("retry calls %v", det.calls)
	}
}

func (f *fakeDetailer) PRFileDiff(context.Context, model.PR, model.ChangedFile) (string, bool, error) {
	panic("unexpected file fetch")
}

func (f *fakeDetailer) PRFiles(context.Context, model.Repo, int) ([]model.ChangedFile, error) {
	return nil, nil
}

type changesDetailer struct {
	*fakeDetailer
	files    map[int][]model.ChangedFile
	requests []int
	err      error
}

func (f *changesDetailer) PRFiles(_ context.Context, _ model.Repo, n int) ([]model.ChangedFile, error) {
	f.requests = append(f.requests, n)
	return f.files[n], f.err
}

func overviewFixture() (model.PR, *changesDetailer) {
	pr := testPR("A", "acme/api", 1, "First", "alice")
	pr.Body = "Existing description"
	pr.ChangeTotals = &model.ChangeTotals{ChangedFiles: new(1), Additions: new(1), Deletions: new(1)}
	file := model.ChangedFile{Filename: "file.go", Additions: new(1), Deletions: new(1), Patch: "@@ -1,2 +1,2 @@\n context\n-old\n+" + strings.Repeat("x", 39)}
	return pr, &changesDetailer{fakeDetailer: &fakeDetailer{prs: map[string]model.PR{"A": pr}}, files: map[int][]model.ChangedFile{1: {file}}}
}

func overviewLines(m *Model) string {
	m.detail.layout()
	return ansi.Strip(strings.Join(m.detail.lines, "\n"))
}

func TestOverviewChangesSize(t *testing.T) {
	pr, det := overviewFixture()
	det.files[1][0].Patch = "@@ -1,36 +1,36 @@\n" + strings.Repeat(" context\n", 35) + "-old\n+" + strings.Repeat("x", 39)
	m := newDetailModel(t, det, fixedNow, detailSnapshot(pr))
	run(m, m.openPR(pr))
	d := &m.detail
	for _, s := range []struct {
		width, height int
		diff          bool
	}{
		{40, 2, true}, {39, 2, true}, {39, 1, false}, {40, 2, true}, {39, 3, true}, {39, 60, true},
	} {
		d.offset = 1000
		d.setSize(s.width, s.height+1)
		got := overviewLines(m)
		_, body, ok := strings.Cut(got, "Changes\n")
		if !ok || !strings.Contains(got, "Existing description") || d.offset > max(0, len(d.lines)-d.height) {
			t.Fatalf("%v offset %d: %s", s, d.offset, got)
		}
		if s.diff {
			want := "+" + strings.Repeat("x", 39)
			if s.width == 39 {
				want = "+" + strings.Repeat("x", 37) + "…"
			}
			if !strings.HasPrefix(body, " ▾ --- a/file.go\n+++ b/file.go\n@@ -1,36 +1,36 @@\n"+strings.Repeat(" context\n", 35)+"-old\n+") || strings.Split(body, "-old\n")[1] != want {
				t.Fatalf("%v: %s", s, body)
			}
		} else if strings.Contains(body, "@@") || !strings.Contains(body, "file.go  +1 -1") || !strings.Contains(body, "PR totals") {
			t.Fatalf("%v: %s", s, body)
		}
	}
	if len(det.requests) != 1 || det.callCount() != 1 {
		t.Fatal(det.requests)
	}
}

func overviewLongFixture() (model.PR, *changesDetailer) {
	pr, det := overviewFixture()
	det.files[1][0].Patch = "@@ -1,34 +1,34 @@\n" + strings.Repeat(" context\n", 32) + " " + strings.Repeat("y", 39) + "\n-old\n+" + strings.Repeat("x", 18000)
	return pr, det
}

func TestOverviewChangesLongLine(t *testing.T) {
	pr, det := overviewLongFixture()
	m := newDetailModel(t, det, fixedNow, detailSnapshot(pr))
	run(m, m.openPR(pr))
	m.focus = FocusDetail
	for _, width := range []int{40, 39, 80} {
		m.detail.setSize(width, 3)
		cut := "-old\n+" + strings.Repeat("x", width-2) + "…"
		if got := overviewLines(m); !strings.HasSuffix(got, cut) {
			t.Fatalf("width %d: %.700s", width, got)
		}
		press(m, "w")
		got := strings.ReplaceAll(overviewLines(m), "\n", "")
		if !strings.HasSuffix(got, "-old+"+strings.Repeat("x", 18000)) {
			t.Fatalf("wrap at %d: %.700s", width, got)
		}
		press(m, "w")
	}
	if len(det.requests) != 1 || det.callCount() != 1 {
		t.Fatal(det.requests)
	}
}

func TestOverviewChangesFallback(t *testing.T) {
	for _, tc := range []struct {
		name string
		file model.ChangedFile
		want string
	}{
		{"binary", model.ChangedFile{Binary: true, Additions: new(0), Deletions: new(3)}, "asset (binary)  +0 -3"},
		{"missing", model.ChangedFile{Additions: new(5)}, "asset  +5 -unavailable"},
		{"truncated context", model.ChangedFile{Patch: "@@ -1,2 +1,2 @@\n-old\n+new"}, "Incomplete patch"},
		{"missing hunk", model.ChangedFile{Patch: "@@ -1 +1 @@\n-old\n+new", Additions: new(2)}, "Incomplete patch"},
		{"total mismatch", model.ChangedFile{Patch: "@@ -0,0 +1 @@\n+new"}, "Incomplete patches"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr, det := overviewFixture()
			tc.file.Filename = "asset"
			det.files[1] = []model.ChangedFile{tc.file}
			m := newDetailModel(t, det, fixedNow, detailSnapshot(pr))
			run(m, m.openPR(pr))
			got := overviewLines(m)
			if len(m.detail.items) != 1 || !strings.Contains(got, "▸ asset") || !strings.Contains(got, tc.want) || !strings.Contains(got, "PR totals") || strings.Contains(got, "@@") || strings.Contains(got, "(binary)") != tc.file.Binary {
				t.Fatal(got)
			}
		})
	}
}

func TestOverviewChangesStates(t *testing.T) {
	pr, det := overviewFixture()
	pr.ChangeTotals = &model.ChangeTotals{ChangedFiles: new(5), Additions: new(45)}
	det.prs["A"] = pr
	m := newDetailModel(t, det, fixedNow, detailSnapshot(pr))
	_, load := m.Update(m.openPR(pr)())
	if got := overviewLines(m); !strings.Contains(got, "Loading changes") || !strings.Contains(got, "Existing description") {
		t.Fatal(got)
	}
	run(m, load)
	if got := overviewLines(m); !strings.Contains(got, "Partial file list") || !strings.Contains(got, "files 5, additions 45, deletions unavailable") || !strings.Contains(got, "file.go  +1 -1") || strings.Contains(got, "@@") {
		t.Fatal(got)
	}
	det.files[1] = nil
	det.err = errors.New("offline")
	run(m, m.refreshDetail("A"))
	if got := overviewLines(m); !strings.Contains(got, "Cannot load changes") || !strings.Contains(got, "Existing description") {
		t.Fatal(got)
	}
	det.err = nil
	pr.ChangeTotals = &model.ChangeTotals{ChangedFiles: new(0)}
	det.prs["A"] = pr
	run(m, m.refreshDetail("A"))
	if got := overviewLines(m); !strings.Contains(got, "No changes.") || !strings.Contains(got, "Existing description") {
		t.Fatal(got)
	}
}

func checkPreload(t *testing.T, m *Model, n, total int) {
	t.Helper()
	if got, size := m.detail.preloadProgress(); got != n || size != total {
		t.Fatalf("progress %d/%d, want %d/%d", got, size, n, total)
	}
}

func TestDetailPreloadProgress(t *testing.T) {
	a := testPR("A", "acme/api", 1, "A", "alice")
	b := testPR("B", "acme/api", 2, "B", "bob")
	c := testPR("C", "acme/api", 3, "C", "carol")
	d := testPR("D", "acme/api", 4, "D", "dan")
	det := &fakeDetailer{prs: map[string]model.PR{"A": a, "B": b, "C": c, "D": d}}
	m := newDetailModel(t, det, fixedNow, detailSnapshot(a, b, c))
	batch := m.syncDetail()().(tea.BatchMsg)
	checkPreload(t, m, 0, 3)
	_, third := m.Update(batch[0]())
	checkPreload(t, m, 1, 3)
	for _, snap := range []*poller.Snapshot{detailSnapshot(a, b, c, d), detailSnapshot(a, b, c, d), detailSnapshot(a, b, c)} {
		m.list.setSnapshot(snap)
		run(m, m.syncDetail())
		checkPreload(t, m, 1, len(snap.Sections[0].PRs))
	}
	run(m, batch[1])
	checkPreload(t, m, 2, 3)
	run(m, third)
	checkPreload(t, m, 0, 0)
	if m.syncDetail() != nil {
		t.Fatal("fresh cache scheduled work")
	}
	checkPreload(t, m, 0, 0)
	det.setErr("A", errors.New("offline"))
	det.setErr("B", errors.New("offline"))
	m.list.setSnapshot(changedSnapshot([]string{"A", "B"}, a, b, c))
	batch = m.syncDetail()().(tea.BatchMsg)
	checkPreload(t, m, 0, 2)
	run(m, batch[0])
	checkPreload(t, m, 1, 2)
	run(m, batch[1])
	checkPreload(t, m, 0, 0)
}

func TestDetailPreloadFiles(t *testing.T) {
	a := testPR("A", "acme/api", 1, "A", "alice")
	a.ChangeTotals = &model.ChangeTotals{ChangedFiles: new(1)}
	m := newDetailModel(t, &fakeDetailer{prs: map[string]model.PR{"A": a}}, fixedNow, detailSnapshot(a))
	_, files := m.Update(m.syncDetail()())
	checkPreload(t, m, 1, 2)
	run(m, files)
	checkPreload(t, m, 0, 0)
}

func overviewFilesModel(t *testing.T) (*Model, *changesDetailer) {
	t.Helper()
	pr, det := overviewFixture()
	pr.Threads = actionPR().Threads
	pr.ChangeTotals = &model.ChangeTotals{ChangedFiles: new(3), Additions: new(2), Deletions: new(2)}
	det.files[1] = []model.ChangedFile{
		{Filename: "add.go", Status: "added", Patch: "@@ -0,0 +1 @@\n+func added() {}"},
		{Filename: "gone.go", Status: "removed", Patch: "@@ -1 +0,0 @@\n-func gone() {}"},
		{Filename: "new.go", PreviousFilename: "old.go", Status: "renamed", Patch: "@@ -1 +1 @@\n-oldName\n+newName"},
	}
	other := pr
	other.ID, other.Number = "B", 2
	det.prs["A"], det.prs["B"] = pr, other
	det.files[2] = det.files[1]
	m := newDetailModel(t, det, fixedNow, detailSnapshot(pr, other))
	run(m, m.openPR(pr))
	m.focus = FocusDetail
	m.detail.layout()
	return m, det
}

func TestOverviewChangesFiles(t *testing.T) {
	m, det := overviewFilesModel(t)
	d := &m.detail
	check := func(want ...string) {
		t.Helper()
		got := overviewLines(m)
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Fatalf("missing %q in %s", w, got)
			}
		}
	}
	check("▾ --- /dev/null\n+++ b/add.go", "▾ --- a/gone.go\n+++ /dev/null", "▾ --- a/old.go\n+++ b/new.go", "func added", "func gone", "+newName")
	press(m, "J")
	check("›▾ --- /dev/null")
	raw := strings.Join(d.lines, "\n")
	press(m, "z", "a", "J", "enter", "J", "enter")
	check("▸ --- /dev/null\n+++ b/add.go", "▸ --- a/gone.go\n+++ /dev/null", "›▸ --- a/old.go\n+++ b/new.go")
	if strings.Contains(overviewLines(m), "@@") {
		t.Fatal(overviewLines(m))
	}
	press(m, "K", "enter")
	check("›▾ --- a/gone.go", "func gone", "▸ --- a/old.go", "▸ --- /dev/null")
	press(m, "J", "enter", "K", "K", "enter")
	if got := strings.Join(d.lines, "\n"); got != raw || !strings.Contains(got, "38;2;255;123;114") {
		t.Fatal(got)
	}
	press(m, "enter", "l", "J", "J", "enter")
	if d.cur != 1 || d.isFolded("T2") {
		t.Fatal(overviewLines(m))
	}
	press(m, "h", "J", "J")
	check("▸ --- /dev/null", "›▾ --- a/old.go")
	if _, ok := m.currentItem(); ok {
		t.Fatal("file targeted by discussion action")
	}
	m.github = &fakeGitHub{}
	m.Update(key("r"))
	if d.compose != nil || m.Dialogs() != 0 || !strings.Contains(m.Status().Message(), "open Discussions") {
		t.Fatal(m.Status().Message())
	}
	press(m, "l")
	if d.cur != 1 || d.isFolded("T2") {
		t.Fatal(overviewLines(m))
	}
	press(m, "l", "J", "enter", "z", "a")
	if len(d.items) != 0 || strings.Contains(m.helpView(), "Next file") {
		t.Fatal(m.helpView())
	}
	press(m, "h", "h")
	d.setSize(42, 8)
	check("▸ --- /dev/null")
	run(m, m.openPR(det.prs["B"]))
	check("▾ --- /dev/null", "func added")
	run(m, m.openPR(det.prs["A"]))
	check("▸ --- /dev/null")
	if len(det.requests) != 2 {
		t.Fatal(det.requests)
	}
}

func TestOverviewChangesFoldedLimit(t *testing.T) {
	pr, det := overviewLongFixture()
	m := newDetailModel(t, det, fixedNow, detailSnapshot(pr))
	run(m, m.openPR(pr))
	m.focus = FocusDetail
	d := &m.detail
	d.setSize(40, 3)
	press(m, "J", "enter")
	if got := overviewLines(m); !strings.Contains(got, "›▸ ---") || strings.Contains(got, "@@") {
		t.Fatal(got)
	}
	d.setSize(39, 2)
	got := overviewLines(m)
	if len(d.items) != 1 || !strings.Contains(got, "›▸ file.go") || !strings.Contains(got, "Diff exceeds 20 screens.") || !strings.Contains(got, "file.go  +1 -1") || !strings.Contains(m.helpView(), "Next file") {
		t.Fatal(got)
	}
	press(m, "J", "enter", "z", "a")
	d.setSize(40, 3)
	if got := overviewLines(m); !strings.Contains(got, "▸ ---") || strings.Contains(got, "@@") || len(det.requests) != 1 {
		t.Fatal(got, det.requests)
	}
}

func TestDetailItemNavigation(t *testing.T) {
	t.Run("after last thread", func(t *testing.T) {
		pr := longThreadPR()
		pr.Threads = pr.Threads[:1]
		pr.Comments = nil
		env := newActionModel(t, pr)
		env.m.Update(tea.WindowSizeMsg{Width: 160, Height: 12})
		env.press("l", "J", "enter")
		d := &env.m.detail
		end := len(d.lines) - d.height
		for off := d.offset + 1; off <= end; off++ {
			env.press("j")
			if d.offset != off || d.cur != 0 {
				t.Fatalf("offset %d want %d, item %d", d.offset, off, d.cur)
			}
		}
		if !strings.Contains(detailText(env.m), "No comments.") {
			t.Fatal(detailText(env.m))
		}
		env.press("down", "up")
		if d.offset != end-1 || d.cur != 0 {
			t.Fatal(d.offset, d.cur)
		}
	})

	for _, tc := range []struct {
		name   string
		tab    detailTab
		height int
		folded bool
	}{
		{"threads", tabDiscussions, 12, false},
		{"files", tabOverview, 12, false},
		{"conversation fits", tabDiscussions, 100, false},
		{"diff fits", tabOverview, 100, false},
		{"folded discussions", tabDiscussions, 20, true},
		{"folded files", tabOverview, 40, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr, det := overviewFixture()
			pr.Threads = longThreadPR().Threads
			pr.Threads[1].Comments[0].Body = strings.Repeat("body\n", 15)
			pr.Comments = []model.Comment{{ID: "C", Body: "comment"}}
			pr.Reviews = []model.Review{{ID: "R", Body: "review", SubmittedAt: listNow}}
			pr.ChangeTotals = &model.ChangeTotals{ChangedFiles: new(3)}
			patch := "@@ -0,0 +1,15 @@\n" + strings.Repeat("+code\n", 15)
			det.files[1] = []model.ChangedFile{{Filename: "first", Patch: patch}, {Filename: "second", Patch: patch}, {Filename: "third", Patch: "@@ -0,0 +1 @@\n+short"}}
			det.prs[pr.ID] = pr
			m := newDetailModel(t, det, fixedNow, detailSnapshot(pr))
			m.Update(tea.WindowSizeMsg{Width: 160, Height: tc.height})
			run(m, m.openPR(pr))
			m.focus = FocusDetail
			d := &m.detail
			d.setTab(tc.tab)
			if tc.folded && tc.tab == tabOverview {
				for _, it := range d.items {
					d.fileFolds[fileKey{pr.ID, it.key}] = true
				}
				d.dirty = true
				d.layout()
			} else if !tc.folded {
				openAll(m)
			}
			if len(d.items) < 3 || tc.tab == tabDiscussions && (len(d.items) != 4 || d.items[3].kind != itemReview) {
				t.Fatal(detailText(m))
			}
			check := func(index, offset int) {
				t.Helper()
				if *d.itemCursor() != index || d.offset != offset {
					t.Fatalf("item %d offset %d, want %d at %d", *d.itemCursor(), d.offset, index, offset)
				}
				it := d.items[index]
				if it.end <= offset || it.line >= offset+d.height || !strings.HasPrefix(ansi.Strip(d.lines[it.line]), "›") {
					t.Fatalf("selection %+v outside view or unmarked: %s", it, detailText(m))
				}
			}
			if tc.height != 12 {
				if len(d.lines) > d.height {
					t.Fatal("fixture exceeds viewport")
				}
				for i, it := range d.items {
					press(m, "j")
					check(i, 0)
					if tc.folded && it.end-it.line != it.headerRows {
						t.Fatal(it)
					}
				}
				press(m, "down")
				check(len(d.items)-1, 0)
				for i := len(d.items) - 2; i >= 0; i-- {
					press(m, "up")
					check(i, 0)
				}
				press(m, "k")
				check(0, 0)
				return
			}
			first, second := d.items[0], d.items[1]
			press(m, "J")
			check(0, first.line)
			for off := first.line + 1; off <= second.line-d.height; off++ {
				press(m, "down")
				check(0, off)
			}
			press(m, "j")
			entryOffset := second.line + second.headerRows - d.height
			check(1, entryOffset)
			press(m, "up")
			check(0, entryOffset)
			for off := entryOffset - 1; off >= first.line; off-- {
				press(m, "k")
				check(0, off)
			}
			press(m, "up")
			check(0, first.line-1)
			press(m, "j", "j", "J")
			check(1, second.line)
			// From the top of the second item the previous end is hidden.
			press(m, "k")
			check(0, first.end-d.height)
			press(m, "J")
			press(m, "down", "K")
			check(0, first.line)
		})
	}
}

func TestDetailResolvedThreadStyle(t *testing.T) {
	st := testStyles(t)
	pr := threadPR()
	pr.Threads[0].Hunk = "-before\n+after"
	det := &fakeDetailer{prs: map[string]model.PR{"PR_full": pr}}
	m := newDetailModel(t, det, fixedNow, detailSnapshot(fullPR()))
	press(m, "j", "j", "enter", "l", "J", "z", "a", "J", "J", "J", "J", "J")
	for _, arrow := range []string{"▸", "▾"} {
		if arrow == "▾" {
			press(m, "z", "a")
		}
		m.detail.layout()
		raw := strings.Join(m.detail.lines, "\n")
		plain := ansi.Strip(raw)
		if strings.Count(plain, "✓ Resolved") != 1 || !strings.Contains(plain, "›"+arrow+" done.go:3  ✓ Resolved · 1 comment") {
			t.Fatalf("unexpected resolved header:\n%s", plain)
		}
		want := []string{
			st.Title.Render("›") + arrow + " " + st.Muted.Render("done.go:3"),
			st.Muted.Render("✓ Resolved") + st.Muted.Render(" · 1 comment"),
			"▾ wait.go:7  " + st.Status[model.StatusNeedsReply].Render("●"),
			lipgloss.NewStyle().Bold(true).Render("bob"),
			"▸ carol commented" + st.Muted.Render(" · 2h ago") + ": Looks good.",
		}
		if arrow == "▸" {
			want = append(want, st.Muted.Render(" · bob 2h ago")+st.Muted.Render(": ok"))
		} else {
			want = append(want, st.Muted.Render("bob"), "\n     ok\n", st.MarkBad.Render("-before"), st.MarkGood.Render("+after"))
		}
		for _, part := range want {
			if !strings.Contains(raw, part) {
				t.Errorf("missing %q in %q", part, raw)
			}
		}
	}
}

type onDemandDetailer struct {
	*changesDetailer
	calls []string
}

func (f *onDemandDetailer) PRFileDiff(_ context.Context, pr model.PR, file model.ChangedFile) (string, bool, error) {
	key := pr.ID + "/" + pr.HeadSHA + "/" + file.Filename
	f.calls = append(f.calls, key)
	if file.Filename == "unknown" {
		return "", true, nil
	}
	if file.Filename == "retry" && !slices.Contains(f.calls[:len(f.calls)-1], key) {
		return "", false, errors.New("offline")
	}
	return "@@ -1 +1 @@\n-old\n+" + key, false, nil
}

func TestOverviewChangesOnDemand(t *testing.T) {
	pr, base := overviewFixture()
	pr.BaseSHA, pr.HeadSHA = "base", "one"
	base.prs["A"] = pr
	det := &onDemandDetailer{changesDetailer: base}
	base.files[1][0].Patch = "@@ -1,101 +1,101 @@\n" + strings.Repeat(" context\n", 100) + "-old\n+last"
	m := newDetailModel(t, det, fixedNow, detailSnapshot(pr))
	run(m, m.openPR(pr))
	m.focus = FocusDetail
	d := &m.detail
	check := func(want string, n int) {
		t.Helper()
		got := overviewLines(m)
		if !strings.Contains(got, want) || len(det.calls) != n {
			t.Fatalf("want %q, calls %v, got %s", want, det.calls, got)
		}
	}
	d.setSize(60, 5)
	check("Diff exceeds 20 screens", 0)
	press(m, "J", "enter")
	check("+last", 0)
	d.setSize(70, 4)
	check("+last", 0)
	press(m, "z", "a")
	check("›▸ file.go", 0)

	base.files[1] = []model.ChangedFile{
		{Filename: "same"},
		{Filename: "retry", Patch: "@@ -1 +1 @@\n-old"},
		{Filename: "binary", Binary: true},
		{Filename: "unknown", Patch: "invalid"},
		{Filename: "truncated", Truncated: true, Patch: "@@ -1 +1 @@\n-old\n+new"},
	}
	pr.ChangeTotals = &model.ChangeTotals{ChangedFiles: new(6)}
	base.prs["A"] = pr
	run(m, m.refreshDetail("A"))
	d.setSize(70, 50)
	check("Partial file list.", 0)
	press(m, "j", "k", "J", "K")
	check("›▸ same", 0)
	x, _ := m.layout()
	_, pending := m.Update(tea.MouseClickMsg{X: x + 2, Y: d.items[0].line - d.offset + 2, Button: tea.MouseLeft})
	if pending == nil {
		t.Fatal("missing click load")
	}
	check("Loading diff", 0)
	press(m, "enter", "enter")
	d.setSize(65, 40)
	check("Loading diff", 0)
	press(m, "j", "enter")
	check("offline", 1)
	press(m, "enter", "z", "a")
	check("+A/one/retry", 2)
	press(m, "enter", "enter")
	check("+A/one/retry", 2)
	press(m, "J", "enter")
	check("Binary file", 2)
	press(m, "J", "enter", "enter", "enter")
	check("unknown (binary)", 3)
	d.setSize(10, 40)
	press(m, "w", "J", "enter")
	check("+A/one/tru\nncated", 4)
	press(m, "w")
	check("+A/one/tr…", 4)
	d.setSize(65, 40)

	other := pr
	other.ID, other.Number = "B", 2
	base.prs["B"] = other
	base.files[2] = base.files[1]
	run(m, m.openPR(other))
	press(m, "J", "enter")
	check("+B/one/same", 5)
	run(m, pending)
	check("+B/one/same", 6)
	if strings.Contains(overviewLines(m), "+A/one/same") {
		t.Fatal("stale PR")
	}
	run(m, m.openPR(pr))
	check("+A/one/same", 6)
	pr.HeadSHA = "two"
	base.prs["A"] = pr
	run(m, m.openPR(pr))
	check("▾ same", 6)
	check("Fold and reopen to load.", 6)
	press(m, "J", "enter")
	_, pending = m.Update(key("enter"))
	check("Loading diff", 6)
	pr.HeadSHA = "three"
	base.prs["A"] = pr
	run(m, m.openPR(pr))
	press(m, "enter", "enter")
	check("+A/three/same", 7)
	run(m, pending)
	check("+A/three/same", 8)

	pr.BaseSHA = "different"
	base.prs["A"] = pr
	run(m, m.openPR(pr))
	d.setSize(60, 4)
	check("▾ same", 8)
	press(m, "enter")
	_, pending = m.Update(key("enter"))
	check("Loading diff", 8)
	press(m, "J")
	row := d.items[1].line - d.offset
	run(m, pending)
	check("+A/three/same", 9)
	if d.items[1].line-d.offset != row {
		t.Fatal("load above selection moved its header")
	}
}

func TestOverviewChangesCells(t *testing.T) {
	pr, det := overviewFixture()
	// Each line is 24 cells, including the selected file markers.
	fill := func(prefix string) string { return prefix + strings.Repeat("x", 22-ansi.StringWidth(prefix)) + "界" }
	lines := []string{fill("›▾ --- a/"), fill("+++ b/"), fill("@@ -1,2 +1,2 @@ "), fill(" "), fill("-"), fill("+")}
	f := &det.files[1][0]
	f.PreviousFilename = strings.TrimPrefix(lines[0], "›▾ --- a/")
	f.Filename = strings.TrimPrefix(lines[1], "+++ b/")
	f.Patch = strings.Join(lines[2:], "\n")
	m := newDetailModel(t, det, fixedNow, detailSnapshot(pr))
	run(m, m.openPR(pr))
	m.focus = FocusDetail
	press(m, "J")
	d := &m.detail
	for _, width := range []int{24, 23, 22, 25} {
		d.setSize(width, 10)
		d.layout()
		it := d.items[0]
		if it.end-it.line != len(lines) {
			t.Fatal(it)
		}
		for i, line := range lines {
			want := line
			if width < 24 {
				want = line[:len(line)-len("界")-(23-width)] + "…"
			}
			if got := ansi.Strip(d.lines[it.line+i]); got != want {
				t.Fatalf("width %d got %q want %q", width, got, want)
			}
		}
		press(m, "w")
		d.layout()
		it = d.items[0]
		if got := ansi.Strip(strings.Join(d.lines[it.line:it.end], "")); got != strings.Join(lines, "") {
			t.Fatal(got)
		}
		press(m, "w")
	}
}

func TestOverviewChangesReflow(t *testing.T) {
	m, det := overviewFilesModel(t)
	d := &m.detail
	d.setSize(8, 3)
	press(m, "J", "enter", "J", "J", "enter", "K", "w")
	check := func(prefix string) {
		t.Helper()
		d.layout()
		if d.fileCur != 1 || !d.fileFolds[fileKey{"A", "add.go"}] || !d.fileFolds[fileKey{"A", "new.go"}] || d.fileFolds[fileKey{"A", "gone.go"}] || !strings.HasPrefix(ansi.Strip(d.lines[d.offset]), prefix) {
			t.Fatalf("offset %d selected %d folds %v: %s", d.offset, d.fileCur, d.fileFolds, overviewLines(m))
		}
	}
	d.offset = d.items[1].line + d.items[1].headerRows + 1
	press(m, "w")
	check("@@")
	press(m, "w")
	check("@@")
	d.offset++
	d.setSize(11, 3)
	check("@@")
	d.setSize(7, 3)
	check("@@")
	d.setSize(7, 5)
	press(m, "G", "w")
	if d.offset != len(d.lines)-d.height || len(det.requests) != 1 {
		t.Fatal(d.offset, len(d.lines), det.requests)
	}
}

func TestOverviewChangesWrapSession(t *testing.T) {
	m, det := overviewFilesModel(t)
	d := &m.detail
	for _, key := range []string{"h", "l", "l", "l"} {
		press(m, key)
		active := m.focus == FocusDetail && d.tab == tabOverview
		if strings.Contains(m.helpView(), "Toggle diff wrap") != active {
			t.Fatal(m.helpView())
		}
		before := overviewLines(m)
		press(m, "w")
		if active {
			prefix, _, _ := strings.Cut(before, "Changes\n")
			if !d.diffWrap || !strings.HasPrefix(overviewLines(m), prefix) {
				t.Fatal("Overview description changed")
			}
			press(m, "w")
		}
		if d.diffWrap || before != overviewLines(m) {
			t.Fatal(key)
		}
	}
	press(m, "h", "h", "w")
	run(m, m.openPR(det.prs["B"]))
	d.setSize(10, 10)
	d.layout()
	if !d.diffWrap || d.items[0].headerRows != 4 {
		t.Fatal(d.items)
	}
	fresh, _ := overviewFilesModel(t)
	if fresh.detail.diffWrap {
		t.Fatal("new session wraps")
	}
}

func TestOverviewChangesOverLimit(t *testing.T) {
	pr, det := overviewFixture()
	// 2 headers, 1 hunk, 36 context lines and 2 edits exceed 40 by one.
	det.files[1][0].Patch = "@@ -1,37 +1,37 @@\n" + strings.Repeat(" context\n", 36) + "-old\n+new"
	m := newDetailModel(t, det, fixedNow, detailSnapshot(pr))
	run(m, m.openPR(pr))
	m.focus = FocusDetail
	m.detail.setSize(40, 3)
	for range 2 {
		if got := overviewLines(m); !strings.Contains(got, "Diff exceeds 20 screens.") || strings.Contains(got, "@@") {
			t.Fatal(got)
		}
		press(m, "w")
	}
}

func TestDetailLabelColors(t *testing.T) {
	m := mustNew(t, labelOptions(t, t.TempDir(), map[string]string{"ui": "#00aa00"}))
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 80})
	labelsLine := func(pr model.PR) string {
		m.detail.cache[pr.ID] = detailEntry{pr: pr}
		m.detail.selectPR(pr)
		m.detail.setTab(tabOverview)
		i := slices.IndexFunc(m.detail.lines, func(l string) bool { return strings.HasPrefix(l, "Labels: ") })
		if i < 0 {
			t.Fatalf("no labels line in %q", m.detail.lines)
		}
		return m.detail.lines[i]
	}
	first := labelsLine(testPR("A", "acme/api", 1, "One", "bob", labeled("Bug", "ui", "docs")))
	auto := m.labels.store.Colors([]string{"bug", "docs"})
	bug, docs := strconv.Itoa(auto["bug"]), strconv.Itoa(auto["docs"])
	if want := "Labels: " + colored(bug, "Bug") + ", " + colored("#00aa00", "ui") + ", " + colored(docs, "docs"); first != want {
		t.Errorf("labels line = %q, want %q", first, want)
	}
	if got := ansi.Strip(first); got != "Labels: Bug, ui, docs" {
		t.Errorf("plain labels line = %q", got)
	}
	// The same label in another repository.
	second := labelsLine(testPR("B", "acme/web", 2, "Two", "bob", labeled("bug")))
	if want := "Labels: " + colored(bug, "bug"); second != want {
		t.Errorf("labels line = %q, want %q", second, want)
	}
}
