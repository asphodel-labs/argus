package tui

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/asphodel-labs/argus/internal/config"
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
	t.Run("example", func(t *testing.T) {
		env := newActionModel(t, openPR())
		env.press(":", "r", "tab", "space", "c", "l", "tab", "space", "q", "tab")
		if got := lastLine(env.m); !strings.HasPrefix(got, ":review claude quick█   quick") {
			t.Fatal(got)
		}
		if len(env.m.commandHistory) != 0 || len(env.runner.calls) != 0 || len(env.gh.Calls()) != 0 {
			t.Fatal("Tab ran a command")
		}
	})

	t.Run("matches and dim preview", func(t *testing.T) {
		c := (&Model{}).newCommandLine()
		for _, tc := range []struct{ input, suffix, list string }{
			{"", "draft", "draft ready close merge q queue review"},
			{"r", "eview", "ready review"},
			{"re", "view", "ready review"},
			{"rea", "dy", "ready"},
			{"q", "", "q queue"},
			{"qu", "eue", "queue"},
			{"merge", " force", "force"},
			{"merge f", "orce", "force"},
			{"review", " claude", "claude pi codex"},
			{"review ", "claude", "claude pi codex"},
			{"review c", "laude", "claude codex"},
			{"review cl", "aude", "claude"},
			{"review pi", " full", "full quick interactive"},
			{"review pi ", "full", "full quick interactive"},
			{"review codex i", "nteractive", "interactive"},
		} {
			c.text = []rune(tc.input)
			want := ":" + tc.input + "█"
			if tc.suffix != "" {
				want += lipgloss.NewStyle().Faint(true).Render(tc.suffix)
			}
			want += "   " + tc.list
			if got := c.View(120); got != want || string(c.text) != tc.input {
				t.Errorf("input %q: view %q, want %q, text %q", tc.input, got, want, c.text)
			}
		}
	})

	// Drive the dialog directly so even a deferred command from Tab fails.
	press := func(t *testing.T, c *commandLine, k, want string) {
		t.Helper()
		d, cmd, handled := c.Update(key(k))
		if !handled || d != c || cmd != nil || string(c.text) != want {
			t.Fatalf("after %s: text %q, want %q, handled %v, command %v", k, c.text, want, handled, cmd != nil)
		}
	}
	t.Run("cycle and wrap", func(t *testing.T) {
		for _, tc := range []struct {
			input string
			want  []string
		}{
			{"r", []string{"review", "ready", "review"}},
			{"re", []string{"review", "ready", "review"}},
			{"q", []string{"q", "queue", "q"}},
			{"qu", []string{"queue", "queue"}},
			{"mer", []string{"merge", "merge"}},
			{"merge ", []string{"merge force", "merge force"}},
			{"review ", []string{"review claude", "review pi", "review codex", "review claude"}},
			{"review c", []string{"review claude", "review codex", "review claude"}},
			{"review pi ", []string{"review pi full", "review pi quick", "review pi interactive", "review pi full"}},
		} {
			c := (&Model{}).newCommandLine()
			c.text = []rune(tc.input)
			for _, want := range tc.want {
				press(t, c, "tab", want)
			}
		}
	})
	t.Run("editing starts a new cycle", func(t *testing.T) {
		c := (&Model{}).newCommandLine()
		press(t, c, "r", "r")
		press(t, c, "tab", "review")
		press(t, c, "backspace", "revie")
		press(t, c, "tab", "review")
		press(t, c, "space", "review ")
		press(t, c, "tab", "review claude")
		press(t, c, "x", "review claudex")
		press(t, c, "tab", "review claudex")
	})
	t.Run("no match", func(t *testing.T) {
		for _, input := range []string{"xyz", "re ", "review z", "review unknown ", "review pi x", "review pi full ", "merge x", "q "} {
			c := (&Model{}).newCommandLine()
			c.text = []rune(input)
			if got := c.View(80); got != ":"+input+"█" {
				t.Errorf("unexpected suggestion %q", got)
			}
			press(t, c, "tab", input)
		}
	})
	t.Run("configured commands", func(t *testing.T) {
		fc := &fakeCommander{}
		env := newCommandModel(t, []config.Command{
			customCommand("stack-sync", ""), customCommand("stack-push", ""),
			customCommand("stack", ""), customCommand("merge", ""), customCommand("review", ""),
		}, fc)
		env.press(":")
		c := env.m.topDialog().(*commandLine)
		if got := strings.Join(c.names, " "); got != "draft ready close merge q queue stack-sync stack-push stack review" {
			t.Fatal(got)
		}
		env.typeText("st")
		press(t, c, "tab", "stack-sync")
		press(t, c, "tab", "stack-push")
		press(t, c, "tab", "stack")
		press(t, c, "tab", "stack-sync")
		if runs, _ := fc.runs(); len(runs) != 0 {
			t.Fatal(runs)
		}
		env.press("esc", ":")
		env.typeText("stack")
		env.press("tab", "enter")
		env.press(":", "m", "tab", "enter")
		if runs, _ := fc.runs(); len(runs) != 2 || runs[0].Name != "stack" || runs[1].Name != "merge" {
			t.Fatal(runs)
		}
	})
	t.Run("multibyte and width", func(t *testing.T) {
		c := &commandLine{names: []string{"同步-é", "同步-ê"}}
		press(t, c, "同", "同")
		for width := 0; width < 24; width++ {
			if got := c.View(width); !utf8.ValidString(got) || ansi.StringWidth(got) > width {
				t.Fatalf("width %d: %q", width, got)
			}
		}
		press(t, c, "tab", "同步-é")
		press(t, c, "tab", "同步-ê")
		press(t, c, "backspace", "同步-")
		press(t, c, "tab", "同步-é")
	})
	t.Run("ready runs on Enter", func(t *testing.T) {
		env := newActionModel(t, draftPR())
		env.press(":", "r", "e", "a", "tab")
		if line := lastLine(env.m); !strings.HasPrefix(line, ":ready█   ready") || len(env.gh.Calls()) != 0 {
			t.Fatalf("last line %q, calls %q", line, env.gh.Calls())
		}
		env.press("enter")
		if calls := env.gh.Calls(); !slices.Equal(calls, []string{"MarkReady PR_1"}) {
			t.Fatalf("calls %q", calls)
		}
	})
	t.Run("README", func(t *testing.T) {
		data, err := os.ReadFile("../../README.md")
		if err != nil {
			t.Fatal(err)
		}
		_, section, ok := strings.Cut(string(data), "## Command line\n")
		section, _, _ = strings.Cut(section, "\n## ")
		for _, want := range []string{
			"`:r<Tab> cl<Tab> q<Tab>` gives `:review claude quick`",
			"complete one word without adding a space", "Type the spaces yourself",
			"Press `Tab` again to cycle", "`Enter` runs only the text you typed or accepted",
		} {
			if !ok || !strings.Contains(section, want) {
				t.Errorf("missing command line instruction %q", want)
			}
		}
		if strings.Contains(strings.ToLower(section), "common prefix") {
			t.Error("obsolete completion instructions")
		}
	})
}

func TestCommandLinePasteResetsCompletion(t *testing.T) {
	for _, tc := range []struct{ prefix, paste, preview, want string }{
		{"r", " claude q", ":review claude q█uick   quick", "review claude quick"},
		{"rev", " pi quick", ":review pi quick█   quick", "review pi quick"},
		{"r", " pi x", ":review pi x█", "review pi x"},
	} {
		t.Run(tc.paste, func(t *testing.T) {
			env := newActionModel(t, draftPR())
			env.press(":")
			env.typeText(tc.prefix)
			env.press("tab")
			env.m.Update(tea.PasteMsg{Content: tc.paste})
			c := env.m.topDialog().(*commandLine)
			if got := ansi.Strip(c.View(80)); got != tc.preview {
				t.Fatalf("after paste: got %q, want %q", got, tc.preview)
			}
			env.press("tab")
			if got := string(c.text); got != tc.want {
				t.Fatalf("after Tab: got %q, want %q", got, tc.want)
			}
		})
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
	if line := lastLine(env.m); !strings.HasPrefix(line, ":merge█ force   force") {
		t.Fatalf("last line %q", line)
	}
	env.press("space", "f", "tab")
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
	t.Run("Enter excludes previews", func(t *testing.T) {
		e := newActionModel(t, openPR())
		e.runLine("cl")
		if got := e.m.Status().Message(); got != "unknown command: cl" || len(e.gh.Calls()) != 0 {
			t.Fatalf("status %q, calls %q", got, e.gh.Calls())
		}
		e.press(":", "r", "tab", "space", "c", "l", "tab", "enter")
		if got := e.m.Status().Message(); !strings.HasPrefix(got, "usage: :review") {
			t.Fatal(got)
		}
		e.press(":", "r", "tab", "space", "c", "l", "tab", "space", "q", "tab", "enter")
		if got := e.m.commandHistory; !slices.Equal(got, []string{"cl", "review claude", "review claude quick"}) {
			t.Fatal(got)
		}
	})
	t.Run("navigation resets cycling and keeps previews out of text", func(t *testing.T) {
		e := newActionModel(t, openPR())
		e.runLine("review c")
		e.press(":", "r")
		checkKey(t, e, "tab", "review")
		checkKey(t, e, "up", "review c")
		checkKey(t, e, "tab", "review claude")
		checkKey(t, e, "tab", "review codex")
		checkKey(t, e, "down", "review")
		checkKey(t, e, "tab", "review")
		checkKey(t, e, "up", "review c")
		checkKey(t, e, "down", "review")
	})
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
