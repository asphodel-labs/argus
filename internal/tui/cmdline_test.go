package tui

import (
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/asphodel-labs/argus/internal/model"
)

// openPR returns actionPR with the OPEN state.
func openPR() model.PR {
	pr := actionPR()
	pr.State = "OPEN"
	return pr
}

// draftPR returns openPR as a draft.
func draftPR() model.PR {
	pr := openPR()
	pr.IsDraft = true
	return pr
}

// runLine opens the command line, types text, and presses enter.
func (e *actionEnv) runLine(text string) {
	e.press(":")
	e.typeText(text)
	e.press("enter")
}

// lastLine returns the last line of the model view without styles.
func lastLine(m *Model) string {
	lines := strings.Split(ansi.Strip(m.View().Content), "\n")
	return lines[len(lines)-1]
}

func TestCommandLineBuiltins(t *testing.T) {
	for _, c := range []struct {
		name string
		pr   model.PR
		call string
		msg  string
	}{
		{"draft", openPR(), "ConvertToDraft PR_1", "convert acme/api#7 to draft: done"},
		{"ready", draftPR(), "MarkReady PR_1", "mark acme/api#7 ready: done"},
		{"close", openPR(), "ClosePR PR_1", "close acme/api#7: done"},
	} {
		t.Run(c.name, func(t *testing.T) {
			env := newActionModel(t, c.pr)
			loads := env.det.callCount()
			env.runLine(c.name)
			if calls := env.gh.Calls(); !slices.Equal(calls, []string{c.call}) {
				t.Fatalf("calls %q", calls)
			}
			if msg := env.m.Status().Message(); msg != c.msg {
				t.Fatalf("message %q", msg)
			}
			if env.m.Dialogs() != 0 {
				t.Fatalf("dialogs %d", env.m.Dialogs())
			}
			if env.det.callCount() != loads+1 {
				t.Fatalf("detail loads %d, want %d", env.det.callCount(), loads+1)
			}
		})
	}
}

func TestCommandLineStateChecks(t *testing.T) {
	merged := openPR()
	merged.State = "MERGED"
	for _, c := range []struct {
		name string
		pr   model.PR
		msg  string
	}{
		{"draft", draftPR(), "already a draft"},
		{"ready", openPR(), "already ready"},
		{"close", merged, "the PR is not open"},
	} {
		t.Run(c.name, func(t *testing.T) {
			env := newActionModel(t, c.pr)
			env.runLine(c.name)
			if calls := env.gh.Calls(); len(calls) != 0 {
				t.Fatalf("calls %q", calls)
			}
			if msg := env.m.Status().Message(); msg != c.msg {
				t.Fatalf("message %q", msg)
			}
		})
	}
}

// TestCommandLineReadsLoadedDetail checks that the state checks read the
// refreshed detail and not the summary of the list. The summary stays a
// ready PR until the next poll.
func TestCommandLineReadsLoadedDetail(t *testing.T) {
	env := newActionModel(t, openPR())
	env.det.mu.Lock()
	env.det.prs["PR_1"] = draftPR()
	env.det.mu.Unlock()
	env.runLine("draft")
	if env.m.detail.sel.IsDraft {
		t.Fatal("the summary changed before the next poll")
	}
	env.runLine("ready")
	want := []string{"ConvertToDraft PR_1", "MarkReady PR_1"}
	if calls := env.gh.Calls(); !slices.Equal(calls, want) {
		t.Fatalf("calls %q", calls)
	}
	if msg := env.m.Status().Message(); msg != "mark acme/api#7 ready: done" {
		t.Fatalf("message %q", msg)
	}
}

func TestCommandLineGitHubError(t *testing.T) {
	env := newActionModel(t, openPR())
	env.gh.setErr("ClosePR", errors.New("not permitted\nmore text"))
	env.runLine("close")
	if msg := env.m.Status().Message(); msg != "close acme/api#7 failed: not permitted" {
		t.Fatalf("message %q", msg)
	}
}

func TestCommandLineUnknownName(t *testing.T) {
	env := newActionModel(t, openPR())
	env.runLine("merge now")
	if msg := env.m.Status().Message(); msg != "unknown command: merge now" {
		t.Fatalf("message %q", msg)
	}
	if env.m.Dialogs() != 0 || len(env.gh.Calls()) != 0 {
		t.Fatalf("dialogs %d, calls %q", env.m.Dialogs(), env.gh.Calls())
	}
}

func TestCommandLineCompletion(t *testing.T) {
	env := newActionModel(t, draftPR())
	env.press(":")
	if line := lastLine(env.m); !strings.HasPrefix(line, ":█   draft ready close") {
		t.Fatalf("last line %q", line)
	}
	env.typeText("rea")
	env.press("tab")
	if line := lastLine(env.m); !strings.HasPrefix(line, ":ready█   ready") {
		t.Fatalf("last line %q", line)
	}
	env.press("enter")
	if calls := env.gh.Calls(); !slices.Equal(calls, []string{"MarkReady PR_1"}) {
		t.Fatalf("calls %q", calls)
	}
}

func TestCommandLineCommonPrefix(t *testing.T) {
	c := &commandLine{names: []string{"stack-sync", "stack-push", "close"}}
	c.text = []rune("s")
	c.complete()
	if got := string(c.text); got != "stack-" {
		t.Fatalf("text %q", got)
	}
	c.text = []rune("x")
	c.complete()
	if got := string(c.text); got != "x" {
		t.Fatalf("text %q", got)
	}
}

func TestCommandLineCommonPrefixMultiByte(t *testing.T) {
	c := &commandLine{names: []string{"sync-é", "sync-ê"}}
	c.text = []rune("s")
	c.complete()
	if got := string(c.text); got != "sync-" {
		t.Fatalf("text %q", got)
	}
}

func TestCommandLineDoubleEnter(t *testing.T) {
	env := newActionModel(t, openPR())
	env.press(":")
	env.typeText("close")
	// The second enter arrives before the message of the first enter.
	_, first := env.m.Update(key("enter"))
	_, second := env.m.Update(key("enter"))
	drive(env.m, first)
	drive(env.m, second)
	if calls := env.gh.Calls(); !slices.Equal(calls, []string{"ClosePR PR_1"}) {
		t.Fatalf("calls %q", calls)
	}
	if env.m.Dialogs() != 0 {
		t.Fatalf("dialogs %d", env.m.Dialogs())
	}
}

func TestCommandLineEsc(t *testing.T) {
	env := newActionModel(t, openPR())
	env.press(":")
	env.typeText("close")
	env.press("esc")
	if env.m.Dialogs() != 0 || len(env.gh.Calls()) != 0 {
		t.Fatalf("dialogs %d, calls %q", env.m.Dialogs(), env.gh.Calls())
	}
	if line := lastLine(env.m); strings.HasPrefix(line, ":") {
		t.Fatalf("last line %q", line)
	}
}

func TestCommandLineFromListPane(t *testing.T) {
	env := newActionModel(t, openPR())
	env.press("h")
	if env.m.Focus() != FocusList {
		t.Fatal("focus is not on the list")
	}
	env.runLine("close")
	if calls := env.gh.Calls(); !slices.Equal(calls, []string{"ClosePR PR_1"}) {
		t.Fatalf("calls %q", calls)
	}
}

func TestCommandLineNeedsOpenedPR(t *testing.T) {
	env := &actionEnv{gh: &fakeGitHub{}}
	env.m = mustNew(t, Options{GitHub: env.gh, Styles: testStyles(t), Me: "me", Now: fixedNow})
	env.m.list.setSnapshot(detailSnapshot(openPR()))
	env.runLine("close")
	if msg := env.m.Status().Message(); msg != "move the cursor to a PR" {
		t.Fatalf("message %q", msg)
	}
	if len(env.gh.Calls()) != 0 {
		t.Fatalf("calls %q", env.gh.Calls())
	}
}

func TestCommandLineNeedsLoadedDetail(t *testing.T) {
	env := newActionModel(t, openPR())
	delete(env.m.detail.cache, "PR_1")
	env.runLine("draft")
	if msg := env.m.Status().Message(); msg != "the PR detail is not loaded yet" {
		t.Fatalf("message %q", msg)
	}
	if len(env.gh.Calls()) != 0 {
		t.Fatalf("calls %q", env.gh.Calls())
	}
}

func TestCommandLineQuit(t *testing.T) {
	m := mustNew(t, Options{GitHub: &fakeGitHub{}, Styles: testStyles(t), Me: "me", Now: fixedNow})
	m.list.setSnapshot(detailSnapshot(openPR()))
	// step sends msg and every message of the returned commands, and
	// reports if one of them is the quit message.
	var step func(msg tea.Msg) bool
	step = func(msg tea.Msg) bool {
		if _, ok := msg.(tea.QuitMsg); ok {
			return true
		}
		_, cmd := m.Update(msg)
		return cmd != nil && step(cmd())
	}
	for _, k := range []string{":", "q"} {
		if step(key(k)) {
			t.Fatalf("%q quit", k)
		}
	}
	if !step(key("enter")) {
		t.Fatal(":q did not quit")
	}
	if m.Dialogs() != 0 {
		t.Fatalf("dialogs %d, want 0", m.Dialogs())
	}
}

func blockedPR() model.PR {
	pr := openPR()
	pr.MergeStateStatus = "BLOCKED"
	return pr
}

func TestForceMergeDialog(t *testing.T) {
	env := newActionModel(t, blockedPR())
	env.runLine("merge force")
	text := strings.Join(strings.Fields(env.dialogText()), " ")
	for _, want := range []string{
		"Force merge acme/api#7",
		"Override: argus merges without the branch protection requirements. GitHub allows it only if you can bypass them.",
		"[y/enter] force merge",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("dialog lacks %q:\n%s", want, text)
		}
	}
	env.press("y")
	if calls := env.gh.Calls(); !slices.Equal(calls, []string{"Merge PR_1 MERGE abc123"}) {
		t.Fatalf("calls %q", calls)
	}
	if msg := env.m.Status().Message(); !strings.Contains(msg, "force merge acme/api#7: done") {
		t.Fatalf("message %q", msg)
	}
	if got, _ := env.mem.MergeMethod("acme/api"); got != model.MergeMethodMerge {
		t.Fatalf("stored method %q", got)
	}
}

func TestForceMergePendingChecksNoAuto(t *testing.T) {
	pr := blockedPR()
	pr.Rollup = model.CheckPending
	env := newActionModel(t, pr)
	env.runLine("merge force")
	env.press("y")
	if calls := env.gh.Calls(); !slices.Equal(calls, []string{"Merge PR_1 MERGE abc123"}) {
		t.Fatalf("calls %q", calls)
	}
}

func TestForceMergeNeedsLoadedDetail(t *testing.T) {
	env := newActionModel(t, blockedPR())
	delete(env.m.detail.cache, "PR_1")
	env.runLine("merge force")
	if msg := env.m.Status().Message(); msg != "the PR detail is not loaded yet" {
		t.Fatalf("message %q", msg)
	}
	if env.m.Dialogs() != 0 {
		t.Fatalf("dialogs %d", env.m.Dialogs())
	}
}

func TestForceMergeErrorKeepsDialog(t *testing.T) {
	env := newActionModel(t, blockedPR())
	env.gh.setErr("Merge", errors.New("not allowed to bypass"))
	env.runLine("merge force")
	env.press("y")
	if env.m.Dialogs() != 1 || !strings.Contains(env.dialogText(), "Error: not allowed to bypass") {
		t.Fatalf("dialog after error:\n%s", env.dialogText())
	}
}

func TestCommandLineCompletesMergeForce(t *testing.T) {
	env := newActionModel(t, blockedPR())
	env.press(":")
	env.typeText("mer")
	env.press("tab")
	if line := lastLine(env.m); !strings.HasPrefix(line, ":merge force█") {
		t.Fatalf("last line %q", line)
	}
}

func TestCommandLineHistory(t *testing.T) {
	checkKey := func(t *testing.T, e *actionEnv, key, want string) {
		t.Helper()
		e.press(key)
		if got := string(e.m.topDialog().(*commandLine).text); got != want {
			t.Fatalf("after %s got %q, want %q", key, got, want)
		}
	}
	t.Run("ignored submissions", func(t *testing.T) {
		e := newActionModel(t, openPR())
		e.runLine("")
		e.runLine("   ")
		e.press(":")
		e.typeText("cancel")
		e.press("esc")
		e.press(":")
		e.typeText("stale")
		_, pending := e.m.Update(key("enter"))
		e.press("esc")
		e.press(":")
		drive(e.m, pending)
		if len(e.m.commandHistory) != 0 {
			t.Fatal(e.m.commandHistory)
		}
	})
	t.Run("browse and restore draft", func(t *testing.T) {
		e := newActionModel(t, openPR())
		e.runLine("  review claude invalid  ")
		e.runLine("review claude invalid")
		e.runLine("unknown")
		e.runLine("review claude invalid")
		if !slices.Equal(e.m.commandHistory, []string{"review claude invalid", "unknown", "review claude invalid"}) {
			t.Fatal(e.m.commandHistory)
		}
		e.press(":")
		const draft = "  café  "
		e.typeText(draft)
		checkKey(t, e, "down", draft)
		for _, want := range []string{"review claude invalid", "unknown", "review claude invalid", "review claude invalid"} {
			checkKey(t, e, "up", want)
		}
		for _, want := range []string{"unknown", "review claude invalid", draft, draft} {
			checkKey(t, e, "down", want)
		}
		fresh := newActionModel(t, openPR())
		fresh.press(":")
		fresh.typeText("x")
		checkKey(t, fresh, "up", "x")
		checkKey(t, fresh, "down", "x")
	})
	t.Run("edit before dispatch", func(t *testing.T) {
		e := newActionModel(t, openPR())
		e.runLine("clx")
		e.press(":")
		checkKey(t, e, "up", "clx")
		checkKey(t, e, "backspace", "cl")
		e.typeText("o")
		checkKey(t, e, "tab", "close")
		if calls := e.gh.Calls(); len(calls) != 0 {
			t.Fatal(calls)
		}
		e.press("enter")
		if calls := e.gh.Calls(); !slices.Equal(calls, []string{"ClosePR PR_1"}) {
			t.Fatal(calls)
		}
		e.press(":")
		checkKey(t, e, "up", "close")
		checkKey(t, e, "up", "clx")
	})
}
