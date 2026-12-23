package poller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"

	"github.com/asphodel-labs/argus/internal/gh"
	"github.com/asphodel-labs/argus/internal/model"
)

var t0 = time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)

// fakeClock has one sleeper at a time: each After call replaces the
// previous timer, because the poll loop waits on one timer only.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	at     time.Time
	ch     chan time.Time
	sleeps int
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	c.sleeps++
	if d <= 0 {
		ch <- c.now
		return ch
	}
	c.at, c.ch = c.now.Add(d), ch
	return ch
}

// advance moves the time and reports whether the timer fired.
func (c *fakeClock) advance(d time.Duration) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	if c.ch != nil && !c.at.After(c.now) {
		c.ch <- c.now
		c.ch = nil
		return true
	}
	return false
}

func (c *fakeClock) sleepCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sleeps
}

type searchCall struct {
	q     string
	after string
}

// etagCall is one conditional GET: the kind (pull, checks, status), the
// key (repo#number or the head SHA), and the sent ETag.
type etagCall struct {
	kind, key, etag string
}

type fakeGH struct {
	mu          sync.Mutex
	totals      map[string]int // PR count for each paged query
	overlap     string         // query whose second page repeats the last PR of the first
	rl          gh.RateLimit
	reviewErr   error
	searchErr   error
	notif       gh.NotificationsResult
	notifErr    error
	reviewCalls int
	notifCalls  []string // If-Modified-Since of each call
	searches    []searchCall

	reviewPRs []model.PR // PRs of NeedsMyReview; nil gives the PR review-1
	minePRs   []model.PR // PRs of the my PRs search; nil gives a PR with the query as ID
	// etagFn answers a conditional GET. Nil gives a 200 with ETag "e1" for
	// an empty ETag, and a 304 for any other ETag.
	etagFn       func(c etagCall) (bool, string, error)
	etagCalls    []etagCall
	summaries    map[int]model.PR // PRSummary result by PR number
	summaryErr   error
	summaryCalls []int
}

func newFakeGH() *fakeGH {
	return &fakeGH{
		totals: map[string]int{},
		rl:     gh.RateLimit{Remaining: 5000, ResetAt: t0.Add(time.Hour)},
		notif:  gh.NotificationsResult{Changed: true, LastModified: "lm0", PollInterval: time.Hour},
	}
}

func (f *fakeGH) set(fn func(f *fakeGH)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func (f *fakeGH) NeedsMyReview(context.Context) (gh.SearchResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reviewCalls++
	if f.reviewErr != nil {
		return gh.SearchResult{}, f.reviewErr
	}
	if f.reviewPRs != nil {
		return gh.SearchResult{PRs: slices.Clone(f.reviewPRs), IssueCount: len(f.reviewPRs), RateLimit: f.rl}, nil
	}
	return gh.SearchResult{PRs: []model.PR{{ID: "review-1"}}, IssueCount: 1, RateLimit: f.rl}, nil
}

func (f *fakeGH) SearchAll(_ context.Context, q string) (gh.SearchResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.minePRs != nil {
		return gh.SearchResult{PRs: slices.Clone(f.minePRs), IssueCount: len(f.minePRs), RateLimit: f.rl}, nil
	}
	return gh.SearchResult{PRs: []model.PR{{ID: q}}, IssueCount: 1, RateLimit: f.rl}, nil
}

func (f *fakeGH) Search(_ context.Context, q string, first int, after string) (gh.SearchResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.searches = append(f.searches, searchCall{q, after})
	if f.searchErr != nil {
		return gh.SearchResult{}, f.searchErr
	}
	start := 0
	if after != "" {
		start, _ = strconv.Atoi(strings.TrimPrefix(after, "c"))
	}
	total := f.totals[q]
	end := min(start+first, total)
	res := gh.SearchResult{IssueCount: total, RateLimit: f.rl, HasNextPage: end < total}
	for i := start; i < end; i++ {
		res.PRs = append(res.PRs, model.PR{ID: fmt.Sprintf("%s#%d", q, i)})
	}
	if q == f.overlap && start == first && end > start {
		res.PRs[0].ID = fmt.Sprintf("%s#%d", q, start-1)
	}
	if end > start {
		res.EndCursor = "c" + strconv.Itoa(end)
	}
	return res, nil
}

func (f *fakeGH) Notifications(_ context.Context, ifModifiedSince string) (gh.NotificationsResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notifCalls = append(f.notifCalls, ifModifiedSince)
	return f.notif, f.notifErr
}

func (f *fakeGH) etag(c etagCall) (bool, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.etagCalls = append(f.etagCalls, c)
	if f.etagFn != nil {
		return f.etagFn(c)
	}
	if c.etag == "" {
		return true, "e1", nil
	}
	return false, c.etag, nil
}

func (f *fakeGH) PullETag(_ context.Context, repo model.Repo, number int, etag string) (bool, string, error) {
	return f.etag(etagCall{"pull", fmt.Sprintf("%s#%d", repo.FullName(), number), etag})
}

func (f *fakeGH) CheckRunsETag(_ context.Context, _ model.Repo, sha, etag string) (bool, string, error) {
	return f.etag(etagCall{"checks", sha, etag})
}

func (f *fakeGH) StatusETag(_ context.Context, _ model.Repo, sha, etag string) (bool, string, error) {
	return f.etag(etagCall{"status", sha, etag})
}

func (f *fakeGH) PRSummary(_ context.Context, _ model.Repo, number int) (model.PR, gh.RateLimit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.summaryCalls = append(f.summaryCalls, number)
	if f.summaryErr != nil {
		return model.PR{}, gh.RateLimit{}, f.summaryErr
	}
	return f.summaries[number], f.rl, nil
}

func (f *fakeGH) takeETagCalls() []etagCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.etagCalls
	f.etagCalls = nil
	return c
}

func (f *fakeGH) takeSummaryCalls() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.summaryCalls
	f.summaryCalls = nil
	return c
}

func (f *fakeGH) counts() (reviews, notifs int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reviewCalls, len(f.notifCalls)
}

func (f *fakeGH) takeSearches() []searchCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.searches
	f.searches = nil
	return s
}

type harness struct {
	t  *testing.T
	fc *fakeClock
	g  *fakeGH
	p  *Poller
}

// start runs a poller and waits until the loop sleeps after the start
// refresh.
func start(t *testing.T, g *fakeGH, opts Options) *harness {
	t.Helper()
	fc := &fakeClock{now: t0}
	opts.Clock = fc
	if opts.User == "" {
		opts.User = "me"
	}
	if opts.RefreshInterval == 0 {
		opts.RefreshInterval = 10 * time.Minute
	}
	if opts.MinRefreshGap == 0 {
		opts.MinRefreshGap = 5 * time.Minute
	}
	if opts.PRPollInterval == 0 {
		// The tests of the full refresh do not see a PR poll tick.
		opts.PRPollInterval = 24 * time.Hour
	}
	p := New(g, opts)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- p.Run(ctx) }()
	h := &harness{t: t, fc: fc, g: g, p: p}
	h.waitSleep(0)
	t.Cleanup(func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("Run = %v, want context.Canceled", err)
		}
		for range p.Updates() {
		}
	})
	return h
}

// waitSleep waits until the loop has slept more than n times.
func (h *harness) waitSleep(n int) {
	h.t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for h.fc.sleepCount() <= n {
		if time.Now().After(deadline) {
			h.t.Fatal("poll loop did not go back to sleep")
		}
		time.Sleep(time.Millisecond)
	}
}

// step advances the clock by d. If the timer fires, it waits until the
// loop has done its work and sleeps again.
func (h *harness) step(d time.Duration) bool {
	h.t.Helper()
	n := h.fc.sleepCount()
	fired := h.fc.advance(d)
	if fired {
		h.waitSleep(n)
	}
	return fired
}

// do runs a request and waits until the loop sleeps again.
func (h *harness) do(fn func()) {
	h.t.Helper()
	n := h.fc.sleepCount()
	fn()
	h.waitSleep(n)
}

// drain returns the updates that the loop sent.
func (h *harness) drain() []Update {
	var out []Update
	for {
		select {
		case u := <-h.p.Updates():
			out = append(out, u)
		default:
			return out
		}
	}
}

// snapshot returns the one snapshot in the sent updates.
func (h *harness) snapshot() *Snapshot {
	h.t.Helper()
	ups := h.drain()
	if len(ups) != 1 || ups[0].Snapshot == nil {
		h.t.Fatalf("updates = %+v, want one snapshot", ups)
	}
	return ups[0].Snapshot
}

func (h *harness) noUpdates() {
	h.t.Helper()
	if ups := h.drain(); len(ups) != 0 {
		h.t.Fatalf("updates = %+v, want none", ups)
	}
}

func (h *harness) wantRefreshes(n int) {
	h.t.Helper()
	if got, _ := h.g.counts(); got != n {
		h.t.Fatalf("full refreshes = %d, want %d", got, n)
	}
}

func notModified(poll time.Duration) gh.NotificationsResult {
	return gh.NotificationsResult{LastModified: "lm0", PollInterval: poll}
}

func changed(poll time.Duration) gh.NotificationsResult {
	return gh.NotificationsResult{
		Changed:      true,
		LastModified: "lm1",
		PollInterval: poll,
		Threads:      []gh.Notification{{ID: "1"}},
	}
}

func TestStartRefreshSections(t *testing.T) {
	g := newFakeGH()
	h := start(t, g, Options{Orgs: []string{"acme", "globex"}})

	snap := h.snapshot()
	if !snap.RefreshedAt.Equal(t0) {
		t.Errorf("RefreshedAt = %s, want %s", snap.RefreshedAt, t0)
	}
	want := []Scope{
		{Kind: ScopeNeedsReview}, {Kind: ScopeMine},
		{Kind: ScopeOrg, Org: "acme"}, {Kind: ScopeOrg, Org: "globex"},
		{Kind: ScopePersonal},
	}
	if len(snap.Sections) != len(want) {
		t.Fatalf("sections = %+v", snap.Sections)
	}
	for i, s := range want {
		if snap.Sections[i].Scope != s {
			t.Errorf("section %d = %v, want %v", i, snap.Sections[i].Scope, s)
		}
	}
	if snap.Sections[1].PRs[0].ID != queryMine {
		t.Errorf("my PRs query = %q, want %q", snap.Sections[1].PRs[0].ID, queryMine)
	}
	wantSearches := []searchCall{
		{"is:pr is:open org:acme sort:updated-desc", ""},
		{"is:pr is:open org:globex sort:updated-desc", ""},
		{"is:pr is:open user:me sort:updated-desc", ""},
	}
	got := g.takeSearches()
	if fmt.Sprint(got) != fmt.Sprint(wantSearches) {
		t.Errorf("searches = %v, want %v", got, wantSearches)
	}
	if !snap.PausedUntil.IsZero() {
		t.Errorf("PausedUntil = %s, want zero", snap.PausedUntil)
	}
}

func TestNotModifiedCausesNoRefresh(t *testing.T) {
	g := newFakeGH()
	g.notif = notModified(time.Minute)
	h := start(t, g, Options{})
	h.snapshot()

	for range 3 {
		if !h.step(time.Minute) {
			t.Fatal("poll timer did not fire")
		}
	}
	h.noUpdates()
	h.wantRefreshes(1)
	_, notifs := g.counts()
	if notifs != 4 {
		t.Fatalf("notification checks = %d, want 4", notifs)
	}
	if g.notifCalls[0] != "" || g.notifCalls[1] != "lm0" {
		t.Errorf("If-Modified-Since = %q, want empty then lm0", g.notifCalls)
	}
}

func TestChangedAfterGapRefreshesAtOnce(t *testing.T) {
	g := newFakeGH()
	g.notif = notModified(6 * time.Minute)
	h := start(t, g, Options{})
	h.snapshot()

	g.set(func(f *fakeGH) { f.notif = changed(time.Hour) })
	if !h.step(6 * time.Minute) {
		t.Fatal("poll timer did not fire")
	}
	snap := h.snapshot()
	if want := t0.Add(6 * time.Minute); !snap.RefreshedAt.Equal(want) {
		t.Errorf("RefreshedAt = %s, want %s", snap.RefreshedAt, want)
	}
	h.wantRefreshes(2)
}

func TestChangedInsideGapDefersRefresh(t *testing.T) {
	g := newFakeGH()
	g.notif = notModified(time.Minute)
	h := start(t, g, Options{})
	h.snapshot()

	g.set(func(f *fakeGH) { f.notif = changed(time.Hour) })
	h.step(time.Minute)
	h.noUpdates()
	h.wantRefreshes(1)

	// The refresh waits for the end of the gap at t0+5m.
	if h.step(3*time.Minute + 59*time.Second) {
		t.Fatal("timer fired before the end of the gap")
	}
	if !h.step(time.Second) {
		t.Fatal("timer did not fire at the end of the gap")
	}
	snap := h.snapshot()
	if want := t0.Add(5 * time.Minute); !snap.RefreshedAt.Equal(want) {
		t.Errorf("RefreshedAt = %s, want %s", snap.RefreshedAt, want)
	}
	h.wantRefreshes(2)
	_, notifs := g.counts()
	if notifs != 2 {
		t.Errorf("notification checks = %d, want 2", notifs)
	}
}

func TestRefreshNowInsideGapRefreshesAtOnce(t *testing.T) {
	g := newFakeGH()
	g.notif = notModified(time.Hour)
	h := start(t, g, Options{})
	h.snapshot()

	h.step(time.Minute)
	h.do(h.p.RefreshNow)
	snap := h.snapshot()
	if want := t0.Add(time.Minute); !snap.RefreshedAt.Equal(want) {
		t.Errorf("RefreshedAt = %s, want %s", snap.RefreshedAt, want)
	}
	h.wantRefreshes(2)
}

func TestIntervalElapsedRefreshes(t *testing.T) {
	g := newFakeGH()
	g.notif = notModified(time.Hour)
	h := start(t, g, Options{RefreshInterval: 10 * time.Minute})
	h.snapshot()

	if h.step(10*time.Minute - time.Second) {
		t.Fatal("timer fired before the interval")
	}
	if !h.step(time.Second) {
		t.Fatal("timer did not fire at the interval")
	}
	snap := h.snapshot()
	if want := t0.Add(10 * time.Minute); !snap.RefreshedAt.Equal(want) {
		t.Errorf("RefreshedAt = %s, want %s", snap.RefreshedAt, want)
	}
	if _, notifs := g.counts(); notifs != 1 {
		t.Errorf("notification checks = %d, want 1", notifs)
	}
}

func TestBackoffSteps(t *testing.T) {
	g := newFakeGH()
	g.notif = notModified(24 * time.Hour)
	g.reviewErr = errors.New("boom")
	h := start(t, g, Options{RefreshInterval: time.Hour})

	ups := h.drain()
	if len(ups) != 1 || ups[0].Err == nil || !strings.Contains(ups[0].Err.Error(), "boom") {
		t.Fatalf("updates = %+v, want one refresh error", ups)
	}
	for i, d := range []time.Duration{1, 2, 4, 8, 10, 10} {
		d *= time.Minute
		if h.step(d - time.Second) {
			t.Fatalf("retry %d fired before %s", i+1, d)
		}
		if !h.step(time.Second) {
			t.Fatalf("retry %d did not fire after %s", i+1, d)
		}
		if ups := h.drain(); len(ups) != 1 || ups[0].Err == nil {
			t.Fatalf("retry %d updates = %+v, want one error", i+1, ups)
		}
	}
	h.wantRefreshes(7)

	// A success resets the backoff: the next refresh is at the interval.
	g.set(func(f *fakeGH) { f.reviewErr = nil })
	h.step(10 * time.Minute)
	h.snapshot()
	if h.step(time.Hour - time.Second) {
		t.Fatal("timer fired before the interval")
	}
	if !h.step(time.Second) {
		t.Fatal("timer did not fire at the interval")
	}
	h.snapshot()
}

func TestBackoff(t *testing.T) {
	want := []time.Duration{1, 2, 4, 8, 10, 10, 10}
	for i, w := range want {
		if got := backoff(i + 1); got != w*time.Minute {
			t.Errorf("backoff(%d) = %s, want %s", i+1, got, w*time.Minute)
		}
	}
}

func TestRateLimitPause(t *testing.T) {
	g := newFakeGH()
	g.notif = notModified(time.Hour)
	resetAt := t0.Add(30 * time.Minute)
	g.rl = gh.RateLimit{Remaining: RateLimitFloor - 1, ResetAt: resetAt}
	h := start(t, g, Options{RefreshInterval: 10 * time.Minute})

	snap := h.snapshot()
	if !snap.PausedUntil.Equal(resetAt) {
		t.Errorf("PausedUntil = %s, want %s", snap.PausedUntil, resetAt)
	}
	g.set(func(f *fakeGH) { f.rl = gh.RateLimit{Remaining: 5000, ResetAt: t0.Add(2 * time.Hour)} })

	// The interval elapses at t0+10m, but the pause holds the refresh.
	if h.step(10 * time.Minute) {
		t.Fatal("timer fired inside the pause")
	}
	// A user request also waits for the end of the pause.
	h.do(h.p.RefreshNow)
	h.noUpdates()
	h.wantRefreshes(1)

	if h.step(20*time.Minute - time.Second) {
		t.Fatal("timer fired inside the pause")
	}
	if !h.step(time.Second) {
		t.Fatal("timer did not fire at the end of the pause")
	}
	snap = h.snapshot()
	if !snap.RefreshedAt.Equal(resetAt) || !snap.PausedUntil.IsZero() {
		t.Errorf("snapshot = %+v, want a refresh at %s with no pause", snap, resetAt)
	}
}

// TestFailedRefreshKeepsRateLimitPause checks that a refresh that fails
// after a scope reported a low rate limit waits for the reset, not for the
// backoff.
func TestFailedRefreshKeepsRateLimitPause(t *testing.T) {
	g := newFakeGH()
	g.notif = notModified(time.Hour)
	resetAt := t0.Add(30 * time.Minute)
	g.rl = gh.RateLimit{Remaining: RateLimitFloor - 10, ResetAt: resetAt}
	g.searchErr = errors.New("boom")
	h := start(t, g, Options{RefreshInterval: 10 * time.Minute})

	ups := h.drain()
	if len(ups) != 1 || ups[0].Err == nil || !strings.Contains(ups[0].Err.Error(), "boom") {
		t.Fatalf("updates = %+v, want one refresh error", ups)
	}
	g.set(func(f *fakeGH) {
		f.searchErr = nil
		f.rl = gh.RateLimit{Remaining: 5000, ResetAt: t0.Add(2 * time.Hour)}
	})

	// The backoff ends at t0+1m, but the pause holds the retry.
	if h.step(30*time.Minute - time.Second) {
		t.Fatal("retry fired inside the pause")
	}
	h.wantRefreshes(1)
	if !h.step(time.Second) {
		t.Fatal("retry did not fire at the end of the pause")
	}
	if snap := h.snapshot(); !snap.RefreshedAt.Equal(resetAt) {
		t.Errorf("RefreshedAt = %s, want %s", snap.RefreshedAt, resetAt)
	}
}

func TestKeptPageCount(t *testing.T) {
	g := newFakeGH()
	g.notif = notModified(time.Hour)
	org := Scope{Kind: ScopeOrg, Org: "acme"}
	q := "is:pr is:open org:acme sort:updated-desc"
	g.totals[q] = 125
	h := start(t, g, Options{Orgs: []string{"acme"}})

	section := func(s *Snapshot) Section {
		for _, sec := range s.Sections {
			if sec.Scope == org {
				return sec
			}
		}
		t.Fatalf("no section %v", org)
		return Section{}
	}
	if sec := section(h.snapshot()); len(sec.PRs) != 50 || sec.Total != 125 {
		t.Fatalf("start: %d PRs of %d, want 50 of 125", len(sec.PRs), sec.Total)
	}
	g.takeSearches()

	h.do(func() { h.p.LoadMore(org) })
	if sec := section(h.snapshot()); len(sec.PRs) != 100 || sec.PRs[99].ID != q+"#99" {
		t.Fatalf("load more: %d PRs, want 100", len(sec.PRs))
	}
	if got := g.takeSearches(); fmt.Sprint(got) != fmt.Sprint([]searchCall{{q, "c50"}}) {
		t.Errorf("load more searches = %v", got)
	}
	h.wantRefreshes(1)

	// A refresh reads the two loaded pages from the start.
	h.do(h.p.RefreshNow)
	if sec := section(h.snapshot()); len(sec.PRs) != 100 {
		t.Fatalf("refresh: %d PRs, want 100", len(sec.PRs))
	}
	wantSearches := []searchCall{{q, ""}, {q, "c50"}, {"is:pr is:open user:me sort:updated-desc", ""}}
	if got := g.takeSearches(); fmt.Sprint(got) != fmt.Sprint(wantSearches) {
		t.Errorf("refresh searches = %v, want %v", got, wantSearches)
	}

	h.do(func() { h.p.LoadMore(org) })
	if sec := section(h.snapshot()); len(sec.PRs) != 125 {
		t.Fatalf("second load more: %d PRs, want 125", len(sec.PRs))
	}
	g.takeSearches()

	// No page is left, and the other scopes load all pages: no calls.
	h.do(func() {
		h.p.LoadMore(org)
		h.p.LoadMore(Scope{Kind: ScopeMine})
	})
	h.noUpdates()
	if got := g.takeSearches(); len(got) != 0 {
		t.Errorf("searches = %v, want none", got)
	}
}

func TestLoadMoreSkipsGapAndKeepsBackoff(t *testing.T) {
	g := newFakeGH()
	g.notif = notModified(time.Hour)
	q := "is:pr is:open user:me sort:updated-desc"
	g.totals[q] = 75
	h := start(t, g, Options{})
	h.snapshot()

	g.set(func(f *fakeGH) { f.searchErr = errors.New("boom") })
	h.do(func() { h.p.LoadMore(Scope{Kind: ScopePersonal}) })
	ups := h.drain()
	if len(ups) != 1 || ups[0].Err == nil || !strings.Contains(ups[0].Err.Error(), "load more personal") {
		t.Fatalf("updates = %+v, want one load more error", ups)
	}

	g.set(func(f *fakeGH) { f.searchErr = nil })
	h.do(func() { h.p.LoadMore(Scope{Kind: ScopePersonal}) })
	snap := h.snapshot()
	if got := len(snap.Sections[len(snap.Sections)-1].PRs); got != 75 {
		t.Errorf("personal PRs = %d, want 75", got)
	}
	// The failed load more starts no backoff: the next refresh is at the
	// interval.
	h.wantRefreshes(1)
	if !h.step(10 * time.Minute) {
		t.Fatal("timer did not fire at the interval")
	}
	h.snapshot()
}

func TestNotificationsErrorSendsError(t *testing.T) {
	g := newFakeGH()
	g.notifErr = errors.New("offline")
	h := start(t, g, Options{RefreshInterval: time.Hour})

	ups := h.drain()
	if len(ups) != 2 || ups[0].Err == nil || ups[1].Snapshot == nil {
		t.Fatalf("updates = %+v, want an error and a snapshot", ups)
	}
	// The next check is after the default poll interval.
	if !h.step(gh.DefaultPollInterval) {
		t.Fatal("timer did not fire after the default poll interval")
	}
	if _, notifs := g.counts(); notifs != 2 {
		t.Errorf("notification checks = %d, want 2", notifs)
	}
}

// TestStartRefreshNoOrgs checks a config with no orgs: the snapshot has no
// org section, and the poller runs no org search.
func TestStartRefreshNoOrgs(t *testing.T) {
	g := newFakeGH()
	h := start(t, g, Options{})

	snap := h.snapshot()
	want := []Scope{{Kind: ScopeNeedsReview}, {Kind: ScopeMine}, {Kind: ScopePersonal}}
	if len(snap.Sections) != len(want) {
		t.Fatalf("sections = %+v", snap.Sections)
	}
	for i, s := range want {
		if snap.Sections[i].Scope != s {
			t.Errorf("section %d = %v, want %v", i, snap.Sections[i].Scope, s)
		}
	}
	wantSearches := []searchCall{{"is:pr is:open user:me sort:updated-desc", ""}}
	if got := g.takeSearches(); fmt.Sprint(got) != fmt.Sprint(wantSearches) {
		t.Errorf("searches = %v, want %v", got, wantSearches)
	}
}

var acmeAPI = model.Repo{Owner: "acme", Name: "api"}

// openPR returns an open PR of acme/api.
func openPR(id string, number int, rollup model.CheckState) model.PR {
	return model.PR{ID: id, Repo: acmeAPI, Number: number, State: "OPEN", Rollup: rollup, HeadSHA: "sha-" + id}
}

// prOpts are the options of the PR poll tests: a PR poll every 15s, and
// no notification check or full refresh in the first minutes.
func prOpts() Options {
	return Options{PRPollInterval: 15 * time.Second, RefreshInterval: time.Hour, MinRefreshGap: 30 * time.Minute}
}

// tick advances the clock to the next PR poll tick at 15s.
func (h *harness) tick() {
	h.t.Helper()
	if !h.step(15 * time.Second) {
		h.t.Fatal("PR poll timer did not fire")
	}
}

func section(t *testing.T, snap *Snapshot, kind ScopeKind) Section {
	t.Helper()
	for _, sec := range snap.Sections {
		if sec.Scope.Kind == kind {
			return sec
		}
	}
	t.Fatalf("no section %v", kind)
	return Section{}
}

func TestPRPollFirstTickStoresAnd304SendsNothing(t *testing.T) {
	g := newFakeGH()
	g.notif = notModified(time.Hour)
	g.reviewPRs = []model.PR{openPR("pr-1", 1, model.CheckSuccess)}
	g.minePRs = []model.PR{openPR("pr-2", 2, model.CheckSuccess)}
	h := start(t, g, prOpts())
	h.snapshot()

	// The first tick only stores the ETag of each PR.
	h.tick()
	h.noUpdates()
	want := []etagCall{{"pull", "acme/api#1", ""}, {"pull", "acme/api#2", ""}}
	if got := g.takeETagCalls(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("first tick calls = %v, want %v", got, want)
	}

	// The second tick sends the stored ETags and gets 304 answers.
	h.tick()
	h.noUpdates()
	want = []etagCall{{"pull", "acme/api#1", "e1"}, {"pull", "acme/api#2", "e1"}}
	if got := g.takeETagCalls(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("second tick calls = %v, want %v", got, want)
	}
	if got := g.takeSummaryCalls(); len(got) != 0 {
		t.Errorf("PRSummary calls = %v, want none", got)
	}
	h.wantRefreshes(1)
}

// pullChanged gives a 200 with ETag e2 for the pull call of number n with
// ETag e1, and the default answer for the other calls.
func pullChanged(n int) func(c etagCall) (bool, string, error) {
	return func(c etagCall) (bool, string, error) {
		if c.kind == "pull" && c.key == fmt.Sprintf("acme/api#%d", n) && c.etag == "e1" {
			return true, "e2", nil
		}
		if c.etag == "" {
			return true, "e1", nil
		}
		return false, c.etag, nil
	}
}

func TestPRPoll200RefreshesThePR(t *testing.T) {
	g := newFakeGH()
	g.notif = notModified(time.Hour)
	shared := openPR("pr-1", 1, model.CheckSuccess)
	g.reviewPRs = []model.PR{shared, openPR("pr-3", 3, model.CheckSuccess)}
	g.minePRs = []model.PR{shared}
	h := start(t, g, prOpts())
	h.snapshot()
	h.tick()

	fresh := shared
	fresh.Title = "new title"
	g.set(func(f *fakeGH) {
		f.etagFn = pullChanged(1)
		f.summaries = map[int]model.PR{1: fresh}
	})
	h.tick()
	snap := h.snapshot()
	if got := g.takeSummaryCalls(); fmt.Sprint(got) != "[1]" {
		t.Errorf("PRSummary calls = %v, want [1]", got)
	}
	if fmt.Sprint(snap.Changed) != "[pr-1]" {
		t.Errorf("Changed = %v, want [pr-1]", snap.Changed)
	}
	if !snap.RefreshedAt.Equal(t0) {
		t.Errorf("RefreshedAt = %s, want %s: a single-PR refresh keeps it", snap.RefreshedAt, t0)
	}
	for _, kind := range []ScopeKind{ScopeNeedsReview, ScopeMine} {
		if got := section(t, snap, kind).PRs[0].Title; got != "new title" {
			t.Errorf("section %v title = %q, want the new title", kind, got)
		}
	}
	if got := section(t, snap, ScopeNeedsReview).PRs[1].ID; got != "pr-3" {
		t.Errorf("second PR = %q, want pr-3", got)
	}
	h.wantRefreshes(1)

	// The stored ETag is now e2: the next tick gets a 304.
	g.takeETagCalls()
	h.tick()
	h.noUpdates()
	if got := g.takeETagCalls(); got[0] != (etagCall{"pull", "acme/api#1", "e2"}) {
		t.Errorf("calls = %v, want ETag e2 for PR 1", got)
	}

	// A full refresh sends no Changed.
	h.do(h.p.RefreshNow)
	if snap := h.snapshot(); snap.Changed != nil {
		t.Errorf("full refresh Changed = %v, want none", snap.Changed)
	}
}

func TestPRPollFailedRefreshRetriesNextTick(t *testing.T) {
	g := newFakeGH()
	g.notif = notModified(time.Hour)
	pr := openPR("pr-1", 1, model.CheckSuccess)
	g.reviewPRs = []model.PR{pr}
	g.minePRs = []model.PR{}
	h := start(t, g, prOpts())
	h.snapshot()
	h.tick()

	// The poll gets a 200 and stores ETag e2, but the refresh fails.
	fresh := pr
	fresh.Title = "new title"
	g.set(func(f *fakeGH) {
		f.etagFn = pullChanged(1)
		f.summaryErr = errors.New("boom")
		f.summaries = map[int]model.PR{1: fresh}
	})
	h.tick()
	ups := h.drain()
	if len(ups) != 1 || ups[0].Err == nil || !strings.Contains(ups[0].Err.Error(), "refresh acme/api#1: boom") {
		t.Fatalf("updates = %+v, want one refresh error", ups)
	}

	// The next tick gets a 304 and reads the PR again.
	g.takeETagCalls()
	g.takeSummaryCalls()
	g.set(func(f *fakeGH) { f.summaryErr = nil })
	h.tick()
	snap := h.snapshot()
	if got := g.takeETagCalls(); fmt.Sprint(got) != fmt.Sprint([]etagCall{{"pull", "acme/api#1", "e2"}}) {
		t.Errorf("calls = %v, want a 304 poll with ETag e2", got)
	}
	if got := g.takeSummaryCalls(); fmt.Sprint(got) != "[1]" {
		t.Errorf("PRSummary calls = %v, want [1]", got)
	}
	if fmt.Sprint(snap.Changed) != "[pr-1]" {
		t.Errorf("Changed = %v, want [pr-1]", snap.Changed)
	}
	if got := section(t, snap, ScopeNeedsReview).PRs[0].Title; got != "new title" {
		t.Errorf("title = %q, want the new title", got)
	}
	h.wantRefreshes(1)
}

func TestPRPollMergedPRLeavesSections(t *testing.T) {
	g := newFakeGH()
	g.notif = notModified(time.Hour)
	shared := openPR("pr-1", 1, model.CheckSuccess)
	g.reviewPRs = []model.PR{shared, openPR("pr-3", 3, model.CheckSuccess)}
	g.minePRs = []model.PR{shared}
	h := start(t, g, prOpts())
	h.snapshot()
	h.tick()

	merged := shared
	merged.State = "MERGED"
	g.set(func(f *fakeGH) {
		f.etagFn = pullChanged(1)
		f.summaries = map[int]model.PR{1: merged}
	})
	h.tick()
	snap := h.snapshot()
	if fmt.Sprint(snap.Changed) != "[pr-1]" {
		t.Errorf("Changed = %v, want [pr-1]", snap.Changed)
	}
	review, mine := section(t, snap, ScopeNeedsReview), section(t, snap, ScopeMine)
	if len(review.PRs) != 1 || review.PRs[0].ID != "pr-3" || review.Total != 1 {
		t.Errorf("needs review = %+v, want only pr-3 with Total 1", review)
	}
	if len(mine.PRs) != 0 || mine.Total != 0 {
		t.Errorf("my PRs = %+v, want empty with Total 0", mine)
	}

	// The PR left the sections: the next tick does not poll it.
	g.takeETagCalls()
	h.tick()
	want := []etagCall{{"pull", "acme/api#3", "e1"}}
	if got := g.takeETagCalls(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
}

func TestPRPollCIOnlyWhilePending(t *testing.T) {
	g := newFakeGH()
	g.notif = notModified(time.Hour)
	g.reviewPRs = []model.PR{
		openPR("pending", 1, model.CheckPending),
		openPR("ok", 2, model.CheckSuccess),
		openPR("failed", 3, model.CheckFailure),
		openPR("none", 4, model.CheckNone),
	}
	g.minePRs = []model.PR{openPR("expected", 5, model.CheckExpected)}
	h := start(t, g, prOpts())
	h.snapshot()

	h.tick()
	h.noUpdates()
	want := []etagCall{
		{"pull", "acme/api#1", ""}, {"checks", "sha-pending", ""}, {"status", "sha-pending", ""},
		{"pull", "acme/api#2", ""},
		{"pull", "acme/api#3", ""},
		{"pull", "acme/api#4", ""},
		{"pull", "acme/api#5", ""}, {"checks", "sha-expected", ""}, {"status", "sha-expected", ""},
	}
	if got := g.takeETagCalls(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("calls =\n%v\nwant\n%v", got, want)
	}

	// A 200 on check-runs after the first call refreshes the PR.
	fresh := openPR("expected", 5, model.CheckSuccess)
	g.set(func(f *fakeGH) {
		f.summaries = map[int]model.PR{5: fresh}
		f.etagFn = func(c etagCall) (bool, string, error) {
			if c.kind == "checks" && c.key == "sha-expected" {
				return true, "e2", nil
			}
			return false, c.etag, nil
		}
	})
	h.tick()
	if snap := h.snapshot(); fmt.Sprint(snap.Changed) != "[expected]" || section(t, snap, ScopeMine).PRs[0].Rollup != model.CheckSuccess {
		t.Errorf("snapshot = %+v, want PR 5 refreshed", snap)
	}
	if got := g.takeSummaryCalls(); fmt.Sprint(got) != "[5]" {
		t.Errorf("PRSummary calls = %v, want [5]", got)
	}

	// The rollup is SUCCESS now: no more CI calls for PR 5.
	g.takeETagCalls()
	h.tick()
	for _, c := range g.takeETagCalls() {
		if c.key == "sha-expected" {
			t.Errorf("CI call %v after the rollup left PENDING", c)
		}
	}
}

func TestPRPollErrorKeepsBackoff(t *testing.T) {
	g := newFakeGH()
	g.notif = notModified(time.Hour)
	g.reviewPRs = []model.PR{openPR("pr-1", 1, model.CheckSuccess)}
	g.minePRs = []model.PR{}
	g.etagFn = func(etagCall) (bool, string, error) { return false, "", errors.New("offline") }
	h := start(t, g, Options{PRPollInterval: 15 * time.Second, RefreshInterval: time.Minute})
	h.snapshot()

	h.tick()
	ups := h.drain()
	if len(ups) != 1 || ups[0].Err == nil || !strings.Contains(ups[0].Err.Error(), "poll acme/api#1: offline") {
		t.Fatalf("updates = %+v, want one poll error", ups)
	}
	g.set(func(f *fakeGH) { f.etagFn = nil })
	// A refresh error would retry after one minute too. The poll error
	// keeps the failure count at zero, so the refresh is at the interval
	// and succeeds with no error before it.
	h.tick()
	h.tick()
	h.noUpdates()
	h.wantRefreshes(1)
	h.tick()
	if snap := h.snapshot(); !snap.RefreshedAt.Equal(t0.Add(time.Minute)) {
		t.Errorf("RefreshedAt = %s, want %s", snap.RefreshedAt, t0.Add(time.Minute))
	}
	if h.p.failures != 0 {
		t.Errorf("failures = %d, want 0", h.p.failures)
	}
}

func TestPRPollSecondaryLimitBackoff(t *testing.T) {
	g := newFakeGH()
	g.notif = notModified(time.Hour)
	g.reviewPRs = []model.PR{openPR("pr-1", 1, model.CheckSuccess)}
	g.minePRs = []model.PR{}
	limited := 4
	g.etagFn = func(c etagCall) (bool, string, error) {
		if limited > 0 {
			limited--
			return false, c.etag, fmt.Errorf("GET pulls: %w: HTTP 429", gh.ErrSecondaryLimit)
		}
		return false, c.etag, nil
	}
	h := start(t, g, Options{PRPollInterval: 15 * time.Second, RefreshInterval: 2 * time.Minute})
	h.drain()

	// Step one second at a time and record the time of each poll.
	var at []time.Duration
	for s := 1; s <= 370; s++ {
		h.step(time.Second)
		h.drain()
		if calls := g.takeETagCalls(); len(calls) > 0 {
			at = append(at, time.Duration(s)*time.Second)
		}
	}
	// 15s, then 30s, 60s, 120s, 120s (the RefreshInterval cap) after the
	// 429 answers, then 15s after the first good tick.
	want := []time.Duration{15, 45, 105, 225, 345, 360}
	for i := range want {
		want[i] *= time.Second
	}
	if fmt.Sprint(at) != fmt.Sprint(want) {
		t.Errorf("poll times = %v, want %v", at, want)
	}
}

// httpDate is t0 as an HTTP date, the Last-Modified of the first check.
var httpDate = t0.Format(http.TimeFormat)

func threadsReply(threads ...gh.Notification) gh.NotificationsResult {
	return gh.NotificationsResult{
		Changed: true, LastModified: t0.Add(time.Hour).Format(http.TimeFormat),
		PollInterval: time.Hour, Threads: threads,
	}
}

func prThread(reason string, n int, updated time.Time) gh.Notification {
	return gh.Notification{
		ID: strconv.Itoa(n), Reason: reason, Unread: true, UpdatedAt: updated, Type: "PullRequest",
		URL: fmt.Sprintf("https://api.github.com/repos/acme/api/pulls/%d", n), Repo: acmeAPI,
	}
}

// startNotify runs a poller whose first notification check stores
// httpDate. The next check is at t0+1m.
func startNotify(t *testing.T, g *fakeGH) *harness {
	t.Helper()
	g.notif = gh.NotificationsResult{Changed: true, LastModified: httpDate, PollInterval: time.Minute}
	g.reviewPRs = []model.PR{openPR("pr-42", 42, model.CheckSuccess)}
	h := start(t, g, Options{RefreshInterval: time.Hour, MinRefreshGap: 5 * time.Minute})
	h.snapshot()
	return h
}

func TestNotificationKnownPRRunsSingleRefresh(t *testing.T) {
	g := newFakeGH()
	h := startNotify(t, g)
	fresh := openPR("pr-42", 42, model.CheckFailure)
	g.set(func(f *fakeGH) {
		f.summaries = map[int]model.PR{42: fresh}
		// Two new threads of the same PR give one refresh.
		f.notif = threadsReply(prThread("comment", 42, t0.Add(30*time.Second)), prThread("author", 42, t0.Add(40*time.Second)))
	})
	h.step(time.Minute)
	snap := h.snapshot()
	if fmt.Sprint(snap.Changed) != "[pr-42]" || section(t, snap, ScopeNeedsReview).PRs[0].Rollup != model.CheckFailure {
		t.Errorf("snapshot = %+v, want pr-42 refreshed", snap)
	}
	if got := g.takeSummaryCalls(); fmt.Sprint(got) != "[42]" {
		t.Errorf("PRSummary calls = %v, want [42]", got)
	}
	// No full refresh is due: none at the end of the gap.
	h.step(5 * time.Minute)
	h.drain()
	h.wantRefreshes(1)
}

func TestNotificationReviewRequestedRefreshesAll(t *testing.T) {
	g := newFakeGH()
	h := startNotify(t, g)
	g.set(func(f *fakeGH) { f.notif = threadsReply(prThread("review_requested", 42, t0.Add(30*time.Second))) })
	h.step(time.Minute)
	h.noUpdates()
	if got := g.takeSummaryCalls(); len(got) != 0 {
		t.Errorf("PRSummary calls = %v, want none", got)
	}
	// The full refresh waits for the end of the gap at t0+5m.
	g.set(func(f *fakeGH) { f.notif = notModified(time.Hour) })
	h.step(4 * time.Minute)
	snap := h.snapshot()
	if !snap.RefreshedAt.Equal(t0.Add(5 * time.Minute)) {
		t.Errorf("RefreshedAt = %s, want %s", snap.RefreshedAt, t0.Add(5*time.Minute))
	}
	h.wantRefreshes(2)
}

func TestNotificationUnknownPRRefreshesAll(t *testing.T) {
	tests := []struct {
		name   string
		thread gh.Notification
	}{
		{"other number", prThread("comment", 7, t0.Add(time.Second))},
		{"bad URL", func() gh.Notification {
			n := prThread("comment", 42, t0.Add(time.Second))
			n.URL = "https://api.github.com/repos/acme/api/issues/42"
			return n
		}()},
		{"other repo", func() gh.Notification {
			n := prThread("comment", 42, t0.Add(time.Second))
			n.Repo = model.Repo{Owner: "acme", Name: "web"}
			return n
		}()},
		{"not a PR", gh.Notification{ID: "9", Reason: "ci_activity", Type: "CheckSuite", UpdatedAt: t0.Add(time.Second)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := newFakeGH()
			h := startNotify(t, g)
			g.set(func(f *fakeGH) { f.notif = threadsReply(tt.thread) })
			h.step(time.Minute)
			g.set(func(f *fakeGH) { f.notif = notModified(time.Hour) })
			h.step(4 * time.Minute)
			h.snapshot()
			h.wantRefreshes(2)
			if got := g.takeSummaryCalls(); len(got) != 0 {
				t.Errorf("PRSummary calls = %v, want none", got)
			}
		})
	}
}

func TestNotificationOldThreadStartsNothing(t *testing.T) {
	g := newFakeGH()
	h := startNotify(t, g)
	g.set(func(f *fakeGH) {
		// Unread threads, at and before the previous Last-Modified.
		f.notif = threadsReply(prThread("comment", 42, t0), prThread("review_requested", 42, t0.Add(-time.Hour)))
	})
	h.step(time.Minute)
	g.set(func(f *fakeGH) { f.notif = notModified(time.Hour) })
	h.step(5 * time.Minute)
	h.noUpdates()
	h.wantRefreshes(1)
	if got := g.takeSummaryCalls(); len(got) != 0 {
		t.Errorf("PRSummary calls = %v, want none", got)
	}
}

func TestSingleRefreshErrorKeepsSummary(t *testing.T) {
	g := newFakeGH()
	h := startNotify(t, g)
	g.set(func(f *fakeGH) {
		f.summaryErr = errors.New("boom")
		f.notif = threadsReply(prThread("comment", 42, t0.Add(time.Second)))
	})
	h.step(time.Minute)
	ups := h.drain()
	if len(ups) != 1 || ups[0].Err == nil || !strings.Contains(ups[0].Err.Error(), "refresh acme/api#42: boom") {
		t.Fatalf("updates = %+v, want one refresh error", ups)
	}
	if h.p.snapshot.Sections[0].PRs[0].Rollup != model.CheckSuccess {
		t.Errorf("summary changed after a failed refresh")
	}
}

func TestSingleRefreshObeysRateLimitPause(t *testing.T) {
	g := newFakeGH()
	h := startNotify(t, g)
	resetAt := t0.Add(30 * time.Minute)
	g.set(func(f *fakeGH) {
		f.rl = gh.RateLimit{Remaining: RateLimitFloor - 1, ResetAt: resetAt}
		f.summaries = map[int]model.PR{42: openPR("pr-42", 42, model.CheckFailure)}
		f.notif = threadsReply(prThread("comment", 42, t0.Add(time.Second)))
	})
	h.step(time.Minute)
	if snap := h.snapshot(); !snap.PausedUntil.Equal(resetAt) || snap.RateLimit.Remaining != RateLimitFloor-1 {
		t.Errorf("snapshot = %+v, want the new rate limit and a pause", snap)
	}

	// Inside the pause a new thread starts no call.
	g.takeSummaryCalls()
	g.set(func(f *fakeGH) { f.notif = threadsReply(prThread("comment", 42, t0.Add(2*time.Hour))) })
	h.step(time.Minute)
	h.noUpdates()
	if got := g.takeSummaryCalls(); len(got) != 0 {
		t.Errorf("PRSummary calls = %v, want none inside the pause", got)
	}
}

func TestPullNumber(t *testing.T) {
	tests := []struct {
		url  string
		want int
		ok   bool
	}{
		{"https://api.github.com/repos/acme/api/pulls/42", 42, true},
		{"https://ghe.example.com/api/v3/repos/acme/api/pulls/7", 7, true},
		{"https://api.github.com/repos/acme/api/issues/42", 0, false},
		{"https://api.github.com/repos/acme/api/pulls/x", 0, false},
		{"", 0, false},
		{"://bad", 0, false},
	}
	for _, tt := range tests {
		if got, ok := pullNumber(tt.url); got != tt.want || ok != tt.ok {
			t.Errorf("pullNumber(%q) = %d %v, want %d %v", tt.url, got, ok, tt.want, tt.ok)
		}
	}
}

// TestPRPollChangeBeforeFailedCICall checks that a 200 on the pull call
// still refreshes the PR when a later CI call of the same tick fails.
func TestPRPollChangeBeforeFailedCICall(t *testing.T) {
	g := newFakeGH()
	g.notif = notModified(time.Hour)
	g.reviewPRs = []model.PR{openPR("pr-1", 1, model.CheckPending)}
	g.minePRs = []model.PR{}
	h := start(t, g, prOpts())
	h.snapshot()
	h.tick()

	g.set(func(f *fakeGH) {
		f.summaries = map[int]model.PR{1: openPR("pr-1", 1, model.CheckSuccess)}
		f.etagFn = func(c etagCall) (bool, string, error) {
			switch c.kind {
			case "pull":
				return true, "e2", nil
			case "checks":
				return false, c.etag, fmt.Errorf("GET check-runs: %w: HTTP 429", gh.ErrSecondaryLimit)
			}
			return false, c.etag, nil
		}
	})
	h.tick()
	ups := h.drain()
	if len(ups) != 2 || ups[0].Err == nil || ups[1].Snapshot == nil {
		t.Fatalf("updates = %+v, want a poll error and a snapshot", ups)
	}
	if snap := ups[1].Snapshot; fmt.Sprint(snap.Changed) != "[pr-1]" || snap.Sections[0].PRs[0].Rollup != model.CheckSuccess {
		t.Errorf("snapshot = %+v, want pr-1 refreshed", snap)
	}
	if got := g.takeSummaryCalls(); fmt.Sprint(got) != "[1]" {
		t.Errorf("PRSummary calls = %v, want [1]", got)
	}
	// The status call after the failed check-runs call does not go out.
	for _, c := range g.takeETagCalls() {
		if c.kind == "status" && c.etag != "" {
			t.Errorf("status call %v after the failed check-runs call", c)
		}
	}
}

func (f *fakeGH) MergeQueue(context.Context, model.Repo, string, string) (gh.QueuePage, gh.RateLimit, error) {
	return gh.QueuePage{}, gh.RateLimit{}, nil
}

type queueGH struct {
	*fakeGH
	calls              []string
	fail, empty, pause bool
}

func (f *queueGH) MergeQueue(_ context.Context, repo model.Repo, branch, after string) (gh.QueuePage, gh.RateLimit, error) {
	f.calls = append(f.calls, repo.FullName()+"/"+branch+after)
	var page gh.QueuePage
	rl := f.rl
	if branch == "release" && f.fail {
		return page, rl, errors.New("offline")
	}
	if f.empty {
		return page, rl, nil
	}
	e := gh.QueueEntry{Position: 1}
	e.PullRequest.Number = 40
	page.TotalCount = 1
	if branch == "main" {
		page.TotalCount = 2
		if after == "" {
			e.Position = 2
			e.PullRequest.Number = 99
			page.PageInfo.HasNextPage = true
			page.PageInfo.EndCursor = ":next"
			if f.pause {
				rl.Remaining = 1
			}
		}
	}
	page.Nodes = []gh.QueueEntry{e}
	return page, rl, nil
}

func TestQueueRefresh(t *testing.T) {
	f := &queueGH{fakeGH: newFakeGH()}
	a := model.PR{ID: "a", Number: 1, Repo: model.Repo{Owner: "o", Name: "r"}, BaseRef: "main", State: "OPEN"}
	b := a
	b.ID, b.Number, b.BaseRef = "b", 2, "release"
	f.reviewPRs = []model.PR{a, b}
	f.minePRs = []model.PR{a}
	p := New(f, Options{})
	ctx := context.Background()
	p.refresh(ctx, t0)
	first := (<-p.Updates()).Snapshot
	calls := []string{"o/r/main", "o/r/main:next", "o/r/release"}
	if !slices.Equal(f.calls, calls) || first.Queue.Total != 3 || first.Queue.Groups[0].Entries[0].Position != 1 || first.Queue.Groups[0].Entries[1].PullRequest.Number != 99 {
		t.Fatal(f.calls, first.Queue)
	}
	a.Title = "Updated"
	f.summaries = map[int]model.PR{1: a, 2: b}
	batch := func() *Snapshot {
		f.calls = nil
		p.markDue("a")
		p.markDue("b")
		p.refreshPRs(ctx, t0)
		return (<-p.Updates()).Snapshot
	}
	f.fail = true
	failed := batch()
	if failed.Queue != nil || failed.Sections[0].PRs[0].Title != "Updated" || len(failed.Changed) != 2 || !slices.Equal(f.calls, calls) {
		t.Fatal(failed, f.calls)
	}
	f.fail, f.empty = false, true
	if got := batch(); got.QueueLabel() != "Queue 0" || len(f.calls) != 2 || first.Queue.Total != 3 {
		t.Fatal(got, f.calls)
	}
	f.empty = false
	if got := batch(); got.Queue.Total != 3 {
		t.Fatal(got)
	}
	f.pause = true
	if got := batch(); got.Queue != nil || len(f.calls) != 1 || got.PausedUntil != f.rl.ResetAt {
		t.Fatal(got, f.calls)
	}
}

func TestPRCachePageDepth(t *testing.T) {
	g := newFakeGH()
	p := New(g, Options{User: "me"})
	scope := p.scopes[2]
	g.totals[p.query(scope)] = 3 * gh.PageSize
	ctx := context.Background()
	p.refresh(ctx, t0)
	<-p.Updates()
	p.loadMore(ctx, t0, scope)
	saved := (<-p.Updates()).Snapshot
	p = New(g, Options{User: "me"})
	if !p.RestoreDepth(saved) {
		t.Fatal("depth")
	}
	g.searchErr = errors.New("last scope failed")
	p.refresh(ctx, t0)
	if u := <-p.Updates(); u.Err == nil || u.Snapshot != nil || p.snapshot != nil {
		t.Fatal("published partial snapshot")
	}
	g.searchErr = nil
	p.refresh(ctx, t0.Add(time.Minute))
	u := <-p.Updates()
	if u.Err != nil || len(u.Snapshot.Sections[2].PRs) != 2*gh.PageSize {
		t.Fatalf("retry %+v", u)
	}
}

func TestPRCacheOverlappingPages(t *testing.T) {
	ctx := context.Background()
	opts := Options{User: "me"}
	for _, total := range []int{2 * gh.PageSize, 3 * gh.PageSize} {
		t.Run(fmt.Sprintf("total=%d", total), func(t *testing.T) {
			g := newFakeGH()
			p := New(g, opts)
			scope := p.scopes[2]
			q := p.query(scope)
			g.totals[q] = total
			p.refresh(ctx, t0)
			<-p.Updates()
			p.loadMore(ctx, t0, scope)
			saved := (<-p.Updates()).Snapshot

			g.overlap = q
			p = New(g, opts)
			if !p.RestoreDepth(saved) || p.state[scope].pages != 2 {
				t.Fatal("failed to restore two pages")
			}
			before := *p.state[scope]
			p.refresh(ctx, t0)
			if u := <-p.Updates(); u.Err == nil || u.Snapshot != nil || p.snapshot != nil {
				t.Fatalf("expected error without snapshot for overlapping pages: %+v", u)
			}
			if *p.state[scope] != before || p.failures != 1 || !p.retryAt.Equal(t0.Add(backoffFirst)) {
				t.Fatalf("state %+v, failures %d, retry at %v", p.state[scope], p.failures, p.retryAt)
			}
			g.overlap = ""
			p.refresh(ctx, p.retryAt)
			u := <-p.Updates()
			if u.Err != nil || u.Snapshot == nil || len(u.Snapshot.Sections[2].PRs) != 2*gh.PageSize {
				t.Fatalf("retry: %+v", u)
			}
			for i, pr := range u.Snapshot.Sections[2].PRs {
				if pr.ID != fmt.Sprintf("%s#%d", q, i) {
					t.Fatalf("unexpected PR at %d: %s", i, pr.ID)
				}
			}
		})
	}
}

func TestLoadMoreSkipsRepeatedPR(t *testing.T) {
	ctx := context.Background()
	g := newFakeGH()
	p := New(g, Options{User: "me"})
	scope := p.scopes[2]
	q := p.query(scope)
	g.totals[q] = 2 * gh.PageSize
	p.refresh(ctx, t0)
	<-p.Updates()
	g.overlap = q
	p.loadMore(ctx, t0, scope)
	more := <-p.Updates()
	if more.Err != nil || more.Snapshot == nil || len(more.Snapshot.Sections[2].PRs) != 2*gh.PageSize-1 {
		t.Fatalf("loadMore should skip the duplicate: %+v", more)
	}
}

func TestPRCachePartialQueue(t *testing.T) {
	g := &queueGH{fakeGH: newFakeGH()}
	g.reviewPRs = []model.PR{{ID: "a", BaseRef: "release"}}
	p := New(g, Options{})
	p.refresh(t.Context(), t0)
	saved := (<-p.Updates()).Snapshot
	p = New(g, Options{})
	if !p.RestoreDepth(saved) {
		t.Fatal("restore")
	}
	g.fail = true
	p.refresh(t.Context(), t0)
	if u := <-p.Updates(); u.Snapshot != nil || u.Err == nil {
		t.Fatal("partial queue replaced saved snapshot")
	}
	g.fail = false
	p.refresh(t.Context(), t0.Add(time.Minute))
	if u := <-p.Updates(); u.Snapshot == nil || u.Snapshot.Queue == nil {
		t.Fatal("retry failed")
	}
}

type teamReviewTransport struct{}

func (teamReviewTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	w.Header().Set("Content-Type", "application/json")
	// The same PR is returned by the repository-scoped review search.
	if _, err := fmt.Fprint(w, `{"data":{"viewer":{"login":"me"},"repository":{"pullRequest":{
		"id":"p","state":"OPEN","title":"changed","reviewRequests":{"nodes":[{"requestedReviewer":{"__typename":"Team"}}]}
	}},"search":{"issueCount":1,"nodes":[{"id":"p"}]}}}`); err != nil {
		return nil, err
	}
	return w.Result(), nil
}

func TestFollowUpSingleRefresh(t *testing.T) {
	t.Run("active team request", func(t *testing.T) {
		c, err := gh.New(api.ClientOptions{Host: "github.com", AuthToken: "test-token", Transport: teamReviewTransport{}})
		if err != nil {
			t.Fatal(err)
		}
		fresh, _, err := c.PRSummary(context.Background(), model.Repo{Owner: "a", Name: "b"}, 1)
		if err != nil {
			t.Fatal(err)
		}
		p := Poller{snapshot: &Snapshot{Sections: []Section{
			{Scope: Scope{Kind: ScopeNeedsReview}, Total: 1, PRs: []model.PR{{ID: "p", State: "OPEN", FollowUp: true}}},
		}}}
		p.replacePR("p", fresh)
		review := p.snapshot.Sections[0]
		if review.Total != 1 || len(review.PRs) != 1 || review.PRs[0].Title != "changed" || review.PRs[0].FollowUp {
			t.Fatal(review)
		}
	})

	for _, only := range []bool{false, true} {
		for _, state := range []string{"CLOSED", "MERGED"} {
			old := model.PR{ID: "p", State: "OPEN", FollowUp: true, FollowUpOnly: only}
			fresh := model.PR{ID: "p", State: "OPEN", Title: "changed"}
			p := Poller{snapshot: &Snapshot{Sections: []Section{
				{Scope: Scope{Kind: ScopeNeedsReview}, Total: 1, PRs: []model.PR{old}},
				{Scope: Scope{Kind: ScopeOrg}, Total: 1, PRs: []model.PR{fresh}},
			}}}
			review, org := &p.snapshot.Sections[0], &p.snapshot.Sections[1]
			p.replacePR("p", fresh)
			if !review.PRs[0].FollowUp || review.PRs[0].Title != "changed" || org.PRs[0].FollowUp {
				t.Fatal(p.snapshot)
			}
			fresh.FollowUpChecked = true
			// Assignment or request added to a follow-up-only row, or removed from a shared row.
			fresh.FollowUpOnly = !only
			p.replacePR("p", fresh)
			if review.Total != len(review.PRs) || (review.Total == 0) != fresh.FollowUpOnly || (!fresh.FollowUpOnly && review.PRs[0].FollowUp) || org.Total != 1 {
				t.Fatal(p.snapshot)
			}
			fresh.State = state
			p.replacePR("p", fresh)
			if review.Total+org.Total+len(review.PRs)+len(org.PRs) != 0 {
				t.Fatal(p.snapshot)
			}
		}
	}
}
