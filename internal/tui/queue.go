package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type queueDialog struct {
	model  *Model
	offset int
}

func (m *Model) openQueue() tea.Cmd {
	return PushDialog(&queueDialog{model: m})
}

func (d *queueDialog) Unsent() bool { return false }

func (d *queueDialog) rows() []string {
	snap := d.model.snapshot
	if snap == nil || snap.Queue == nil {
		return []string{"Queue unavailable"}
	}
	if snap.Queue.Total == 0 {
		return []string{"Merge queue is empty"}
	}
	var lines []string
	for _, g := range snap.Queue.Groups {
		if len(g.Entries) == 0 {
			continue
		}
		lines = append(lines, g.Repo.FullName()+" · "+g.Branch)
		for _, e := range g.Entries {
			lines = append(lines, fmt.Sprintf("  %d. #%d %s", e.Position, e.PullRequest.Number, e.PullRequest.Title))
		}
	}
	return lines
}

func (d *queueDialog) height() int { return max(1, d.model.height-5) }

func (d *queueDialog) Update(msg tea.KeyPressMsg) (Dialog, tea.Cmd, bool) {
	h := d.height()
	last := max(0, len(d.rows())-h)
	switch msg.String() {
	case "j", "down":
		d.offset++
	case "k", "up":
		d.offset--
	case "pgdown", "ctrl+f":
		d.offset += h
	case "pgup", "ctrl+b":
		d.offset -= h
	case "home", "g":
		d.offset = 0
	case "end", "G":
		d.offset = last
	default:
		return d, nil, false
	}
	d.offset = max(0, min(last, d.offset))
	return d, nil, true
}

func (d *queueDialog) View(width int) string {
	rows := d.rows()
	h := d.height()
	d.offset = max(0, min(d.offset, len(rows)-h))
	lines := []string{"Merge queues"}
	lines = append(lines, rows[d.offset:min(len(rows), d.offset+h)]...)
	lines = append(lines, "↑/↓ scroll   esc close")
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, max(1, width), "…")
	}
	return strings.Join(lines, "\n")
}
