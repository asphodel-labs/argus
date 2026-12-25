package tui

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
)

// LabelPalette holds the ANSI numbers of the automatic label colors. Each
// color is readable on #1e1e1e and on #ffffff. TestLabelPalette checks the
// contrast and the distance between the colors.
var LabelPalette = []int{30, 32, 63, 64, 69, 97, 103, 129, 132, 136, 137, 161, 164, 166, 167, 170, 196, 199}

// LabelStore chooses and keeps the automatic label colors.
// state.LabelColors implements it.
type LabelStore interface {
	// Colors returns the ANSI number of each label in names that has no
	// config color, by lowercase name.
	Colors(names []string) map[string]int
}

// ParseLabelColors checks the [label_colors] table and returns it with
// lowercase names. A value is an ANSI color number (0 to 255) or #rrggbb. A
// bad value, or two names that differ only in case, is an error.
func ParseLabelColors(table map[string]string) (map[string]string, error) {
	out := make(map[string]string, len(table))
	for _, name := range slices.Sorted(maps.Keys(table)) {
		value := strings.TrimSpace(table[name])
		if !validColor(value) {
			return nil, fmt.Errorf("label color %q %q: use an ANSI number from 0 to 255 or #rrggbb", name, value)
		}
		lower := strings.ToLower(name)
		if _, ok := out[lower]; ok {
			return nil, fmt.Errorf("label %q is in [label_colors] more than once: names ignore case", name)
		}
		out[lower] = value
	}
	return out, nil
}

// labelColors colors label names. A config color wins over a store color.
type labelColors struct {
	config map[string]string
	store  LabelStore
}

// render returns names with their colors. A name with no color stays plain.
func (l labelColors) render(names []string) []string {
	var auto map[string]int
	if l.store != nil {
		auto = l.store.Colors(names)
	}
	out := make([]string, len(names))
	for i, name := range names {
		lower := strings.ToLower(name)
		value, ok := l.config[lower]
		if !ok {
			var c int
			if c, ok = auto[lower]; ok {
				value = strconv.Itoa(c)
			}
		}
		out[i] = name
		if ok {
			out[i] = lipgloss.NewStyle().Foreground(lipgloss.Color(value)).Render(name)
		}
	}
	return out
}
