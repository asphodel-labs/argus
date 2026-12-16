package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

var ctrlE = tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl}

// fakeEditor makes the editor a shell script, runs it without a terminal,
// and records the file paths. The script gets the path as $1.
func fakeEditor(t *testing.T, script string) *[]string {
	t.Helper()
	var paths []string
	oldCmd, oldExec := editorCmd, execProcess
	editorCmd = func(path string) *exec.Cmd {
		paths = append(paths, path)
		return exec.Command("sh", "-c", script, "sh", path)
	}
	execProcess = func(c *exec.Cmd, fn tea.ExecCallback) tea.Cmd {
		return func() tea.Msg { return fn(c.Run()) }
	}
	t.Cleanup(func() { editorCmd, execProcess = oldCmd, oldExec })
	return &paths
}

func assertRemoved(t *testing.T, paths []string) {
	t.Helper()
	if len(paths) == 0 {
		t.Fatal("the editor did not run")
	}
	for _, p := range paths {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("temp file %s is not deleted: %v", p, err)
		}
	}
}

func TestEditorTextIsSentExactly(t *testing.T) {
	// The editor sees the dialog text, and saves code with a tab.
	paths := fakeEditor(t, `grep -q '^hi$' "$1" && printf 'func f() {\n\treturn\n}\n' > "$1"`)
	env := newActionModel(t, actionPR())
	env.press("c")
	env.typeText("hi")
	env.send(ctrlE)
	d := env.m.topDialog().(*textDialog)
	if !d.fromEditor || d.err != nil {
		t.Fatalf("after the editor: fromEditor %v err %v", d.fromEditor, d.err)
	}
	assertRemoved(t, *paths)
	got := env.dialogText()
	if !strings.Contains(got, "    return") || !strings.Contains(got, "[ctrl+e] edit again") {
		t.Fatalf("dialog:\n%s", got)
	}
	// The text is read-only.
	env.typeText("x")
	if d.edited != "func f() {\n\treturn\n}\n" {
		t.Fatalf("edited %q", d.edited)
	}
	env.send(ctrlS)
	wantCalls(t, env.gh.Calls(), "AddComment PR_1 func f() {\n\treturn\n}")
}

func TestEditorAgainStartsFromSavedText(t *testing.T) {
	fakeEditor(t, `printf '%s+' "$(cat "$1")" > "$1"`)
	env := newActionModel(t, actionPR())
	env.press("c")
	env.typeText("a")
	env.send(ctrlE)
	env.send(ctrlE)
	if d := env.m.topDialog().(*textDialog); d.edited != "a++" || !d.Unsent() {
		t.Fatalf("edited %q", d.edited)
	}
}

func TestEditorFailureKeepsText(t *testing.T) {
	paths := fakeEditor(t, `echo changed > "$1"; exit 3`)
	env := newActionModel(t, actionPR())
	env.press("c")
	env.typeText("keep")
	env.send(ctrlE)
	d := env.m.topDialog().(*textDialog)
	if d.fromEditor || d.value() != "keep" || !strings.Contains(env.dialogText(), "Error: editor: exit status 3") {
		t.Fatalf("after a failed editor: fromEditor %v text %q\n%s", d.fromEditor, d.value(), env.dialogText())
	}
	assertRemoved(t, *paths)
}

func TestEditorDoesNotStart(t *testing.T) {
	var paths []string
	oldCmd, oldExec := editorCmd, execProcess
	editorCmd = func(path string) *exec.Cmd {
		paths = append(paths, path)
		return exec.Command(filepath.Join(t.TempDir(), "no-editor"), path)
	}
	execProcess = func(c *exec.Cmd, fn tea.ExecCallback) tea.Cmd {
		return func() tea.Msg { return fn(c.Run()) }
	}
	t.Cleanup(func() { editorCmd, execProcess = oldCmd, oldExec })
	env := newActionModel(t, actionPR())
	env.press("c")
	env.typeText("keep")
	env.send(ctrlE)
	if d := env.m.topDialog().(*textDialog); d.fromEditor || d.value() != "keep" || !strings.Contains(env.dialogText(), "Error: editor:") {
		t.Fatalf("dialog:\n%s", env.dialogText())
	}
	assertRemoved(t, paths)
}

func TestEditorWhileSending(t *testing.T) {
	paths := fakeEditor(t, `true`)
	env := newActionModel(t, actionPR())
	env.press("c")
	env.typeText("hi")
	_, send := env.m.Update(ctrlS)
	if _, cmd := env.m.Update(ctrlE); cmd != nil {
		t.Fatal("ctrl+e while sending returned a command")
	}
	drive(env.m, send)
	if len(*paths) != 0 {
		t.Fatal("the editor ran while sending")
	}
}

func TestEditorResultForClosedDialog(t *testing.T) {
	env := newActionModel(t, actionPR())
	d := &textDialog{}
	env.m.Update(editorDoneMsg{dialog: d, text: "late"})
	if d.fromEditor {
		t.Fatal("a closed dialog took the editor result")
	}
}

func TestEditorCommandChoice(t *testing.T) {
	for _, tc := range []struct {
		visual, editor string
		want           []string
	}{
		{"nvim", "vim", []string{"nvim", "/f.md"}},
		{"", "code -w", []string{"code", "-w", "/f.md"}},
		{"  ", "", []string{"vi", "/f.md"}},
	} {
		t.Setenv("VISUAL", tc.visual)
		t.Setenv("EDITOR", tc.editor)
		c := editorCmd("/f.md")
		if got := c.Args; strings.Join(got, " ") != strings.Join(tc.want, " ") {
			t.Errorf("VISUAL %q EDITOR %q: args %q, want %q", tc.visual, tc.editor, got, tc.want)
		}
	}
}
