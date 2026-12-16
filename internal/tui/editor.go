package tui

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// editorDoneMsg carries the text that the editor of a text dialog saved.
type editorDoneMsg struct {
	dialog *textDialog
	text   string
	err    error
}

// editorCmd returns the command that edits the file at path: $VISUAL, then
// $EDITOR, then vi. A variable can have arguments, for example "code -w".
// The editor is not in the execx.Runner list: tea.ExecProcess needs an
// *exec.Cmd and gives it the terminal. Tests replace editorCmd.
var editorCmd = func(path string) *exec.Cmd {
	args := strings.Fields(os.Getenv("VISUAL"))
	if len(args) == 0 {
		args = strings.Fields(os.Getenv("EDITOR"))
	}
	if len(args) == 0 {
		args = []string{"vi"}
	}
	return exec.Command(args[0], append(args[1:], path)...)
}

// execProcess runs a command with the terminal. Tests replace it, because
// tea.ExecProcess needs a running program.
var execProcess = tea.ExecProcess

// openEditor writes text to a temporary file, runs the editor on it, and
// sends an editorDoneMsg with the saved text. The file is deleted after the
// editor exits, also on an error.
func openEditor(d *textDialog, text string) tea.Cmd {
	fail := func(err error) tea.Cmd {
		return func() tea.Msg { return editorDoneMsg{dialog: d, err: err} }
	}
	f, err := os.CreateTemp("", "argus-*.md")
	if err != nil {
		return fail(err)
	}
	path := f.Name()
	_, werr := f.WriteString(text)
	if err := errors.Join(werr, f.Close()); err != nil {
		_ = os.Remove(path)
		return fail(err)
	}
	return execProcess(editorCmd(path), func(err error) tea.Msg {
		defer func() { _ = os.Remove(path) }()
		if err != nil {
			return editorDoneMsg{dialog: d, err: err}
		}
		data, err := os.ReadFile(path)
		return editorDoneMsg{dialog: d, text: string(data), err: err}
	})
}

// handleEditorDone gives the editor result to its dialog. The result is
// dropped if the dialog is closed.
func (m *Model) handleEditorDone(msg editorDoneMsg) {
	box := m.detail.compose != nil && m.detail.compose.d == msg.dialog
	if !box && !slices.Contains(m.dialogs, Dialog(msg.dialog)) {
		return
	}
	msg.dialog.editorDone(msg)
	if box {
		m.detail.showCompose()
	}
}

// editorDone keeps the saved text exactly, with its tabs. On an error the
// text and the mode do not change.
func (d *textDialog) editorDone(msg editorDoneMsg) {
	if msg.err != nil {
		d.err = fmt.Errorf("editor: %w", msg.err)
		return
	}
	d.edited, d.fromEditor, d.err = msg.text, true, nil
}
