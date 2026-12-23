package tui

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/asphodel-labs/argus/internal/gh"
	"github.com/asphodel-labs/argus/internal/model"
)

// actionDialog is a dialog that sends a GitHub action. The dialog stays
// open while the action runs. On an error the root model calls failed, and
// the dialog keeps its input.
type actionDialog interface {
	Dialog
	failed(err error)
}

// paster is a dialog that takes pasted text.
type paster interface {
	paste(text string)
}

// errEmptyText is the error of a text dialog that needs text.
var errEmptyText = errors.New("type a text first")

// textLines is the maximum number of text lines that a text dialog shows.
const textLines = 10

// textDialog is a dialog with a text input: approve, comment, and reply.
// enter adds a new line, ctrl+s or cmd+enter sends, ctrl+e opens the text in the
// editor, and esc cancels. After the editor, the dialog shows the saved
// text read-only, so the text keeps its tabs: the input changes a tab to
// spaces. esc does not close
// the dialog while the text is sent: a cancel cannot stop the send, and a
// closed dialog hides its result.
type textDialog struct {
	title string
	// optional is true if the dialog can send an empty text.
	optional bool
	// ta is the text input. input creates it on the first use, so a
	// dialog literal works.
	ta    textarea.Model
	ready bool
	// edited is the text that the editor saved. fromEditor is true after
	// the first editor run.
	edited     string
	fromEditor bool
	sending    bool
	err        error
	// note returns a warning under the title, or "". It can be nil.
	note func() string
	// submit starts the action with the trimmed text.
	submit func(d *textDialog, text string) tea.Cmd
	// cancel returns a command for esc, or is nil.
	cancel func() tea.Cmd
}

func isSubmitKey(msg tea.KeyPressMsg) bool {
	return msg.String() == "ctrl+s" || (msg.Code == tea.KeyEnter && msg.Mod == tea.ModSuper)
}

func (d *textDialog) Update(msg tea.KeyPressMsg) (Dialog, tea.Cmd, bool) {
	s := msg.String()
	if d.sending {
		// ctrl+c goes to the root model, which asks before it quits.
		return d, nil, s != "ctrl+c"
	}
	if s == "esc" && d.cancel != nil {
		return d, tea.Batch(CloseDialog(), d.cancel()), true
	}
	if s == "esc" || s == "ctrl+c" {
		return d, nil, false
	}
	switch {
	case isSubmitKey(msg):
		text := strings.TrimSpace(d.current())
		if text == "" && !d.optional {
			d.err = errEmptyText
			return d, nil, true
		}
		d.sending, d.err = true, nil
		return d, d.submit(d, text), true
	case s == "ctrl+e":
		return d, openEditor(d, d.current()), true
	}
	if d.fromEditor {
		return d, nil, true
	}
	ta, cmd := d.input().Update(msg)
	d.ta = ta
	return d, cmd, true
}

// input returns the text input. It creates the input on the first call:
// no line numbers, no prompt, no colors, a static cursor, and a height
// that grows with the text up to textLines.
func (d *textDialog) input() *textarea.Model {
	if d.ready {
		return &d.ta
	}
	d.ta, d.ready = textarea.New(), true
	d.ta.ShowLineNumbers = false
	d.ta.Prompt = ""
	d.ta.DynamicHeight = true
	d.ta.MinHeight = 1
	d.ta.MaxHeight = textLines
	// Without MaxContentHeight, the textarea blocks a new line at
	// MaxHeight lines. 10000 is the line limit of the textarea.
	d.ta.MaxContentHeight = 10000
	d.ta.SetStyles(textarea.Styles{})
	d.ta.Focus()
	return &d.ta
}

// value returns the text of the input.
func (d *textDialog) value() string { return d.input().Value() }

// current returns the text to submit: the editor text after the
// editor, else the input text.
func (d *textDialog) current() string {
	if d.fromEditor {
		return d.edited
	}
	return d.value()
}

// setText replaces the text and puts the cursor at the end.
func (d *textDialog) setText(text string) { d.input().SetValue(text) }

// paste inserts the text at the cursor. The input changes a tab to spaces.
func (d *textDialog) paste(text string) {
	if !d.sending && !d.fromEditor {
		d.input().InsertString(strings.ReplaceAll(text, "\r", ""))
	}
}

func (d *textDialog) failed(err error) { d.sending, d.err = false, err }

func (d *textDialog) Unsent() bool { return strings.TrimSpace(d.current()) != "" }

// editedView returns the first textLines lines of the editor text, wrapped
// to the width, and a count of the other lines. A tab shows as 4 spaces.
func editedView(text string, width int) []string {
	text = strings.ReplaceAll(strings.TrimRight(text, "\n"), "\t", "    ")
	lines := strings.Split(ansi.Wrap(text, width, ""), "\n")
	if n := len(lines) - textLines; n > 0 {
		lines = append(lines[:textLines], fmt.Sprintf("… %d more lines", n))
	}
	return lines
}

func (d *textDialog) View(width int) string {
	width = max(width, 10)
	lines := []string{ansi.Truncate(d.title, width, "…")}
	if d.note != nil {
		if note := d.note(); note != "" {
			lines = append(lines, ansi.Wrap(note, width, ""))
		}
	}
	lines = append(lines, "")
	lines = append(lines, d.text(width)...)
	lines = append(lines, "")
	lines = append(lines, d.footer(width)...)
	return strings.Join(lines, "\n")
}

// text returns the lines of the input, or of the editor text after the
// editor.
func (d *textDialog) text(width int) []string {
	if d.fromEditor {
		return editedView(d.edited, width)
	}
	ta := d.input()
	ta.SetWidth(width)
	return strings.Split(ta.View(), "\n")
}

// footer returns the error line, if any, and the key help line.
func (d *textDialog) footer(width int) []string {
	var lines []string
	if d.err != nil {
		lines = append(lines, ansi.Wrap("Error: "+firstLine(d.err.Error()), width, ""))
	}
	switch {
	case d.sending:
		lines = append(lines, "Sending…")
	case d.fromEditor:
		lines = append(lines, "[ctrl+s] or [cmd+enter] send  [ctrl+e] edit again  [esc] cancel")
	case d.optional:
		lines = append(lines, "[ctrl+s] or [cmd+enter] send (text is optional)  [ctrl+e] editor  [esc] cancel")
	default:
		lines = append(lines, "[ctrl+s] or [cmd+enter] send  [enter] new line  [ctrl+e] editor  [esc] cancel")
	}
	return lines
}

// mergeLabel returns the words of a merge method.
func mergeLabel(m model.MergeMethod) string {
	switch m {
	case model.MergeMethodMerge:
		return "merge commit"
	case model.MergeMethodSquash:
		return "squash and merge"
	case model.MergeMethodRebase:
		return "rebase and merge"
	default:
		return strings.ToLower(string(m))
	}
}

// mergePlan returns why GitHub cannot merge the PR now, or an empty
// reason. auto is true when branch protection blocks the merge and the
// checks are pending: the dialog then enables auto-merge. GitHub refuses
// auto-merge on a PR that it can merge now, so a PR with pending checks
// that are not required gets a direct merge.
// updateKey is the key of update_branch for the text of a branch that is
// behind. In force mode, the BLOCKED and BEHIND states give no reason, and
// auto is false: GitHub allows the merge only if the user can bypass the
// branch protection.
func mergePlan(pr model.PR, updateKey string, force bool) (blocked string, auto bool) {
	pending := pr.Rollup == model.CheckPending || pr.Rollup == model.CheckExpected
	switch {
	case pr.State == "CLOSED" || pr.State == "MERGED":
		return "the PR is not open", false
	case pr.IsDraft:
		return "the PR is a draft", false
	case pr.Mergeable == model.MergeableConflicting || pr.MergeStateStatus == "DIRTY":
		return "the PR has merge conflicts", false
	case len(pr.MergeMethods) == 0:
		return "the repository allows no merge method", false
	case force && (pr.MergeStateStatus == "BLOCKED" || pr.MergeStateStatus == "BEHIND"):
		return "", false
	case pr.MergeStateStatus == "BLOCKED" && pending:
		return "", true
	case pr.MergeStateStatus == "BLOCKED":
		return "branch protection blocks the merge: a required review or check is missing", false
	case pr.MergeStateStatus == "BEHIND":
		return "the head branch is behind the base branch; press " + updateKey + " to update it", false
	case pr.Mergeable == model.MergeableUnknown || pr.MergeStateStatus == "UNKNOWN" || pr.MergeStateStatus == "":
		return "GitHub has not computed the merge state yet; refresh and try again", false
	}
	return "", false
}

// mergeDialog is the dialog of the M key. It shows the allowed methods, or
// the reason that blocks the merge.
type mergeDialog struct {
	pr      model.PR
	methods []model.MergeMethod
	cursor  int
	auto    bool
	force   bool
	blocked string
	sending bool
	err     error
	// confirm starts the merge or the auto-merge with method.
	confirm func(d *mergeDialog, method model.MergeMethod) tea.Cmd
}

// newMergeDialog returns the merge dialog for the detail of pr. last is
// the last merge method for the repository, or empty.
func newMergeDialog(pr model.PR, last model.MergeMethod, updateKey string, force bool) *mergeDialog {
	d := &mergeDialog{pr: pr, methods: pr.MergeMethods, force: force}
	d.blocked, d.auto = mergePlan(pr, updateKey, force)
	if i := slices.Index(d.methods, last); i >= 0 {
		d.cursor = i
	}
	return d
}

func (d *mergeDialog) Update(msg tea.KeyPressMsg) (Dialog, tea.Cmd, bool) {
	if d.sending {
		return d, nil, msg.String() != "esc" && msg.String() != "ctrl+c"
	}
	if d.blocked != "" {
		return d, nil, false
	}
	switch msg.String() {
	case "j", "down", "tab":
		d.cursor = min(d.cursor+1, len(d.methods)-1)
	case "k", "up", "shift+tab":
		d.cursor = max(d.cursor-1, 0)
	case "y", "enter":
		d.sending, d.err = true, nil
		return d, d.confirm(d, d.methods[d.cursor]), true
	default:
		return d, nil, false
	}
	return d, nil, true
}

func (d *mergeDialog) failed(err error) { d.sending, d.err = false, err }

func (d *mergeDialog) Unsent() bool { return false }

func (d *mergeDialog) View(width int) string {
	width = max(width, 10)
	verbTitle := "Merge"
	if d.force {
		verbTitle = "Force merge"
	}
	title := fmt.Sprintf("%s %s#%d: %s", verbTitle, d.pr.Repo.FullName(), d.pr.Number, d.pr.Title)
	lines := []string{ansi.Truncate(title, width, "…"), ""}
	if d.blocked != "" {
		lines = append(lines, ansi.Wrap("Blocked: "+d.blocked, width, ""), "", "[esc] close")
		return strings.Join(lines, "\n")
	}
	if d.force {
		lines = append(lines, ansi.Wrap("Override: argus merges without the branch protection requirements. GitHub allows it only if you can bypass them.", width, ""), "")
	}
	if d.auto {
		lines = append(lines, ansi.Wrap("Checks are pending. argus enables auto-merge: GitHub merges when the checks pass.", width, ""), "")
	}
	for i, m := range d.methods {
		marker := "  "
		if i == d.cursor {
			marker = "› "
		}
		lines = append(lines, marker+mergeLabel(m))
	}
	lines = append(lines, "")
	if d.err != nil {
		lines = append(lines, ansi.Wrap("Error: "+firstLine(d.err.Error()), width, ""))
	}
	verb := "merge"
	if d.auto {
		verb = "enable auto-merge"
	}
	if d.force {
		verb = "force merge"
	}
	if d.sending {
		lines = append(lines, "Sending…")
	} else {
		lines = append(lines, "[j/k] method  [y/enter] "+verb+"  [esc] cancel")
	}
	return strings.Join(lines, "\n")
}

// updateMethods are the branch update methods in dialog order.
var updateMethods = []gh.UpdateMethod{gh.UpdateMerge, gh.UpdateRebase}

// updateLabel returns the words of a branch update method.
func updateLabel(m gh.UpdateMethod) string {
	if m == gh.UpdateRebase {
		return "rebase on the base branch"
	}
	return "merge the base branch"
}

// updateDialog is the dialog of the U key. It shows the update methods, or
// the reason that blocks the update. It does not check the merge state:
// GitHub returns an error if the branch is up to date, and the dialog
// shows it.
type updateDialog struct {
	pr      model.PR
	cursor  int
	blocked string
	sending bool
	err     error
	// confirm starts the update with method.
	confirm func(d *updateDialog, method gh.UpdateMethod) tea.Cmd
}

// newUpdateDialog returns the update dialog for the detail of pr.
func newUpdateDialog(pr model.PR) *updateDialog {
	d := &updateDialog{pr: pr}
	if pr.State == "CLOSED" || pr.State == "MERGED" {
		d.blocked = "the PR is not open"
	}
	return d
}

func (d *updateDialog) Update(msg tea.KeyPressMsg) (Dialog, tea.Cmd, bool) {
	if d.sending {
		return d, nil, msg.String() != "esc" && msg.String() != "ctrl+c"
	}
	if d.blocked != "" {
		return d, nil, false
	}
	switch msg.String() {
	case "j", "down", "tab":
		d.cursor = min(d.cursor+1, len(updateMethods)-1)
	case "k", "up", "shift+tab":
		d.cursor = max(d.cursor-1, 0)
	case "y", "enter":
		d.sending, d.err = true, nil
		return d, d.confirm(d, updateMethods[d.cursor]), true
	default:
		return d, nil, false
	}
	return d, nil, true
}

func (d *updateDialog) failed(err error) { d.sending, d.err = false, err }

func (d *updateDialog) Unsent() bool { return false }

func (d *updateDialog) View(width int) string {
	width = max(width, 10)
	title := fmt.Sprintf("Update branch %s#%d: %s", d.pr.Repo.FullName(), d.pr.Number, d.pr.Title)
	lines := []string{ansi.Truncate(title, width, "…"), ""}
	if d.blocked != "" {
		lines = append(lines, ansi.Wrap("Blocked: "+d.blocked, width, ""), "", "[esc] close")
		return strings.Join(lines, "\n")
	}
	for i, m := range updateMethods {
		marker := "  "
		if i == d.cursor {
			marker = "› "
		}
		lines = append(lines, marker+updateLabel(m))
	}
	lines = append(lines, "")
	if d.err != nil {
		lines = append(lines, ansi.Wrap("Error: "+firstLine(d.err.Error()), width, ""))
	}
	if d.sending {
		lines = append(lines, "Sending…")
	} else {
		lines = append(lines, "[j/k] method  [y/enter] update  [esc] cancel")
	}
	return strings.Join(lines, "\n")
}

// reactionContents are the GitHub ReactionContent values in picker order.
var reactionContents = []string{"THUMBS_UP", "THUMBS_DOWN", "LAUGH", "HOORAY", "CONFUSED", "HEART", "ROCKET", "EYES"}

// reactionPicker is the dialog of the + key.
type reactionPicker struct {
	target  string
	cursor  int
	sending bool
	err     error
	// pick starts the reaction with content.
	pick func(d *reactionPicker, content string) tea.Cmd
}

func (d *reactionPicker) Update(msg tea.KeyPressMsg) (Dialog, tea.Cmd, bool) {
	s := msg.String()
	if d.sending {
		return d, nil, s != "esc" && s != "ctrl+c"
	}
	switch s {
	case "j", "down", "l", "right":
		d.cursor = min(d.cursor+1, len(reactionContents)-1)
	case "k", "up", "h", "left":
		d.cursor = max(d.cursor-1, 0)
	case "enter":
		d.sending, d.err = true, nil
		return d, d.pick(d, reactionContents[d.cursor]), true
	default:
		if len(s) == 1 && s[0] >= '1' && int(s[0]-'0') <= len(reactionContents) {
			d.cursor = int(s[0] - '1')
			d.sending, d.err = true, nil
			return d, d.pick(d, reactionContents[d.cursor]), true
		}
		return d, nil, false
	}
	return d, nil, true
}

func (d *reactionPicker) failed(err error) { d.sending, d.err = false, err }

func (d *reactionPicker) Unsent() bool { return false }

func (d *reactionPicker) View(width int) string {
	width = max(width, 10)
	lines := []string{ansi.Truncate("React to "+d.target, width, "…"), ""}
	for i, c := range reactionContents {
		marker := "  "
		if i == d.cursor {
			marker = "› "
		}
		lines = append(lines, fmt.Sprintf("%s%d %s %s", marker, i+1, reactionEmoji(c), strings.ToLower(c)))
	}
	lines = append(lines, "")
	if d.err != nil {
		lines = append(lines, ansi.Wrap("Error: "+firstLine(d.err.Error()), width, ""))
	}
	if d.sending {
		lines = append(lines, "Sending…")
	} else {
		lines = append(lines, "[j/k] move  [enter/1-8] react  [esc] cancel")
	}
	return strings.Join(lines, "\n")
}
