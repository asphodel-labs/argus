package stats

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"text/template"
	"time"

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

// TestHookFailureClearsLastSuccess checks that a failed run with new counts
// clears the counts of the last successful run. A failed run can publish its
// counts before it fails, so a return to the old counts must run again.
func TestHookFailureClearsLastSuccess(t *testing.T) {
	for _, tc := range []struct {
		name string
		fail func(r *fakeRunner)
	}{
		{"non-zero exit", func(r *fakeRunner) { r.code = 1 }},
		{"runner error", func(r *fakeRunner) { r.err = errors.New("context deadline exceeded") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &fakeRunner{}
			h := newHook(r)
			ctx := context.Background()
			if err := h.Process(ctx, snapshot(1)); err != nil {
				t.Fatalf("first Process: %v", err)
			}
			tc.fail(r)
			if err := h.Process(ctx, snapshot(2)); err == nil {
				t.Fatal("second Process: err = nil, want an error")
			}
			r.code, r.err = 0, nil
			if err := h.Process(ctx, snapshot(1)); err != nil {
				t.Fatalf("third Process: %v", err)
			}
			want := [][]string{{"sh", "-c", "info 1 0 1"}, {"sh", "-c", "info 2 0 1"}, {"sh", "-c", "info 1 0 1"}}
			if !reflect.DeepEqual(r.calls, want) {
				t.Errorf("calls = %q, want %q", r.calls, want)
			}
		})
	}
}

// TestHookTimeoutMessage checks that a runner error names the timeout only
// when the run context passed its deadline.
func TestHookTimeoutMessage(t *testing.T) {
	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	canceled, cancel2 := context.WithCancel(context.Background())
	cancel2()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		want string
	}{
		{"deadline", expired, "stats hook: timed out after 30s: signal: killed"},
		{"canceled", canceled, "stats hook: signal: killed"},
		{"no context error", context.Background(), "stats hook: signal: killed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &fakeRunner{err: errors.New("signal: killed")}
			err := newHook(r).Process(tc.ctx, snapshot(1))
			if err == nil || err.Error() != tc.want {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}
