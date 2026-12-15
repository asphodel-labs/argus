package execx

import (
	"context"
	"testing"
	"time"
)

// These tests call /bin/sh, not git, gh, or agtermctl.

func TestExecSuccess(t *testing.T) {
	stdout, stderr, code, err := Exec{}.Run(context.Background(), "/bin/sh", "-c", "echo out; echo err >&2")
	if err != nil || code != 0 {
		t.Fatalf("code = %d, err = %v", code, err)
	}
	if stdout != "out\n" || stderr != "err\n" {
		t.Errorf("stdout = %q, stderr = %q", stdout, stderr)
	}
}

func TestExecNonZeroExit(t *testing.T) {
	_, _, code, err := Exec{}.Run(context.Background(), "/bin/sh", "-c", "exit 10")
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if code != 10 {
		t.Errorf("code = %d, want 10", code)
	}
}

func TestExecStartFailure(t *testing.T) {
	_, _, code, err := Exec{}.Run(context.Background(), "/nonexistent/argus-test-binary")
	if err == nil {
		t.Fatal("err = nil, want a start error")
	}
	if code != -1 {
		t.Errorf("code = %d, want -1", code)
	}
}

func TestExecCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, _, err := Exec{}.Run(ctx, "/bin/sh", "-c", "sleep 5")
	if err == nil {
		t.Fatal("err = nil, want a context error")
	}
}

func TestExecDeadlineWithChild(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, _, _, err := Exec{}.Run(ctx, "/bin/sh", "-c", "sleep 10 & wait")
	if err == nil {
		t.Fatal("err = nil, want a context error")
	}
	if d := time.Since(start); d >= 5*time.Second {
		t.Errorf("Run took %v, want less than 5s", d)
	}
}

// TestExecExitWithChild checks that Run waits for a child that keeps the
// output pipe open after the command exits 0, and keeps its output.
func TestExecExitWithChild(t *testing.T) {
	stdout, _, code, err := Exec{}.Run(context.Background(), "/bin/sh", "-c", "(sleep 1.5; echo late) &")
	if err != nil || code != 0 {
		t.Fatalf("code = %d, err = %v, want 0 and nil", code, err)
	}
	if stdout != "late\n" {
		t.Errorf("stdout = %q, want %q", stdout, "late\n")
	}
}

// TestExecExitWithChildDeadline checks that Run stops to wait for a child
// soon after the deadline, and returns the exit status of the command.
func TestExecExitWithChildDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	stdout, _, code, err := Exec{}.Run(ctx, "/bin/sh", "-c", "echo early; sleep 10 &")
	if err != nil || code != 0 {
		t.Fatalf("code = %d, err = %v, want 0 and nil", code, err)
	}
	if stdout != "early\n" {
		t.Errorf("stdout = %q, want %q", stdout, "early\n")
	}
	if d := time.Since(start); d >= 5*time.Second {
		t.Errorf("Run took %v, want less than 5s", d)
	}
}
