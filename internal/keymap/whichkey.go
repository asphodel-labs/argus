package keymap

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// WhichKeyDelay is the time that a prefix waits before the which-key
// popup shows.
const WhichKeyDelay = 500 * time.Millisecond

// TimeoutMsg is the message of the which-key timer. Give it to
// Engine.Timeout.
type TimeoutMsg struct {
	id uint64
}

// Wait returns a command that sends a TimeoutMsg for the current pending
// prefix after WhichKeyDelay.
func (e *Engine) Wait() tea.Cmd {
	id := e.id
	return tea.Tick(WhichKeyDelay, func(time.Time) tea.Msg { return TimeoutMsg{id: id} })
}

// Timeout shows the which-key popup if msg is for the current pending
// prefix. It reports whether the popup shows now.
func (e *Engine) Timeout(msg TimeoutMsg) bool {
	if msg.id == e.id && len(e.pending) > 0 {
		e.popup = true
	}
	return e.popup
}

// Popup reports whether the which-key popup shows.
func (e *Engine) Popup() bool {
	return e.popup && len(e.pending) > 0
}

// Hint is one line of the which-key popup.
type Hint struct {
	// Key is the next key name.
	Key string
	// Text is the action text, or "+N more" for a key that starts more
	// than one longer sequence.
	Text string
	// Group is true if Key does not complete a binding.
	Group bool
}

// Hints returns the next keys of the pending prefix, sorted by key.
func (e *Engine) Hints() []Hint {
	if len(e.pending) == 0 {
		return nil
	}
	prefix := seqKey(e.pending) + " "
	exact := map[string]Action{}
	groups := map[string]int{}
	for s, a := range e.km.bind {
		rest, ok := strings.CutPrefix(s, prefix)
		if !ok {
			continue
		}
		next, more, _ := strings.Cut(rest, " ")
		if more == "" {
			exact[next] = a
		} else {
			groups[next]++
		}
	}
	hints := make([]Hint, 0, len(exact)+len(groups))
	for k, a := range exact {
		hints = append(hints, Hint{Key: k, Text: a.Text()})
	}
	for k, n := range groups {
		hints = append(hints, Hint{Key: k, Text: fmt.Sprintf("+%d more", n), Group: true})
	}
	slices.SortFunc(hints, func(a, b Hint) int { return strings.Compare(a.Key, b.Key) })
	return hints
}

// PendingText returns the pending prefix for display, for example
// "<Space>" or "g".
func (e *Engine) PendingText() string {
	var b strings.Builder
	for _, k := range e.pending {
		b.WriteString(DisplayKey(k))
	}
	return b.String()
}

// displayNames are the display names of the special keys.
var displayNames = map[string]string{
	keySpace:    "<Space>",
	keyEsc:      "<Esc>",
	"enter":     "<Enter>",
	"tab":       "<Tab>",
	"backspace": "<BS>",
	"up":        "<Up>",
	"down":      "<Down>",
	"left":      "<Left>",
	"right":     "<Right>",
	"home":      "<Home>",
	"end":       "<End>",
	"pgup":      "<PageUp>",
	"pgdown":    "<PageDown>",
	"<":         "<lt>",
}

// DisplayKey returns the keymap.toml name of a key name, for example
// "<C-d>" for "ctrl+d".
func DisplayKey(k string) string {
	if d, ok := displayNames[k]; ok {
		return d
	}
	for _, m := range []struct{ prefix, short string }{{"ctrl+", "C-"}, {"alt+", "A-"}, {"shift+", "S-"}} {
		if rest, ok := strings.CutPrefix(k, m.prefix); ok {
			if d, ok := displayNames[rest]; ok {
				rest = strings.Trim(d, "<>")
			}
			return "<" + m.short + rest + ">"
		}
	}
	return k
}

var (
	whichKeyBox = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("8")).
			Padding(0, 1)
	whichKeyTitle = lipgloss.NewStyle().Bold(true)
	whichKeyKey   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("4"))
	whichKeyGroup = lipgloss.NewStyle().Foreground(lipgloss.Color("5"))
)

// whichKeyGap is the space between two columns of the popup.
const whichKeyGap = 3

// RenderWhichKey renders the which-key popup with the width w: a border,
// the title, and the hints in columns, top to bottom and then left to
// right. The title and the hints come from the keymap and the config, not
// from GitHub, so they need no clean step.
func RenderWhichKey(title string, hints []Hint, w int) string {
	inner := max(w-4, 1) // the border and the padding
	keyW, entryW := 0, 0
	for _, h := range hints {
		keyW = max(keyW, ansi.StringWidth(DisplayKey(h.Key)))
	}
	cells := make([]string, len(hints))
	for i, h := range hints {
		k := DisplayKey(h.Key)
		text := h.Text
		if h.Group {
			text = whichKeyGroup.Render(text)
		}
		cells[i] = whichKeyKey.Render(k) + strings.Repeat(" ", keyW-ansi.StringWidth(k)) + " → " + text
		entryW = max(entryW, ansi.StringWidth(cells[i]))
	}
	entryW = min(entryW, inner)
	cols := max((inner+whichKeyGap)/(entryW+whichKeyGap), 1)
	rows := (len(cells) + cols - 1) / cols
	lines := []string{whichKeyTitle.Render(ansi.Truncate(title, inner, "…"))}
	for r := range rows {
		var b strings.Builder
		for c := range cols {
			i := c*rows + r
			if i >= len(cells) {
				break
			}
			cell := ansi.Truncate(cells[i], entryW, "…")
			if c > 0 {
				b.WriteString(strings.Repeat(" ", whichKeyGap))
			}
			b.WriteString(cell)
			if c < cols-1 && (c+1)*rows+r < len(cells) {
				b.WriteString(strings.Repeat(" ", entryW-ansi.StringWidth(cell)))
			}
		}
		lines = append(lines, ansi.Truncate(b.String(), inner, ""))
	}
	return whichKeyBox.Width(w).Render(strings.Join(lines, "\n"))
}
