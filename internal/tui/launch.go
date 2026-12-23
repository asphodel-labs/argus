package tui

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/asphodel-labs/argus/internal/launch"
	"github.com/asphodel-labs/argus/internal/model"
	"github.com/asphodel-labs/argus/internal/review"
)

// Launcher sets up the PR worktree and starts a Claude session with
// `/pr <url>` in it. launch.Claude implements it.
type Launcher interface {
	Launch(ctx context.Context, pr model.PR) (review.Worktree, error)
}

// claudeDoneMsg carries the result of one review agent launch.
type claudeDoneMsg struct {
	agent   string
	pr      model.PR
	wt      review.Worktree
	err     error
	toastID int
}

var (
	reviewAgents = []string{"claude", "pi", "codex"}
	reviewModes  = []string{"full", "quick", "interactive"}

	// Display labels for launch feedback.
	reviewAgentNames = map[string]string{"claude": "Claude", "pi": "Pi", "codex": "Codex"}
)

func (m *Model) reviewCommand(args []string) tea.Cmd {
	if len(args) != 2 || !slices.Contains(reviewAgents, args[0]) || !slices.Contains(reviewModes, args[1]) {
		return m.status.SetMessage("usage: :review <" + strings.Join(reviewAgents, "|") + "> <" + strings.Join(reviewModes, "|") + ">")
	}
	if !m.detail.hasSel {
		return m.status.SetMessage("move the cursor to a PR")
	}
	detail, loaded := m.detail.cache[m.detail.sel.ID]
	if !loaded {
		return m.status.SetMessage("the PR detail is not loaded yet")
	}
	base, ok := m.launcher.(*launch.Claude)
	if !ok {
		return m.status.SetMessage(args[0] + " launch is not available")
	}
	bin, err := exec.LookPath(args[0])
	if err != nil {
		return m.status.SetMessage(args[0] + " is not available on PATH")
	}
	l := *base
	l.Agent, l.Bin, l.Mode, l.SlashPrompt = args[0], bin, args[1], true
	return m.launchAgent(detail.pr, &l, l.Agent, true)
}

// launchClaude starts the Claude session for the PR detail in a command.
func (m *Model) launchClaude(pr model.PR, confirm bool) tea.Cmd {
	if m.launcher == nil {
		return m.status.SetMessage("Claude launch is not available")
	}
	return m.launchAgent(pr, m.launcher, "claude", confirm)
}

func (m *Model) launchAgent(pr model.PR, l Launcher, agent string, confirm bool) tea.Cmd {
	ctx := m.ctx
	var toastID int
	if confirm {
		toastID = m.toast.start(reviewAgentNames[agent]+" review", pr.Number)
	}
	run := func() tea.Msg {
		wt, err := l.Launch(ctx, pr)
		return claudeDoneMsg{agent: agent, pr: pr, wt: wt, err: err, toastID: toastID}
	}
	return tea.Batch(m.status.SetMessage(agent+": start "+prRef(pr)), run)
}

// handleClaudeDone opens the clone prompt for a missing clone, or shows
// the result.
func (m *Model) handleClaudeDone(msg claudeDoneMsg) tea.Cmd {
	ref := msg.agent + " " + prRef(msg.pr)
	var missing *review.MissingClone
	if errors.As(msg.err, &missing) {
		m.toast.clear(msg.toastID)
		return func() tea.Msg { return CloneNeededMsg{Missing: missing} }
	}
	var status string
	switch {
	case errors.Is(msg.err, launch.ErrNoAgterm):
		status = reviewAgentNames[msg.agent] + " launch requires agterm"
	case errors.Is(msg.err, launch.ErrSessionOpen):
		status = ref + ": a session is open already"
	case msg.err != nil:
		status = ref + " failed: " + firstLine(msg.err.Error())
	default:
		status = withWarning(ref+": session started", msg.wt)
	}
	return tea.Batch(m.status.SetMessage(status), m.toast.finish(msg.toastID, msg.err))
}

// withWarning adds the worktree warnings to the status message: a dirty
// worktree that stays at its old commit, and the info/exclude error. A
// warning does not stop the review or the launch.
func withWarning(text string, wt review.Worktree) string {
	if wt.Dirty {
		text += "; warning: the worktree has local changes, so argus did not move it to the PR head"
	}
	if wt.ExcludeErr != nil {
		text += "; warning: " + firstLine(wt.ExcludeErr.Error())
	}
	return text
}
