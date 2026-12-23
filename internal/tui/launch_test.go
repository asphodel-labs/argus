package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/asphodel-labs/argus/internal/config"
	"github.com/asphodel-labs/argus/internal/execx"
	"github.com/asphodel-labs/argus/internal/launch"
	"github.com/asphodel-labs/argus/internal/model"
	"github.com/asphodel-labs/argus/internal/review"
)

// fakeLauncher records the PR of each launch.
type fakeLauncher struct {
	mu  sync.Mutex
	prs []model.PR
	wt  review.Worktree
	err error
}

func (f *fakeLauncher) Launch(_ context.Context, pr model.PR) (review.Worktree, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prs = append(f.prs, pr)
	return f.wt, f.err
}

func TestClaudeKeyLaunchesOpenedPR(t *testing.T) {
	l := &fakeLauncher{}
	env := newActionModel(t, reviewPR())
	env.m.launcher = l
	env.press("p")
	if len(l.prs) != 1 || l.prs[0].ID != "PR_1" || l.prs[0].BaseRef != "main" {
		t.Fatalf("launches %+v", l.prs)
	}
	if msg := env.m.Status().Message(); msg != "claude acme/api#7: session started" {
		t.Fatalf("message %q", msg)
	}
}

func TestClaudeKeyShowsExcludeWarning(t *testing.T) {
	l := &fakeLauncher{wt: review.Worktree{ExcludeErr: errors.New("add .worktrees/ to info/exclude: permission denied")}}
	env := newActionModel(t, reviewPR())
	env.m.launcher = l
	env.press("p")
	want := "claude acme/api#7: session started; warning: add .worktrees/ to info/exclude: permission denied"
	if msg := env.m.Status().Message(); msg != want {
		t.Fatalf("message %q, want %q", msg, want)
	}
}

// TestClaudeKeyShowsDirtyWarning checks that a dirty worktree shows a
// warning with the info/exclude error after the launch.
func TestClaudeKeyShowsDirtyWarning(t *testing.T) {
	l := &fakeLauncher{wt: review.Worktree{Dirty: true, ExcludeErr: errors.New("permission denied")}}
	env := newActionModel(t, reviewPR())
	env.m.launcher = l
	env.press("p")
	want := "claude acme/api#7: session started; warning: the worktree has local changes, so argus did not move it to the PR head" +
		"; warning: permission denied"
	if msg := env.m.Status().Message(); msg != want {
		t.Fatalf("message %q, want %q", msg, want)
	}
}

func TestClaudeKeyErrors(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"no agterm", launch.ErrNoAgterm, "Claude launch requires agterm"},
		{"session open", launch.ErrSessionOpen, "claude acme/api#7: a session is open already"},
		{"launch error", errors.New("agtermctl session new exited with code 1: no socket\nmore"),
			"claude acme/api#7 failed: agtermctl session new exited with code 1: no socket"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newActionModel(t, reviewPR())
			env.m.launcher = &fakeLauncher{err: tt.err}
			env.press("p")
			if msg := env.m.Status().Message(); msg != tt.want {
				t.Fatalf("message %q, want %q", msg, tt.want)
			}
		})
	}
}

func TestClaudeKeyMissingCloneOpensClonePrompt(t *testing.T) {
	env := newActionModel(t, reviewPR())
	env.m.launcher = &fakeLauncher{err: &review.MissingClone{Repo: "acme/api", Dir: "/src/acme/api"}}
	env.m.cloner = &review.Worktrees{Runner: env.runner}
	env.press("p")
	if got := env.dialogText(); !strings.Contains(got, "No local clone of acme/api.") {
		t.Fatalf("no clone prompt:\n%s", got)
	}
}

func TestClaudeKeyWithoutLauncherOrDetail(t *testing.T) {
	env := newActionModel(t, reviewPR())
	env.press("p")
	if msg := env.m.Status().Message(); msg != "Claude launch is not available" {
		t.Fatalf("message %q", msg)
	}

	l := &fakeLauncher{}
	env = newActionModel(t, reviewPR())
	env.m.launcher = l
	delete(env.m.detail.cache, "PR_1")
	env.press("p")
	if msg := env.m.Status().Message(); msg != "the PR detail is not loaded yet" {
		t.Fatalf("message %q", msg)
	}
	if len(l.prs) != 0 {
		t.Fatalf("launches %+v", l.prs)
	}
}

// TestClaudeKeyRunsSetupThenLaunch drives p with the real launch.Claude
// and review.Worktrees on a fake runner: the worktree setup runs first,
// then agtermctl starts Claude with the worktree as --cwd.
func TestClaudeKeyRunsSetupThenLaunch(t *testing.T) {
	env := newActionModel(t, reviewPR())
	root := t.TempDir()
	clone := filepath.Join(root, "acme", "api")
	if err := os.MkdirAll(filepath.Join(clone, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	env.m.launcher = &launch.Claude{
		Worktrees: &review.Worktrees{Runner: env.runner, RepoRoot: root},
		Runner:    env.runner,
		SessionID: "s1",
		Bin:       "/bin/claude",
		Getenv:    func(string) string { return "" },
	}
	env.runner.stdout = map[string]string{"agtermctl window list --json": `{"result":{"windows":[]}}`}
	env.press("p")

	wtDir := filepath.Join(clone, ".worktrees", "argus-pr-7")
	git := []string{"git", "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-C"}
	want := [][]string{
		{"agtermctl", "window", "list", "--json"},
		append(slices.Clone(git), clone, "config", "--get-regexp", `^remote\..*\.url$`),
		{"gh", "auth", "token", "--hostname", "github.com"},
		append(slices.Clone(git), clone, "-c", "credential.helper=", "-c", "credential.helper=!gh auth git-credential", "fetch", "https://github.com/acme/api.git", "refs/pull/7/head", "+refs/heads/main:refs/remotes/origin/main"),
		append(slices.Clone(git), clone, "rev-parse", "--git-path", "info/exclude"),
		append(slices.Clone(git), clone, "worktree", "add", "--detach", wtDir, "abc123"),
		append(slices.Clone(git), wtDir, "ls-files", "-z", "--", "*mise.toml", "*mise.*.toml", "*.tool-versions"),
		{"agtermctl", "session", "new", "--workspace-name", "reviews", "--create-workspace",
			"--cwd", wtDir, "--name", "api#7",
			"--command", `'/bin/zsh' -lc ''\''/bin/claude'\'' '\''--setting-sources'\'' '\''user'\'' '\''--strict-mcp-config'\'' '\''/pr https://github.com/acme/api/pull/7'\'''`},
	}
	env.runner.mu.Lock()
	got := env.runner.calls
	env.runner.mu.Unlock()
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("calls:\n got %q\nwant %q", got, want)
	}
	// The fake runner gives no info/exclude path. The status bar shows the
	// warning, and the launch goes on.
	msg := env.m.Status().Message()
	if wantMsg := "claude acme/api#7: session started; warning: add .worktrees/ to info/exclude: git rev-parse --git-path info/exclude returned no path"; msg != wantMsg {
		t.Fatalf("message %q, want %q", msg, wantMsg)
	}
}

func TestReviewCommand(t *testing.T) {
	synctest.Test(t, testReviewCommand)
}

func testReviewCommand(t *testing.T) {
	defer time.Sleep(2 * MessageTimeout) // Drain the timers skipped by drive.
	root := t.TempDir()
	t.Setenv("PATH", root)
	line := (&Model{}).newCommandLine()
	agents := line.options("review ")
	if !slices.Equal(agents, []string{"claude", "pi", "codex"}) {
		t.Fatal(agents)
	}
	for _, agent := range agents {
		if err := os.WriteFile(filepath.Join(root, agent), []byte("#!/bin/sh\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	pr := reviewPR()
	env := newActionModel(t, pr)
	m := env.m
	other := pr
	other.ID, other.Number, other.URL = "PR_2", 8, "https://github.com/acme/api/pull/8"
	m.list.setSnapshot(detailSnapshot(pr, other))
	m.list.cursor = 3
	m.cursorID = other.ID // Keep followCursor from reopening the highlighted row.
	if selectedID(t, m) != other.ID {
		t.Fatal("expected second row highlighted")
	}
	m.detail.sel.URL = "stale"
	clone := filepath.Join(root, "acme", "api")
	if err := os.MkdirAll(filepath.Join(clone, ".git"), 0755); err != nil {
		t.Fatal(err)
	}
	base := &launch.Claude{
		Worktrees: &review.Worktrees{Runner: env.runner, RepoRoot: root},
		Runner:    env.runner, SessionID: "s1", Bin: "/default/claude",
		Getenv: func(string) string { return "/bin/sh" },
	}
	m.launcher, m.cloner = base, base.Worktrees
	const windows = "agtermctl window list --json"
	env.runner.stdout = map[string]string{windows: `{"result":{"windows":[]}}`}
	labels := map[string]string{"claude": "Claude", "pi": "Pi", "codex": "Codex"}
	checkLaunch := func(bin, agent, mode string) {
		t.Helper()
		var launches [][]string
		for _, call := range env.runner.calls {
			if len(call) >= 3 && slices.Equal(call[:3], []string{"agtermctl", "session", "new"}) {
				launches = append(launches, call)
			}
		}
		inner := execx.ShellQuote(bin)
		if agent == "claude" {
			inner += " '--setting-sources' 'user' '--strict-mcp-config'"
		}
		prompt := "/pr " + pr.URL
		if mode != "" {
			prompt += " " + mode
		}
		want := "'/bin/sh' -lc " + execx.ShellQuote(inner+" "+execx.ShellQuote(prompt))
		if len(launches) != 1 || launches[0][len(launches[0])-1] != want {
			t.Fatalf("calls %q, status %q, want %q", env.runner.calls, m.Status().Message(), want)
		}
		if got := m.Status().Message(); !strings.HasPrefix(got, agent+" acme/api#7: session started; warning:") {
			t.Fatalf("feedback %q", got)
		}
		if toast := m.toast.confirmation; toast == nil || toast.state != "done" || toast.number != 7 || toast.command != labels[agent]+" review" {
			t.Fatalf("confirmation %+v", toast)
		}
		env.runner.calls = nil
	}
	for _, agent := range agents {
		modes := line.options("review " + agent + " ")
		if !slices.Equal(modes, []string{"full", "quick", "interactive"}) {
			t.Fatalf("%s modes %q", agent, modes)
		}
		for _, mode := range modes {
			env.press(":", "r", "tab", "space")
			env.typeText(agent[:2])
			env.press("tab", "space", mode[:1], "tab")
			if len(env.runner.calls) != 0 || m.topDialog() == nil {
				t.Fatalf("Tab submitted %s %s: %q", agent, mode, env.runner.calls)
			}
			_, submit := m.Update(key("enter"))
			_, run := m.Update(submit())
			if toast := m.toast.confirmation; toast == nil || toast.state != "running" || toast.number != 7 || toast.command != labels[agent]+" review" {
				t.Fatalf("before launch of %s %s: %+v", agent, mode, toast)
			}
			drive(m, run)
			checkLaunch(filepath.Join(root, agent), agent, mode)
		}
	}
	env.press("p")
	checkLaunch("/default/claude", "claude", "")
	previous := m.toast.confirmation
	for _, line := range []string{"review", "review pi", "review pi quick extra", "review other full", "review claude slow", "review cl full", "review pi q"} {
		env.runLine(line)
		if got := m.Status().Message(); got != "usage: :review <claude|pi|codex> <full|quick|interactive>" || len(env.runner.calls) != 0 || m.toast.confirmation != previous {
			t.Fatalf("%s: %q, calls %q, confirmation %+v", line, got, env.runner.calls, m.toast.confirmation)
		}
	}
	m.detail.hasSel = false
	env.runLine("review pi full")
	if got := m.Status().Message(); got != "move the cursor to a PR" {
		t.Fatal(got)
	}
	m.detail.hasSel = true
	detail := m.detail.cache[pr.ID]
	delete(m.detail.cache, pr.ID)
	env.runLine("review pi full")
	if got := m.Status().Message(); got != "the PR detail is not loaded yet" {
		t.Fatal(got)
	}
	m.detail.cache[pr.ID] = detail
	if err := os.Remove(filepath.Join(root, "codex")); err != nil {
		t.Fatal(err)
	}
	env.runLine("review codex quick")
	if got := m.Status().Message(); got != "codex is not available on PATH" || len(env.runner.calls) != 0 {
		t.Fatalf("%q calls %q", got, env.runner.calls)
	}
	dir := filepath.Join(clone, ".worktrees", "argus-pr-7")
	env.runner.stdout[windows] = `{"result":{"windows":[{"open":true,"id":"W1"}]}}`
	env.runner.stdout["agtermctl tree --json --window W1"] = `{"cwd":"` + dir + `"}`
	env.runLine("review pi full")
	if got := m.Status().Message(); got != "pi acme/api#7: a session is open already" || len(env.runner.calls) != 2 {
		t.Fatalf("%q calls %q", got, env.runner.calls)
	}
	base.Worktrees.RepoRoot = t.TempDir()
	env.runLine("review pi quick")
	if got := env.dialogText(); !strings.Contains(got, "No local clone of acme/api.") {
		t.Fatal(got)
	}

	fc := &fakeCommander{}
	custom := newCommandModel(t, []config.Command{customCommand("review", "X")}, fc)
	custom.press(":", "r", "tab")
	if runs, _ := fc.runs(); len(runs) != 0 || !strings.HasPrefix(lastLine(custom.m), ":review█ claude   claude pi codex") {
		t.Fatalf("runs %v, line %q", runs, lastLine(custom.m))
	}
	custom.press("enter")
	custom.runLine("review pi quick")
	if runs, _ := fc.runs(); len(runs) != 1 || runs[0].Name != "review" || custom.m.Status().Message() != "pi launch is not available" {
		t.Fatal(runs, custom.m.Status().Message())
	}
}
