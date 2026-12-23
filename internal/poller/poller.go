// Package poller refreshes the PR lists in the background.
//
// The poller checks GET /notifications at the poll interval that GitHub
// sends. It runs a full refresh of all search scopes when new notifications
// arrive, when the refresh interval elapses, or when the user asks for one.
// At each PR poll interval it sends conditional GETs for the PRs of the
// "needs my review" and "my PRs" sections, and reads again each PR that
// changed. The package has no TUI imports.
package poller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/asphodel-labs/argus/internal/gh"
	"github.com/asphodel-labs/argus/internal/model"
)

// Search queries of the scopes that gh does not define.
const (
	queryMine     = "is:pr is:open author:@me"
	queryOrg      = "is:pr is:open org:%s sort:updated-desc"
	queryPersonal = "is:pr is:open user:%s sort:updated-desc"
)

// RateLimitFloor is the remaining GraphQL rate limit below which the poller
// pauses the full refresh until the rate limit resets.
const RateLimitFloor = 200

// Backoff limits after a failed refresh.
const (
	backoffFirst = time.Minute
	backoffMax   = 10 * time.Minute
)

// updatesBuffer is the capacity of the updates channel.
const updatesBuffer = 8

// GH is the part of the gh client that the poller uses.
type GH interface {
	MergeQueue(context.Context, model.Repo, string, string) (gh.QueuePage, gh.RateLimit, error)
	Search(ctx context.Context, q string, first int, after string) (gh.SearchResult, error)
	SearchAll(ctx context.Context, q string) (gh.SearchResult, error)
	NeedsMyReview(ctx context.Context) (gh.SearchResult, error)
	Notifications(ctx context.Context, ifModifiedSince string) (gh.NotificationsResult, error)
	PullETag(ctx context.Context, repo model.Repo, number int, etag string) (bool, string, error)
	CheckRunsETag(ctx context.Context, repo model.Repo, sha, etag string) (bool, string, error)
	StatusETag(ctx context.Context, repo model.Repo, sha, etag string) (bool, string, error)
	PRSummary(ctx context.Context, repo model.Repo, number int) (model.PR, gh.RateLimit, error)
}

// Clock gives the time and timers. Tests use a fake clock.
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

type realClock struct{}

func (realClock) Now() time.Time                         { return time.Now() }
func (realClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// ScopeKind is the kind of a search scope.
type ScopeKind int

// Scope kinds in section order.
const (
	ScopeNeedsReview ScopeKind = iota
	ScopeMine
	ScopeOrg
	ScopePersonal
)

// Scope is one section of the PR list. Org is set only for ScopeOrg.
type Scope struct {
	Kind ScopeKind
	Org  string
}

// paged reports whether the scope loads pages on request. The other
// scopes load all pages.
func (s Scope) paged() bool {
	return s.Kind == ScopeOrg || s.Kind == ScopePersonal
}

// Section is the PRs of one scope.
type Section struct {
	Scope Scope
	PRs   []model.PR
	// Total is the issueCount of the search. Total minus len(PRs) is the
	// number of PRs that LoadMore can still load.
	Total int
}

// QueueData is published only after every branch has been read in full.
type QueueData struct {
	Groups []BranchQueue
	Total  int
}

type BranchQueue struct {
	Repo    model.Repo
	Branch  string
	Entries []gh.QueueEntry
}

func (s *Snapshot) QueueLabel() string {
	if s == nil || s.Queue == nil {
		return "Queue unavailable"
	}
	return fmt.Sprintf("Queue %d", s.Queue.Total)
}

func (p *Poller) readQueues(ctx context.Context, now time.Time) *QueueData {
	type target struct {
		repo   model.Repo
		branch string
	}
	seen := map[target]bool{}
	result := &QueueData{}
	for _, sec := range p.snapshot.Sections {
		for _, pr := range sec.PRs {
			key := target{pr.Repo, pr.BaseRef}
			if seen[key] || pr.BaseRef == "" {
				continue
			}
			seen[key] = true
			group := BranchQueue{Repo: pr.Repo, Branch: pr.BaseRef}
			if !p.readBranchQueue(ctx, now, &group) {
				return nil
			}
			result.Groups = append(result.Groups, group)
			result.Total += len(group.Entries)
		}
	}
	return result
}

// readBranchQueue rejects incomplete pages and duplicate PRs if the queue
// changes during pagination.
func (p *Poller) readBranchQueue(ctx context.Context, now time.Time, group *BranchQueue) bool {
	cursor := ""
	numbers := map[int]bool{}
	for {
		if p.pausedUntil.After(now) || ctx.Err() != nil {
			return false
		}
		page, rl, err := p.gh.MergeQueue(ctx, group.Repo, group.Branch, cursor)
		if !rl.ResetAt.IsZero() {
			p.noteRateLimit(rl)
		}
		if err != nil {
			return false
		}
		for _, entry := range page.Nodes {
			n := entry.PullRequest.Number
			if n <= 0 || numbers[n] {
				return false
			}
			numbers[n] = true
			group.Entries = append(group.Entries, entry)
		}
		if !page.PageInfo.HasNextPage {
			if len(group.Entries) != page.TotalCount {
				return false
			}
			break
		}
		if len(page.Nodes) == 0 || page.PageInfo.EndCursor == "" || page.PageInfo.EndCursor == cursor {
			return false
		}
		cursor = page.PageInfo.EndCursor
	}
	slices.SortFunc(group.Entries, func(a, b gh.QueueEntry) int { return a.Position - b.Position })
	return true
}

// Snapshot is the state of all sections after a refresh or a load more.
type Snapshot struct {
	// Pages is the requested depth in section order, independent of cursors.
	Pages       []int
	Queue       *QueueData // nil when unavailable
	Sections    []Section
	RefreshedAt time.Time
	RateLimit   gh.RateLimit
	// PausedUntil is set while the rate limit pause holds the full refresh.
	PausedUntil time.Time
	// Changed holds the IDs of the PRs that a single-PR refresh read again.
	// It is empty after a full refresh and after a load more.
	Changed []string
}

// Update is one message on the updates channel. It has a snapshot or an
// error. After an error the TUI keeps the last snapshot.
type Update struct {
	Snapshot *Snapshot
	Err      error
}

// Options configure a Poller.
type Options struct {
	User            string
	Orgs            []string
	RefreshInterval time.Duration
	// MinRefreshGap is the minimum time between the start of the last full
	// refresh and a full refresh that new notifications start.
	MinRefreshGap time.Duration
	// PRPollInterval is the time between two ETag polls of the PRs of the
	// "needs my review" and "my PRs" sections. It must be positive.
	PRPollInterval time.Duration
	// Clock is the real clock when nil.
	Clock Clock
}

// scopeState is the paging state of a scope.
type scopeState struct {
	pages   int
	cursor  string
	hasNext bool
}

// Poller runs the poll loop. Create it with New and start it with Run.
type Poller struct {
	gh      GH
	opts    Options
	clock   Clock
	scopes  []Scope
	updates chan Update
	wake    chan struct{}

	mu          sync.Mutex
	refreshReq  bool
	loadMoreReq []Scope

	// The fields below belong to the Run goroutine.
	state        map[Scope]*scopeState
	restoring    bool
	snapshot     *Snapshot
	lastModified string
	nextPoll     time.Time
	lastRefresh  time.Time // start of the last full refresh
	lastSuccess  time.Time // start of the last full refresh that succeeded
	notifyDue    bool      // new notifications wait for a full refresh
	userDue      bool      // a user request waits for the rate limit pause
	failures     int
	retryAt      time.Time
	pausedUntil  time.Time
	nextPRPoll   time.Time
	prInterval   time.Duration     // PR poll interval after the secondary limit backoff
	etags        map[string]*etags // ETags of the polled PRs, by PR ID
	prDue        []string          // IDs of the PRs that wait for a single-PR refresh
}

// etags are the ETags of the conditional GETs of one PR. ciSHA is the head
// commit of the check-runs and status ETags.
type etags struct {
	pull, checkRuns, status string
	ciSHA                   string
}

// New returns a Poller for the scopes of opts.
func New(g GH, opts Options) *Poller {
	clock := opts.Clock
	if clock == nil {
		clock = realClock{}
	}
	scopes := []Scope{{Kind: ScopeNeedsReview}, {Kind: ScopeMine}}
	for _, org := range opts.Orgs {
		scopes = append(scopes, Scope{Kind: ScopeOrg, Org: org})
	}
	scopes = append(scopes, Scope{Kind: ScopePersonal})

	state := make(map[Scope]*scopeState, len(scopes))
	for _, s := range scopes {
		state[s] = &scopeState{pages: 1}
	}
	return &Poller{
		gh:      g,
		opts:    opts,
		clock:   clock,
		scopes:  scopes,
		updates: make(chan Update, updatesBuffer),
		wake:    make(chan struct{}, 1),
		state:   state,
		etags:   map[string]*etags{},

		prInterval: opts.PRPollInterval,
	}
}

// RestoreDepth seeds the first search before Run. Only a complete live
// search may install a pollable snapshot or pagination cursors.
func (p *Poller) RestoreDepth(s *Snapshot) bool {
	if len(s.Sections) != len(p.scopes) || len(s.Pages) != len(p.scopes) {
		return false
	}
	for i, scope := range p.scopes {
		if scope != s.Sections[i].Scope || s.Pages[i] < 1 || (!scope.paged() && s.Pages[i] != 1) {
			return false
		}
	}
	for i, scope := range p.scopes {
		p.state[scope].pages = s.Pages[i]
	}
	p.restoring = true
	return true
}

// Updates returns the channel of snapshots and errors. Run closes it when
// it returns.
func (p *Poller) Updates() <-chan Update { return p.updates }

// RefreshNow asks for a full refresh. The refresh skips the minimum gap and
// the backoff. It waits only for the rate limit pause. The call does not
// block.
func (p *Poller) RefreshNow() {
	p.mu.Lock()
	p.refreshReq = true
	p.mu.Unlock()
	p.signal()
}

// LoadMore asks for the next page of a paged scope (an org or personal).
// The request skips the minimum gap. The call does not block.
func (p *Poller) LoadMore(scope Scope) {
	p.mu.Lock()
	p.loadMoreReq = append(p.loadMoreReq, scope)
	p.mu.Unlock()
	p.signal()
}

func (p *Poller) signal() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// Run runs the poll loop until ctx ends. It starts with a full refresh.
func (p *Poller) Run(ctx context.Context) error {
	defer close(p.updates)
	p.userDue = true
	p.nextPoll = p.clock.Now()
	p.nextPRPoll = p.clock.Now().Add(p.prInterval)
	for {
		now := p.clock.Now()
		p.handleRequests(ctx, now)
		if !now.Before(p.nextPoll) {
			p.checkNotifications(ctx, now)
		}
		if !now.Before(p.refreshAt()) {
			p.refresh(ctx, now)
		}
		if !now.Before(p.nextPRPoll) {
			p.pollPRs(ctx, now)
		}
		p.refreshPRs(ctx, now)
		if ctx.Err() != nil {
			return ctx.Err()
		}

		next := p.nextPoll
		if at := p.refreshAt(); at.Before(next) {
			next = at
		}
		if p.nextPRPoll.Before(next) {
			next = p.nextPRPoll
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.clock.After(next.Sub(now)):
		case <-p.wake:
		}
	}
}

// handleRequests takes the pending user requests. A refresh request makes
// the refresh due at once; load more requests run at once.
func (p *Poller) handleRequests(ctx context.Context, now time.Time) {
	p.mu.Lock()
	refresh, loads := p.refreshReq, p.loadMoreReq
	p.refreshReq, p.loadMoreReq = false, nil
	p.mu.Unlock()

	if refresh {
		p.userDue = true
	}
	for _, s := range loads {
		p.loadMore(ctx, now, s)
	}
}

// refreshAt returns the time of the next full refresh.
func (p *Poller) refreshAt() time.Time {
	var at time.Time
	switch {
	case p.userDue:
		// A user request skips the gap and the backoff.
	case p.failures > 0:
		at = p.retryAt
	default:
		at = p.lastSuccess.Add(p.opts.RefreshInterval)
		if p.notifyDue {
			if gapEnd := p.lastRefresh.Add(p.opts.MinRefreshGap); gapEnd.Before(at) {
				at = gapEnd
			}
		}
	}
	if p.pausedUntil.After(at) {
		at = p.pausedUntil
	}
	return at
}

// checkNotifications sends GET /notifications. After the first check, a
// new thread of a 200 reply starts a single-PR refresh or makes a full
// refresh due. See handleThreads.
func (p *Poller) checkNotifications(ctx context.Context, now time.Time) {
	res, err := p.gh.Notifications(ctx, p.lastModified)
	if err != nil {
		p.nextPoll = now.Add(gh.DefaultPollInterval)
		p.send(ctx, Update{Err: fmt.Errorf("check notifications: %w", err)})
		return
	}
	p.nextPoll = now.Add(res.PollInterval)
	// The first check only records Last-Modified: the start refresh
	// already reads the current state.
	if res.Changed && p.lastModified != "" {
		p.handleThreads(res.Threads)
	}
	if res.LastModified != "" {
		p.lastModified = res.LastModified
	}
}

// handleThreads handles the threads of a 200 reply. A thread is new when
// its UpdatedAt is after the previous Last-Modified, or when that value
// does not parse. GitHub sets UpdatedAt on each new event of a thread. A
// new thread of a PR in the snapshot starts a single-PR refresh, unless its
// reason is review_requested or assign. Any other new thread makes a full
// refresh due.
func (p *Poller) handleThreads(threads []gh.Notification) {
	since, sinceErr := http.ParseTime(p.lastModified)
	for _, t := range threads {
		if sinceErr == nil && !t.UpdatedAt.After(since) {
			continue
		}
		if id, ok := p.threadPR(t); ok {
			p.markDue(id)
			continue
		}
		p.notifyDue = true
	}
}

// threadPR returns the ID of the snapshot PR that the thread t is about. It
// reports false for a thread that needs a full refresh.
func (p *Poller) threadPR(t gh.Notification) (string, bool) {
	if t.Type != "PullRequest" || t.Reason == "review_requested" || t.Reason == "assign" || p.snapshot == nil {
		return "", false
	}
	n, ok := pullNumber(t.URL)
	if !ok {
		return "", false
	}
	for _, sec := range p.snapshot.Sections {
		for _, pr := range sec.PRs {
			if pr.Repo == t.Repo && pr.Number == n {
				return pr.ID, true
			}
		}
	}
	return "", false
}

// pullNumber returns the PR number of an API URL of the form
// .../repos/{owner}/{repo}/pulls/{number}.
func pullNumber(raw string) (int, bool) {
	u, err := url.Parse(raw)
	if err != nil {
		return 0, false
	}
	parts := strings.Split(strings.TrimSuffix(u.Path, "/"), "/")
	if len(parts) < 2 || parts[len(parts)-2] != "pulls" {
		return 0, false
	}
	n, err := strconv.Atoi(parts[len(parts)-1])
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

func (p *Poller) markDue(id string) {
	if !slices.Contains(p.prDue, id) {
		p.prDue = append(p.prDue, id)
	}
}

// pollPRs sends the conditional GETs of one PR poll tick. The first 200
// for a PR only stores the ETag. A later 200 makes a single-PR refresh
// due. A failed call skips the rest of that PR for the tick. A secondary
// limit error doubles the PR poll interval, up to RefreshInterval. A tick
// with no error resets the interval.
func (p *Poller) pollPRs(ctx context.Context, now time.Time) {
	defer func() { p.nextPRPoll = now.Add(p.prInterval) }()
	if p.snapshot == nil {
		return
	}
	var (
		prs      []model.PR
		polled   = map[string]bool{}
		failed   int
		firstErr error
		limited  bool
	)
	for _, sec := range p.snapshot.Sections {
		if sec.Scope.Kind != ScopeNeedsReview && sec.Scope.Kind != ScopeMine {
			continue
		}
		for _, pr := range sec.PRs {
			if !polled[pr.ID] {
				polled[pr.ID] = true
				prs = append(prs, pr)
			}
		}
	}
	for id := range p.etags {
		if !polled[id] {
			delete(p.etags, id)
		}
	}

	for _, pr := range prs {
		changed, err := p.pollPR(ctx, pr)
		// A call before the failed one can store a new ETag. The change
		// of that call still makes the refresh due.
		if changed {
			p.markDue(pr.ID)
		}
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			failed++
			if firstErr == nil {
				firstErr = fmt.Errorf("poll %s#%d: %w", pr.Repo.FullName(), pr.Number, err)
			}
			limited = limited || errors.Is(err, gh.ErrSecondaryLimit)
		}
	}

	switch {
	case limited:
		p.prInterval = min(2*p.prInterval, p.opts.RefreshInterval)
	case failed == 0:
		p.prInterval = p.opts.PRPollInterval
	}
	if firstErr != nil {
		if failed > 1 {
			firstErr = fmt.Errorf("%w (%d of %d PRs failed)", firstErr, failed, len(prs))
		}
		p.send(ctx, Update{Err: firstErr})
	}
}

// pollPR sends the conditional GETs of one PR and reports whether a call
// after the first one for its ETag got a 200. It polls check-runs and
// status of the head commit only while the rollup is PENDING or EXPECTED.
// A failed call stops the calls of the PR. The result then still reports
// a 200 of an earlier call, because that call stored the new ETag.
func (p *Poller) pollPR(ctx context.Context, pr model.PR) (bool, error) {
	e := p.etags[pr.ID]
	if e == nil {
		e = &etags{}
		p.etags[pr.ID] = e
	}
	var hit bool
	poll := func(stored *string, call func(etag string) (bool, string, error)) error {
		ok, etag, err := call(*stored)
		if err != nil {
			return err
		}
		if ok && *stored != "" {
			hit = true
		}
		*stored = etag
		return nil
	}
	if err := poll(&e.pull, func(etag string) (bool, string, error) {
		return p.gh.PullETag(ctx, pr.Repo, pr.Number, etag)
	}); err != nil {
		return hit, err
	}
	if pr.Rollup != model.CheckPending && pr.Rollup != model.CheckExpected {
		return hit, nil
	}
	if e.ciSHA != pr.HeadSHA {
		e.ciSHA, e.checkRuns, e.status = pr.HeadSHA, "", ""
	}
	if err := poll(&e.checkRuns, func(etag string) (bool, string, error) {
		return p.gh.CheckRunsETag(ctx, pr.Repo, pr.HeadSHA, etag)
	}); err != nil {
		return hit, err
	}
	if err := poll(&e.status, func(etag string) (bool, string, error) {
		return p.gh.StatusETag(ctx, pr.Repo, pr.HeadSHA, etag)
	}); err != nil {
		return hit, err
	}
	return hit, nil
}

// refreshPRs reads again each PR that waits for a single-PR refresh, and
// sends one snapshot with Changed. A PR whose state is not OPEN leaves
// every section. A failed read sends an error, keeps the old summary, and
// makes the PR due again for the next call, because the PR poll already
// stored the new ETag and gets a 304 after that. The rate limit pause
// holds the rest of the PRs; the full refresh at the end of the pause
// reads them.
func (p *Poller) refreshPRs(ctx context.Context, now time.Time) {
	if p.snapshot == nil {
		return
	}
	var changed, failed []string
	defer func() {
		for _, id := range failed {
			p.markDue(id)
		}
	}()
	for len(p.prDue) > 0 && !p.pausedUntil.After(now) {
		id := p.prDue[0]
		p.prDue = p.prDue[1:]
		old, ok := p.findPR(id)
		if !ok {
			continue
		}
		pr, rl, err := p.gh.PRSummary(ctx, old.Repo, old.Number)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			p.notePause(rl)
			failed = append(failed, id)
			p.send(ctx, Update{Err: fmt.Errorf("refresh %s#%d: %w", old.Repo.FullName(), old.Number, err)})
			continue
		}
		p.noteRateLimit(rl)
		p.replacePR(id, pr)
		changed = append(changed, id)
	}
	if len(changed) > 0 {
		p.sendSnapshot(ctx, now, changed)
	}
}

// findPR returns the first PR of the snapshot with the ID id.
func (p *Poller) findPR(id string) (model.PR, bool) {
	for _, sec := range p.snapshot.Sections {
		if i := slices.IndexFunc(sec.PRs, func(pr model.PR) bool { return pr.ID == id }); i >= 0 {
			return sec.PRs[i], true
		}
	}
	return model.PR{}, false
}

// replacePR puts pr in place of the PR with the ID id in every section.
// A PR that is not OPEN leaves the sections, and the Total of each such
// section goes down by one.
func (p *Poller) replacePR(id string, pr model.PR) {
	open := pr.State == string(gh.PRStateOpen)
	for i := range p.snapshot.Sections {
		sec := &p.snapshot.Sections[i]
		j := slices.IndexFunc(sec.PRs, func(old model.PR) bool { return old.ID == id })
		if j < 0 {
			continue
		}
		next := pr
		if sec.Scope.Kind == ScopeNeedsReview {
			old := sec.PRs[j]
			if !next.FollowUpChecked {
				next.FollowUp = next.FollowUp || old.FollowUp
				next.FollowUpOnly = old.FollowUpOnly
			}
		} else {
			next.FollowUp = false
			next.FollowUpOnly = false
		}
		if open && (!next.FollowUpOnly || next.FollowUp) {
			sec.PRs[j] = next
			continue
		}
		sec.PRs = slices.Delete(sec.PRs, j, j+1)
		sec.Total = max(sec.Total-1, 0)
	}
}

// refresh reads all scopes. On a failure it keeps the last snapshot and
// sets the backoff.
func (p *Poller) refresh(ctx context.Context, now time.Time) {
	p.userDue, p.notifyDue = false, false
	p.lastRefresh = now

	sections, rl, err := p.fetchAll(ctx)
	if err == nil {
		p.snapshot = &Snapshot{Sections: sections, RefreshedAt: now}
		p.noteRateLimit(rl)
		p.snapshot.Queue = p.readQueues(ctx, now)
		if p.restoring && p.snapshot.Queue == nil {
			p.snapshot = nil
			err = errors.New("incomplete merge queue")
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		// The scopes before the failure can report a low rate limit.
		p.notePause(rl)
		p.failures++
		p.retryAt = now.Add(backoff(p.failures))
		p.send(ctx, Update{Err: fmt.Errorf("refresh: %w", err)})
		return
	}
	p.failures = 0
	p.lastSuccess = now
	// The full refresh reads the PRs that wait for a single-PR refresh.
	p.prDue = nil
	p.restoring = false
	p.publishSnapshot(ctx, now, nil)
}

// fetchAll reads every scope. A paged scope reads the page count that the
// user loaded. The rate limit is the value after the last scope that
// succeeded, also when a later scope fails.
func (p *Poller) fetchAll(ctx context.Context) ([]Section, gh.RateLimit, error) {
	sections := make([]Section, 0, len(p.scopes))
	states := make(map[Scope]scopeState, len(p.scopes))
	var rl gh.RateLimit
	for _, s := range p.scopes {
		var (
			res gh.SearchResult
			err error
		)
		switch s.Kind {
		case ScopeNeedsReview:
			res, err = p.gh.NeedsMyReview(ctx)
		case ScopeMine:
			res, err = p.gh.SearchAll(ctx, queryMine)
		default:
			res, err = p.fetchPages(ctx, p.query(s), p.state[s].pages)
		}
		if err != nil {
			return nil, rl, fmt.Errorf("%s: %w", s, err)
		}
		rl = res.RateLimit
		if (!res.HasNextPage && res.IssueCount > len(res.PRs)) || (res.HasNextPage && (!s.paged() || res.EndCursor == "" || len(res.PRs) == 0)) {
			return nil, rl, fmt.Errorf("%s: incomplete search results", s)
		}
		sections = append(sections, Section{Scope: s, PRs: res.PRs, Total: res.IssueCount})
		states[s] = scopeState{pages: p.state[s].pages, cursor: res.EndCursor, hasNext: res.HasNextPage}
	}
	// Change the paging state only when every scope succeeded.
	for s, st := range states {
		*p.state[s] = st
	}
	return sections, rl, nil
}

// fetchPages reads up to pages pages of q from the start.
func (p *Poller) fetchPages(ctx context.Context, q string, pages int) (gh.SearchResult, error) {
	var all gh.SearchResult
	seen := make(map[string]bool)
	after := ""
	for range pages {
		page, err := p.gh.Search(ctx, q, gh.PageSize, after)
		if err != nil {
			return gh.SearchResult{}, err
		}
		// A repeated PR can hide a missing one even when IssueCount matches.
		for _, pr := range page.PRs {
			if seen[pr.ID] {
				return gh.SearchResult{}, fmt.Errorf("incomplete search results for %q: repeated PR", q)
			}
			seen[pr.ID] = true
		}
		all.PRs = append(all.PRs, page.PRs...)
		all.IssueCount = page.IssueCount
		all.EndCursor = page.EndCursor
		all.HasNextPage = page.HasNextPage
		all.RateLimit = page.RateLimit
		if !page.HasNextPage || page.EndCursor == "" {
			break
		}
		after = page.EndCursor
	}
	return all, nil
}

// loadMore reads the next page of a paged scope and adds it to the
// snapshot. A failure sends an error and does not change the backoff.
func (p *Poller) loadMore(ctx context.Context, now time.Time, s Scope) {
	st, ok := p.state[s]
	if !ok || !s.paged() || p.snapshot == nil || !st.hasNext {
		return
	}
	page, err := p.gh.Search(ctx, p.query(s), gh.PageSize, st.cursor)
	if err != nil {
		if ctx.Err() == nil {
			p.send(ctx, Update{Err: fmt.Errorf("load more %s: %w", s, err)})
		}
		return
	}
	st.pages++
	st.cursor = page.EndCursor
	st.hasNext = page.HasNextPage && page.EndCursor != ""

	i := slices.IndexFunc(p.snapshot.Sections, func(sec Section) bool { return sec.Scope == s })
	sec := &p.snapshot.Sections[i]
	// The order of sort:updated-desc can move a PR to the next page.
	// Such a PR stays at its first position.
	for _, pr := range page.PRs {
		if !slices.ContainsFunc(sec.PRs, func(old model.PR) bool { return old.ID == pr.ID }) {
			sec.PRs = append(sec.PRs, pr)
		}
	}
	sec.Total = page.IssueCount
	p.noteRateLimit(page.RateLimit)
	p.sendSnapshot(ctx, now, nil)
}

// noteRateLimit stores rl in the snapshot and calls notePause.
func (p *Poller) noteRateLimit(rl gh.RateLimit) {
	p.snapshot.RateLimit = rl
	p.notePause(rl)
}

// notePause starts the pause when the remaining points fall below
// RateLimitFloor. A zero rl has no ResetAt and starts no pause.
func (p *Poller) notePause(rl gh.RateLimit) {
	if rl.Remaining < RateLimitFloor && rl.ResetAt.After(p.pausedUntil) {
		p.pausedUntil = rl.ResetAt
	}
}

func (p *Poller) query(s Scope) string {
	if s.Kind == ScopeOrg {
		return fmt.Sprintf(queryOrg, s.Org)
	}
	return fmt.Sprintf(queryPersonal, p.opts.User)
}

// sendSnapshot sends a copy of the snapshot with the changed PR IDs. The
// queue data is immutable. Copy the section slices so a later load more does not
// change it.
func (p *Poller) sendSnapshot(ctx context.Context, now time.Time, changed []string) {
	p.snapshot.Queue = p.readQueues(ctx, now)
	p.publishSnapshot(ctx, now, changed)
}

func (p *Poller) publishSnapshot(ctx context.Context, now time.Time, changed []string) {
	snap := *p.snapshot
	snap.Changed = changed
	snap.Pages = make([]int, len(snap.Sections))
	for i, sec := range snap.Sections {
		snap.Pages[i] = p.state[sec.Scope].pages
	}
	if p.pausedUntil.After(now) {
		snap.PausedUntil = p.pausedUntil
	}
	snap.Sections = slices.Clone(snap.Sections)
	for i := range snap.Sections {
		snap.Sections[i].PRs = slices.Clone(snap.Sections[i].PRs)
	}
	p.send(ctx, Update{Snapshot: &snap})
}

func (p *Poller) send(ctx context.Context, u Update) {
	select {
	case p.updates <- u:
	case <-ctx.Done():
	}
}

// backoff returns the retry delay after n failed refreshes in a row:
// 1, 2, 4, 8, then 10 minutes.
func backoff(n int) time.Duration {
	d := backoffFirst
	for i := 1; i < n && d < backoffMax; i++ {
		d *= 2
	}
	return min(d, backoffMax)
}

// String returns a short name of the scope for error messages.
func (s Scope) String() string {
	switch s.Kind {
	case ScopeNeedsReview:
		return "needs my review"
	case ScopeMine:
		return "my PRs"
	case ScopeOrg:
		return "org " + s.Org
	default:
		return "personal"
	}
}
