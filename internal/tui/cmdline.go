package tui

import (
	"context"
	"slices"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/asphodel-labs/argus/internal/config"
	"github.com/asphodel-labs/argus/internal/model"
)

// Commander runs a custom command of the config on a PR detail.
// commands.Runner implements it. Run returns a *review.MissingClone error
// if the PR repository has no local clone.
type Commander interface {
	Run(ctx context.Context, cmd config.Command, pr model.PR) (string, error)
}

// lineCommand is one command of the command line: the name after ":" and
// the function that runs it.
type lineCommand struct {
	name string
	run  func(m *Model) tea.Cmd
}

// lineCommands returns the commands of the command line, in the order of
// the completion.
func (m *Model) lineCommands() []lineCommand {
	out := []lineCommand{
		{name: "draft", run: (*Model).convertToDraft},
		{name: "ready", run: (*Model).markReady},
		{name: "close", run: (*Model).closePR},
		{name: "merge force", run: (*Model).forceMerge},
		{name: "q", run: (*Model).requestQuit},
		{name: "queue", run: (*Model).openQueue},
	}
	for _, c := range m.commands {
		out = append(out, lineCommand{name: c.Name, run: func(m *Model) tea.Cmd { return m.runCustom(c, false) }})
	}
	return out
}

// commandLineMsg tells that the user sent a command name from the command
// line d.
type commandLineMsg struct {
	d    *commandLine
	name string
}

// commandLine is the dialog of the ":" key. It shows one text line in
// place of the status bar. tab completes one word, enter runs the
// command, and esc closes the line.
type commandLine struct {
	names []string
	text  []rune
	cycle *wordCompletion

	history []string
	pos     int // len(history) is the current input
	draft   []rune
}

// newCommandLine returns the command line with the command names of the
// model.
func (m *Model) newCommandLine() *commandLine {
	var names []string
	for _, c := range m.lineCommands() {
		name, _, _ := strings.Cut(c.name, " ")
		// A custom :merge can coexist with :merge force.
		if name != "merge" || !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	if !slices.Contains(names, "review") {
		names = append(names, "review")
	}
	return &commandLine{names: names, history: m.commandHistory, pos: len(m.commandHistory)}
}

// Update handles every key but esc and ctrl+c, so that each letter types
// into the line.
func (c *commandLine) Update(msg tea.KeyPressMsg) (Dialog, tea.Cmd, bool) {
	key := msg.String()
	if key != "tab" {
		c.cycle = nil
	}
	switch key {
	case "esc", "ctrl+c":
		return c, nil, false
	case "enter":
		name := strings.TrimSpace(string(c.text))
		return c, func() tea.Msg { return commandLineMsg{d: c, name: name} }, true
	case "up":
		if c.pos > 0 {
			if c.pos == len(c.history) {
				c.draft = c.text
			}
			c.pos--
			c.text = []rune(c.history[c.pos])
		}
	case "down":
		if c.pos < len(c.history) {
			c.pos++
			if c.pos == len(c.history) {
				c.text = c.draft
			} else {
				c.text = []rune(c.history[c.pos])
			}
		}
	case "tab":
		c.complete()
	case "backspace":
		if n := len(c.text); n > 0 {
			c.text = c.text[:n-1]
		}
	default:
		c.text = append(c.text, []rune(msg.Text)...)
	}
	return c, nil, true
}

// options returns the choices after the preceding words.
func (c *commandLine) options(before string) []string {
	words := strings.Fields(before)
	switch {
	case len(words) == 0:
		return c.names
	case len(words) == 1 && words[0] == "review":
		return reviewAgents
	case len(words) == 2 && words[0] == "review" && slices.Contains(reviewAgents, words[1]):
		return reviewModes
	case strings.TrimLeftFunc(before, unicode.IsSpace) == "merge ":
		return []string{"force"}
	}
	return nil
}

type wordCompletion struct {
	start   int // rune index of the word being replaced
	matches []string
	index   int
}

func (c *commandLine) completion() wordCompletion {
	start := len(c.text)
	for start > 0 && !unicode.IsSpace(c.text[start-1]) {
		start--
	}
	prefix := string(c.text[start:])
	w := wordCompletion{start: start}
	for _, name := range c.options(string(c.text[:start])) {
		if strings.HasPrefix(name, prefix) {
			w.matches = append(w.matches, name)
		}
	}
	// Keep the list in command order even when predicting a later entry.
	if i := slices.Index(w.matches, prefix); i >= 0 {
		w.index = i
	} else if prefix == "r" || prefix == "re" {
		if i := slices.Index(w.matches, "review"); i >= 0 {
			w.index = i
		}
	}
	return w
}

// Consecutive Tabs replace the same word using the original prefix's matches.
func (c *commandLine) complete() {
	if c.cycle == nil {
		w := c.completion()
		if len(w.matches) == 0 {
			return
		}
		c.cycle = &w
	}
	w := c.cycle
	c.text = append(c.text[:w.start], []rune(w.matches[w.index])...)
	w.index = (w.index + 1) % len(w.matches)
}

// Preview the next word after an exact match. Only a typed space advances
// completion to that word.
func (c *commandLine) View(width int) string {
	text := string(c.text)
	line := ":" + text + "█"
	w := c.completion()
	if len(w.matches) > 0 {
		suffix := strings.TrimPrefix(w.matches[w.index], string(c.text[w.start:]))
		if suffix == "" {
			if next := c.options(text + " "); len(next) > 0 {
				w.matches = next
				suffix = " " + next[0]
			}
		}
		if suffix != "" {
			line += lipgloss.NewStyle().Faint(true).Render(suffix)
		}
		line += "   " + strings.Join(w.matches, " ")
	}
	return ansi.Truncate(line, width, "…")
}

func (c *commandLine) Unsent() bool { return false }

// handleCommandLine closes the command line and runs the command of the
// name. An empty name only closes the line. A message from a line that is
// already closed does nothing. A second enter before the first message
// arrives sends this message, and the command must not run two times.
func (m *Model) handleCommandLine(msg commandLineMsg) tea.Cmd {
	i := slices.Index(m.dialogs, Dialog(msg.d))
	if i < 0 {
		return nil
	}
	m.dialogs = slices.Delete(m.dialogs, i, i+1)
	if msg.name == "" {
		return nil
	}
	if n := len(m.commandHistory); n == 0 || m.commandHistory[n-1] != msg.name {
		m.commandHistory = append(m.commandHistory, msg.name)
	}
	for _, c := range m.lineCommands() {
		if c.name == msg.name {
			return c.run(m)
		}
	}
	if fields := strings.Fields(msg.name); len(fields) > 0 && fields[0] == "review" {
		return m.reviewCommand(fields[1:])
	}
	return m.status.SetMessage("unknown command: " + msg.name)
}

// loadedDetail returns the loaded detail of the opened PR for a GitHub
// command. If the command cannot run, it returns the status message
// command and false.
func (m *Model) loadedDetail() (model.PR, tea.Cmd, bool) {
	if !m.detail.hasSel {
		return model.PR{}, m.status.SetMessage("move the cursor to a PR"), false
	}
	if m.github == nil {
		return model.PR{}, m.status.SetMessage("GitHub actions are not available"), false
	}
	// The checks read the detail and not m.detail.sel: sel changes only
	// with the next poll snapshot, and the detail can load before it.
	detail, loaded := m.detail.cache[m.detail.sel.ID]
	if !loaded {
		return model.PR{}, m.status.SetMessage("the PR detail is not loaded yet"), false
	}
	return detail.pr, nil, true
}

// convertToDraft runs ":draft" on the opened PR.
func (m *Model) convertToDraft() tea.Cmd {
	pr, cmd, ok := m.loadedDetail()
	if !ok {
		return cmd
	}
	if pr.IsDraft {
		return m.status.SetMessage("already a draft")
	}
	gh := m.github
	return m.action(nil, pr.ID, "convert "+prRef(pr)+" to draft", true, func(ctx context.Context) (string, error) {
		return "", gh.ConvertToDraft(ctx, pr.ID)
	})
}

// markReady runs ":ready" on the opened PR.
func (m *Model) markReady() tea.Cmd {
	pr, cmd, ok := m.loadedDetail()
	if !ok {
		return cmd
	}
	if !pr.IsDraft {
		return m.status.SetMessage("already ready")
	}
	gh := m.github
	return m.action(nil, pr.ID, "mark "+prRef(pr)+" ready", true, func(ctx context.Context) (string, error) {
		return "", gh.MarkReady(ctx, pr.ID)
	})
}

// forceMerge runs ":merge force" on the opened PR. It opens the merge
// dialog in force mode.
func (m *Model) forceMerge() tea.Cmd {
	pr, cmd, ok := m.loadedDetail()
	if !ok {
		return cmd
	}
	return m.openMerge(pr, true)
}

// closePR runs ":close" on the opened PR. It closes the PR without a merge.
func (m *Model) closePR() tea.Cmd {
	pr, cmd, ok := m.loadedDetail()
	if !ok {
		return cmd
	}
	if pr.State != "OPEN" {
		return m.status.SetMessage("the PR is not open")
	}
	gh := m.github
	return m.action(nil, pr.ID, "close "+prRef(pr), true, func(ctx context.Context) (string, error) {
		return "", gh.ClosePR(ctx, pr.ID)
	})
}

// runCustom runs the custom command c on the loaded detail of the opened
// PR. The commander returns the text "<name>: done", and the action
// message adds ": done" to the description, so the action ignores the
// text. A missing clone opens the clone prompt (handleActionDone).
func (m *Model) runCustom(c config.Command, confirm bool) tea.Cmd {
	if !m.detail.hasSel {
		return m.status.SetMessage("move the cursor to a PR")
	}
	if m.commander == nil {
		return m.status.SetMessage("custom commands are not available")
	}
	detail, loaded := m.detail.cache[m.detail.sel.ID]
	if !loaded {
		return m.status.SetMessage("the PR detail is not loaded yet")
	}
	ctx, pr, commander := m.ctx, detail.pr, m.commander
	var toastID int
	if confirm {
		toastID = m.toast.start(c.Name, pr.Number)
	}
	return func() tea.Msg {
		_, err := commander.Run(ctx, c, pr)
		return actionDoneMsg{prID: pr.ID, desc: c.Name, refresh: true, err: err, toastID: toastID}
	}
}
