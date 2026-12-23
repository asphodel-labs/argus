package tui

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/asphodel-labs/argus/internal/config"
	"github.com/asphodel-labs/argus/internal/model"
	"github.com/asphodel-labs/argus/internal/notify"
	"github.com/asphodel-labs/argus/internal/poller"
	"github.com/asphodel-labs/argus/internal/state"
)

type cacheGitHub struct {
	*onDemandDetailer
	roll     model.CheckState
	checks   []model.Check
	err      error
	verified int
}

func (g *cacheGitHub) PRChecks(context.Context, model.PR) (model.CheckState, []model.Check, error) {
	g.verified++
	return g.roll, g.checks, g.err
}

func TestPRCacheRestart(t *testing.T) {
	dir := t.TempDir()
	key := state.CacheKey{Host: "github.com", Account: "me", User: "me"}
	w, _ := state.OpenPRCache(dir, key)
	pr, base := overviewFixture()
	pr.BaseSHA, pr.HeadSHA = "base", "head"
	pr.Body = strings.Repeat("saved body\n\n", 20)
	pr.Rollup = model.CheckPending
	pr.Checks = []model.Check{{Name: "old"}}
	base.prs["A"] = pr
	base.files[1][0].Patch = ""
	g := &cacheGitHub{onDemandDetailer: &onDemandDetailer{changesDetailer: base}}
	opts := Options{Me: "me", Detail: g, Cache: w, Poller: newClosedPoller(), Styles: testStyles(t), Now: fixedNow}
	m := mustNew(t, opts)
	poll(m, detailSnapshot(pr))
	press(m, "j", "j")
	run(m, m.loadFile(0))
	poll(m, refreshedSnapshot(30*time.Second, pr))
	if g.verified != 0 || m.detail.cache["A"].verification != nil {
		t.Fatal("live detail scheduled for saved checks verification")
	}
	w.Close()
	if len(g.calls) != 1 || base.callCount() != 1 {
		t.Fatal("missing initial calls")
	}
	opts.Cache, opts.Saved = state.OpenPRCache(dir, key)
	if opts.Saved == nil {
		t.Fatal("missing cache")
	}
	m = mustNew(t, opts)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 12})
	press(m, "j", "j", "enter", "G")
	if m.detail.offset == 0 || !strings.Contains(overviewLines(m), "saved body") {
		t.Fatalf("saved detail unavailable %v %d %d %s", m.focus, m.detail.tab, m.detail.offset, overviewLines(m))
	}
	if m.loadFile(0) != nil || !strings.Contains(m.detail.fileLoads["A"].files["file.go"].patch, "A/head/file.go") {
		t.Fatal("lost file patch")
	}
	press(m, "l", "l")
	if m.detail.tab != tabCI || !strings.Contains(detailText(m), "Stale checks") {
		t.Fatal(detailText(m))
	}
	path := filepath.Join(dir, state.PRCacheFile)
	before, _ := os.ReadFile(path)
	run(m, m.update(pollerMsg{Err: errors.New("offline")}))
	after, _ := os.ReadFile(path)
	status := m.status.Render(140, m.styles)
	if !bytes.Equal(before, after) || !strings.Contains(status, "Saved "+opts.Saved.Snapshot.RefreshedAt.Local().Format("15:04")) || !strings.Contains(status, "offline") {
		t.Fatal(status)
	}
	g.err = errors.New("CI unavailable")
	poll(m, refreshedSnapshot(time.Minute, pr))
	if m.status.Saved || m.status.Err != nil || !strings.Contains(detailText(m), "old") || !strings.Contains(detailText(m), "Stale checks") {
		t.Fatal(detailText(m))
	}
	g.err = nil
	g.roll = pr.Rollup
	g.checks = []model.Check{{Name: "new"}}
	poll(m, refreshedSnapshot(2*time.Minute, pr))
	if !strings.Contains(detailText(m), "new") || strings.Contains(detailText(m), "Stale checks") {
		t.Fatal(detailText(m))
	}
	poll(m, refreshedSnapshot(150*time.Second, pr))
	if g.verified != 2 || m.detail.cache["A"].verification != nil {
		t.Fatal("verified checks became stale again")
	}
	opts.Cache.Close()
	opts.Cache, opts.Saved = state.OpenPRCache(dir, key)
	m = mustNew(t, opts)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 12})
	press(m, "j", "j", "enter", "l", "l")
	pr.Rollup = model.CheckSuccess
	g.roll = pr.Rollup
	g.checks = nil
	poll(m, refreshedSnapshot(3*time.Minute, pr))
	if !strings.Contains(detailText(m), "No checks") || g.verified != 3 || base.callCount() != 1 || len(g.calls) != 1 || m.loadFile(0) != nil {
		t.Fatalf("calls %d %d %d, %s", g.verified, base.callCount(), len(g.calls), detailText(m))
	}
	old := m.detail.fileLoads["A"]
	pr.HeadSHA = "next"
	base.prs["A"] = pr
	poll(m, refreshedSnapshot(4*time.Minute, pr))
	m.fileDiffLoaded(fileDiffMsg{id: "A", revision: old, path: "late"})
	if base.callCount() != 2 || len(m.detail.fileLoads["A"].files) != 0 {
		t.Fatal("obsolete revision")
	}
	pr.IsInMergeQueue = true
	base.prs["A"] = pr
	poll(m, refreshedSnapshot(5*time.Minute, pr))
	if base.callCount() != 3 {
		t.Fatal("queue membership")
	}
	poll(m, refreshedSnapshot(6*time.Minute))
	opts.Cache.Close()
	r, saved := state.OpenPRCache(dir, key)
	defer r.Close()
	if saved == nil || len(saved.Details) != 0 || len(m.detail.cache) != 0 || len(m.detail.fileLoads) != 0 {
		t.Fatal("removed PR retained")
	}
}

type cacheRunner struct{ calls int }

func (r *cacheRunner) Run(context.Context, string, ...string) (string, string, int, error) {
	r.calls++
	return "", "", 0, nil
}

func TestPRCacheSeen(t *testing.T) {
	a := testPR("A", "acme/api", 1, "previous", "alice")
	b := testPR("B", "acme/api", 2, "new", "bob")
	for _, scenario := range []string{"existing", "quiet", "first"} {
		t.Run(scenario, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), notify.SeenFile)
			runner := &cacheRunner{}
			n := &notify.Notifier{Runner: runner, SeenPath: path, Getenv: func(string) string { return "test" }, Now: fixedNow}
			if scenario == "quiet" {
				n.Quiet = config.QuietHours{End: 1440}
			}
			if scenario != "first" {
				if err := notify.SaveSeen(path, poller.SeenFrom(detailSnapshot(a))); err != nil {
					t.Fatal(err)
				}
			}
			before, _ := os.ReadFile(path)
			hook := &fakeNotifier{calls: make(chan *poller.Snapshot, 4)}
			m := mustNew(t, Options{Styles: testStyles(t), Poller: newClosedPoller(), Notifier: Notifiers{n, hook}, Saved: &state.PRCache{Snapshot: detailSnapshot(a, b)}})
			run(m, m.Init())
			after, _ := os.ReadFile(path)
			if !bytes.Equal(before, after) || len(hook.calls) != 0 || len(m.list.marks) != 0 || runner.calls != 0 {
				t.Fatal("restore side effects")
			}
			poll(m, refreshedSnapshot(time.Minute, a, b))
			n.Quiet = config.QuietHours{}
			poll(m, refreshedSnapshot(2*time.Minute, a, b))
			want := 0
			if scenario == "existing" {
				want = 1
			}
			if runner.calls != want || len(hook.calls) != 2 {
				t.Fatalf("notifications %d hooks %d", runner.calls, len(hook.calls))
			}
		})
	}
}

func TestPRCacheBoundedChecks(t *testing.T) {
	pr, base := overviewFixture()
	g := &cacheGitHub{onDemandDetailer: &onDemandDetailer{changesDetailer: base}}
	saved := &state.PRCache{Snapshot: detailSnapshot(), Details: map[string]state.CachedDetail{}}
	for i, id := range []string{"A", "B", "C", "D"} {
		pr.ID = id
		pr.Number = i + 1
		saved.Snapshot.Sections[0].PRs = append(saved.Snapshot.Sections[0].PRs, pr)
		saved.Details[id] = state.CachedDetail{PR: pr, FilesLoaded: true}
	}
	m := mustNew(t, Options{Detail: g, Saved: saved, Poller: newClosedPoller(), Styles: testStyles(t)})
	batch := m.verifyChecks()().(tea.BatchMsg)
	if len(batch) != 2 || len(m.checks.pending) != 2 {
		t.Fatal("unbounded checks")
	}
	old := batch[0]().(checksMsg)
	old.checks = []model.Check{{Name: "late"}}
	if m.verifyChecks() != nil {
		t.Fatal("superseding refresh exceeded concurrency limit")
	}
	run(m, m.checksLoaded(old))
	run(m, batch[1])
	if g.verified != 6 || m.checks.running != 0 || len(m.detail.cache[old.job.id].pr.Checks) != 0 {
		t.Fatal("accepted late verification or dropped work")
	}
}

func TestPRCacheMissingAndRemoved(t *testing.T) {
	a, det := overviewFixture()
	b := testPR("B", "acme/api", 2, "Second", "bob")
	c := testPR("C", "acme/api", 3, "Third", "cat")
	det.prs["B"], det.prs["C"] = b, c
	saved := &state.PRCache{Snapshot: detailSnapshot(a, b), Details: map[string]state.CachedDetail{"A": {PR: a}}}
	m := mustNew(t, Options{Detail: det, Saved: saved, Poller: newClosedPoller(), Styles: testStyles(t)})
	poll(m, refreshedSnapshot(time.Minute, a, b, c))
	if got := strings.Join(det.calls, ""); (got != "BC" && got != "CB") || m.detail.cache["A"].changes == nil {
		t.Fatalf("missing file list or wrong detail calls %v", det.calls)
	}
	b.UpdatedAt = b.UpdatedAt.Add(time.Minute)
	det.prs["B"] = b
	pending := m.handlePoller(poller.Update{Snapshot: refreshedSnapshot(2*time.Minute, a, b)})
	poll(m, refreshedSnapshot(3*time.Minute, a))
	run(m, pending)
	if len(m.detail.cache) != 1 || m.detail.cache["A"].pr.ID != "A" || len(m.detail.running) != 0 {
		t.Fatal("removed result accepted")
	}
}

func TestPRCacheSavedLoads(t *testing.T) {
	dir := t.TempDir()
	key := state.CacheKey{Host: "github.com", Account: "me", User: "me"}
	a, det := overviewFixture()
	a.BaseSHA, a.HeadSHA, a.Rollup = "base", "head", model.CheckSuccess
	det.prs["A"] = a
	det.files[1][0].Patch = ""
	b := testPR("B", "acme/api", 2, "Second", "bob")
	b.BaseSHA, b.HeadSHA, b.Rollup = "old", "tip", model.CheckFailure
	legacy := b
	legacy.BaseSHA = ""
	saved := &state.PRCache{Snapshot: detailSnapshot(a, legacy), Details: map[string]state.CachedDetail{
		"B": {PR: b, Diffs: map[string]state.CachedDiff{"b.go": {Patch: "saved"}}},
	}}
	g := &cacheGitHub{onDemandDetailer: &onDemandDetailer{changesDetailer: det}}
	w, _ := state.OpenPRCache(dir, key)
	opts := Options{Detail: g, Cache: w, Saved: saved, Poller: newClosedPoller(), Styles: testStyles(t), Now: fixedNow}
	m := mustNew(t, opts)
	run(m, m.openPR(a))
	run(m, m.loadFile(0))
	run(m, m.update(pollerMsg{Err: errors.New("incomplete search results")}))
	w.Close()
	opts.Cache, opts.Saved = state.OpenPRCache(dir, key)
	defer opts.Cache.Close()
	if !m.status.Saved || m.status.Err == nil || opts.Saved == nil || len(opts.Saved.Snapshot.Sections[0].PRs) != 2 ||
		opts.Saved.Details["A"].Diffs["file.go"].Patch == "" || opts.Saved.Details["B"].Diffs["b.go"].Patch != "saved" {
		t.Fatal("pending refresh lost saved or newly loaded data")
	}
	m = mustNew(t, opts)
	poll(m, refreshedSnapshot(time.Minute, a, b))
	if det.callCount() != 1 || len(g.calls) != 1 || g.verified != 2 {
		t.Fatalf("unexpected reuse calls: %v %v %d", det.calls, g.calls, g.verified)
	}
	old := m.detail.fileLoads["B"]
	b.BaseSHA = "advanced"
	det.prs["B"] = b
	poll(m, refreshedSnapshot(2*time.Minute, a, b))
	m.fileDiffLoaded(fileDiffMsg{id: "B", revision: old, path: "late"})
	poll(m, refreshedSnapshot(3*time.Minute, a, b))
	if det.callCount() != 2 || g.verified != 2 || m.detail.fileLoads["B"].base != b.BaseSHA || len(m.detail.fileLoads["B"].files) != 0 {
		t.Fatal("base-only update retained obsolete patches or reverified live checks")
	}
}
