package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type reviewToast struct {
	confirmation *reviewConfirmation
	id           int
}

type clearReviewToastMsg struct{ id int }

// Capture the launch target now, but fit the command to the width at render time.
type reviewConfirmation struct {
	command string // Empty for the built-in review.
	number  int
}

func (c reviewConfirmation) text(width int) string {
	const prefix = "✓ "
	ref := fmt.Sprintf("#%d", c.number)
	label, suffix := "Review started", " · "+ref
	if c.command != "" {
		label, suffix = c.command, " done"+suffix
	}
	available := width - lipgloss.Width(prefix+suffix)
	if available < 1 {
		if lipgloss.Width(prefix+ref) <= width {
			return prefix + ref
		}
		return ansi.Truncate(ref, width, "…")
	}
	return prefix + ansi.Truncate(label, available, "…") + suffix
}

func (t *reviewToast) show(confirmation *reviewConfirmation) tea.Cmd {
	t.confirmation = confirmation
	t.id++
	id := t.id
	return tea.Tick(MessageTimeout, func(time.Time) tea.Msg { return clearReviewToastMsg{id: id} })
}

func (t reviewToast) overlay(main string, row, width int, style lipgloss.Style) string {
	if t.confirmation == nil || width < 5 {
		return main
	}
	lines := strings.SplitN(main, "\n", row+2)
	if len(lines) <= row {
		return main
	}
	banner := style.Render(t.confirmation.text(width - 4))
	x := (width - lipgloss.Width(banner)) / 2
	lines[row] = lipgloss.NewCompositor(
		lipgloss.NewLayer(lines[row]),
		lipgloss.NewLayer(banner).X(x).Z(1),
	).Render()
	return strings.Join(lines, "\n")
}
