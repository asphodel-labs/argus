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
	text string
	id   int
}

type clearReviewToastMsg struct{ id int }

func reviewToastText(action string, number int) string {
	return fmt.Sprintf("✓ %s · #%d", action, number)
}

func (t *reviewToast) show(text string) tea.Cmd {
	t.text = text
	t.id++
	id := t.id
	return tea.Tick(MessageTimeout, func(time.Time) tea.Msg { return clearReviewToastMsg{id: id} })
}

// overlay covers only the first row inside the pane borders.
func (t reviewToast) overlay(panes string, width int, style lipgloss.Style) string {
	if t.text == "" || width < 5 {
		return panes
	}
	lines := strings.SplitN(panes, "\n", 3)
	if len(lines) < 3 {
		return panes
	}
	banner := style.Render(ansi.Truncate(t.text, width-4, "…"))
	x := (width - lipgloss.Width(banner)) / 2
	lines[1] = lipgloss.NewCompositor(
		lipgloss.NewLayer(lines[1]),
		lipgloss.NewLayer(banner).X(x).Z(1),
	).Render()
	return strings.Join(lines, "\n")
}
