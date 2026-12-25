package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/lucasb-eyer/go-colorful"

	"github.com/asphodel-labs/argus/internal/state"
)

// colored returns text with the color as foreground.
func colored(color, text string) string {
	return lipgloss.NewStyle().Foreground(lipgloss.Color(color)).Render(text)
}

// labelOptions returns options with the config table and a store on dir.
func labelOptions(t *testing.T, dir string, table map[string]string) Options {
	t.Helper()
	config, err := ParseLabelColors(table)
	if err != nil {
		t.Fatal(err)
	}
	return Options{Styles: testStyles(t), Me: "me", Now: fixedNow,
		LabelConfig: config, LabelStore: state.OpenLabelColors(dir, LabelPalette, config)}
}

func TestLabelColorsConfigWins(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, state.LabelColorsFile), []byte(`{"bug": 30, "ui": 32}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m := mustNew(t, labelOptions(t, dir, map[string]string{"BUG": " 200 ", "Good First Issue": "#00aa00"}))
	got := m.labels.render([]string{"Bug", "ui", "good first issue"})
	want := []string{colored("200", "Bug"), colored("32", "ui"), colored("#00aa00", "good first issue")}
	if !slices.Equal(got, want) {
		t.Fatalf("labels = %q, want %q", got, want)
	}
}

func TestLabelColorsConfigErrors(t *testing.T) {
	for _, tt := range []struct {
		name  string
		table map[string]string
		want  string
	}{
		{"color name", map[string]string{"bug": "red"}, `"bug"`},
		{"number too large", map[string]string{"bug": "256"}, `"bug"`},
		{"empty", map[string]string{"good first issue": ""}, `"good first issue"`},
		{"short hex", map[string]string{"ui": "#fff"}, `"ui"`},
		{"same name", map[string]string{"Bug": "1", "bug": "2"}, `"bug"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseLabelColors(tt.table)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one with %s", err, tt.want)
			}
		})
	}
}

// xtermColor returns the standard xterm color of n in the range 16 to 231.
func xtermColor(n int) colorful.Color {
	levels := []float64{0, 95, 135, 175, 215, 255}
	n -= 16
	return colorful.Color{R: levels[n/36] / 255, G: levels[n/6%6] / 255, B: levels[n%6] / 255}
}

// contrast returns the WCAG contrast of two colors.
func contrast(a, b colorful.Color) float64 {
	luminance := func(c colorful.Color) float64 {
		r, g, b := c.LinearRgb()
		return 0.2126*r + 0.7152*g + 0.0722*b
	}
	la, lb := luminance(a), luminance(b)
	return (max(la, lb) + 0.05) / (min(la, lb) + 0.05)
}

func TestLabelPalette(t *testing.T) {
	if len(LabelPalette) < 12 {
		t.Fatalf("palette has %d colors, want at least 12", len(LabelPalette))
	}
	for i, n := range LabelPalette {
		if n < 16 || n > 231 {
			t.Fatalf("color %d is not in the range 16 to 231", n)
		}
		c := xtermColor(n)
		for _, hex := range []string{"#1e1e1e", "#ffffff"} {
			bg, err := colorful.Hex(hex)
			if err != nil {
				t.Fatal(err)
			}
			if got := contrast(c, bg); got < 3 {
				t.Errorf("color %d on %s has contrast %.2f, want at least 3", n, hex, got)
			}
		}
		for _, other := range LabelPalette[:i] {
			// go-colorful uses L from 0 to 1.
			if got := 100 * c.DistanceCIE76(xtermColor(other)); got < 20 {
				t.Errorf("colors %d and %d have distance %.1f, want at least 20", n, other, got)
			}
		}
	}
}
