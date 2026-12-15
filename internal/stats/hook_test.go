package stats

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"text/template"

	"github.com/asphodel-labs/argus/internal/model"
	"github.com/asphodel-labs/argus/internal/poller"
)

// fakeRunner records the commands. No test runs a real shell command.
type fakeRunner struct {
	calls       [][]string
	code        int
	stderr      string
	err         error
	hadDeadline bool
}

func (f *fakeRunner) Run(ctx context.Context, name string, args ...string) (string, string, int, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	_, f.hadDeadline = ctx.Deadline()
	if f.err != nil {
		return "", "", -1, f.err
	}
	return "", f.stderr, f.code, nil
}

func newHook(r *fakeRunner) *Hook {
	t := template.Must(template.New("stats_hook").Parse("info {{.Review}} {{.Waiting}} {{.Ready}}"))
	return &Hook{Runner: r, Template: t, User: me}
}

func snapshot(review int) *poller.Snapshot {
	prs := make([]model.PR, review)
	approved := model.PR{ReviewDecision: model.DecisionApproved, Rollup: model.CheckSuccess}
	return &poller.Snapshot{Sections: []poller.Section{
		section(poller.ScopeNeedsReview, prs...),
		section(poller.ScopeMine, approved),
	}}
}

func TestHookFirstRun(t *testing.T) {
	r := &fakeRunner{}
	if err := newHook(r).Process(context.Background(), snapshot(2)); err != nil {
		t.Fatalf("Process: %v", err)
	}
	want := [][]string{{"sh", "-c", "info 2 0 1"}}
	if !reflect.DeepEqual(r.calls, want) {
		t.Errorf("calls = %q, want %q", r.calls, want)
	}
	if !r.hadDeadline {
		t.Error("the run context has no deadline")
	}
}

func TestHookChange(t *testing.T) {
	r := &fakeRunner{}
	h := newHook(r)
	ctx := context.Background()
	for _, review := range []int{2, 2, 3} {
		if err := h.Process(ctx, snapshot(review)); err != nil {
			t.Fatalf("Process(%d): %v", review, err)
		}
	}
	want := [][]string{{"sh", "-c", "info 2 0 1"}, {"sh", "-c", "info 3 0 1"}}
	if !reflect.DeepEqual(r.calls, want) {
		t.Errorf("calls = %q, want %q", r.calls, want)
	}
}

func TestHookNonZeroExit(t *testing.T) {
	r := &fakeRunner{code: 2, stderr: "no session\n"}
	h := newHook(r)
	ctx := context.Background()
	err := h.Process(ctx, snapshot(1))
	if err == nil || !strings.Contains(err.Error(), "exit code 2") || !strings.Contains(err.Error(), "no session") {
		t.Fatalf("err = %v, want the exit code and stderr", err)
	}
	r.code, r.stderr = 0, ""
	if err := h.Process(ctx, snapshot(1)); err != nil {
		t.Fatalf("second Process: %v", err)
	}
	if len(r.calls) != 2 {
		t.Errorf("calls = %d, want 2: a failed run must not keep the counts", len(r.calls))
	}
}

func TestHookRunnerError(t *testing.T) {
	start := errors.New("start failed")
	r := &fakeRunner{err: start}
	err := newHook(r).Process(context.Background(), snapshot(1))
	if !errors.Is(err, start) {
		t.Fatalf("err = %v, want %v", err, start)
	}
	if !r.hadDeadline {
		t.Error("the run context has no deadline")
	}
}
