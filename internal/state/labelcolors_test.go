package state

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

var testPalette = []int{30, 32, 63, 64, 69}

func labelNames(from, to int) []string {
	var names []string
	for i := from; i < to; i++ {
		names = append(names, fmt.Sprintf("label-%d", i))
	}
	return names
}

func readLabelFile(t *testing.T, dir string) map[string]int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, LabelColorsFile))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]int
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func writeLabelFile(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, LabelColorsFile), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func colorCounts(colors map[string]int) map[int]int {
	n := map[int]int{}
	for _, c := range colors {
		n[c]++
	}
	return n
}

func TestLabelColorsDistinct(t *testing.T) {
	s := OpenLabelColors(t.TempDir(), testPalette, nil)
	first := s.Colors(labelNames(0, 5))
	if n := colorCounts(first); len(n) != 5 {
		t.Fatalf("5 labels use %d colors, want 5: %v", len(n), first)
	}
	// More labels than colors: each color is used equally often.
	all := s.Colors(labelNames(0, 15))
	for c, n := range colorCounts(all) {
		if n != 3 {
			t.Errorf("color %d has %d labels, want 3", c, n)
		}
	}
	for name, c := range first {
		if all[name] != c {
			t.Errorf("%s changed from %d to %d", name, c, all[name])
		}
	}
	// Names ignore case.
	if got := s.Colors([]string{"LABEL-1"}); got["label-1"] != all["label-1"] {
		t.Errorf("LABEL-1 = %v, want %d", got, all["label-1"])
	}

	// A config color counts as used, and a config label gets no color.
	s = OpenLabelColors(t.TempDir(), testPalette, map[string]string{"bug": "30", "docs": "#00aa00"})
	got := s.Colors([]string{"Bug", "a", "b", "c", "d"})
	if n := colorCounts(got); len(got) != 4 || len(n) != 4 || n[30] != 0 {
		t.Errorf("colors = %v, want 4 colors without bug and without 30", got)
	}

	// The saved color of a label with a config color does not count as used.
	dir := t.TempDir()
	writeLabelFile(t, dir, `{"bug": 30, "a": 32, "b": 63, "c": 64}`)
	s = OpenLabelColors(dir, testPalette, map[string]string{"bug": "69"})
	if got := s.Colors([]string{"new"}); got["new"] != 30 {
		t.Errorf("new = %d, want 30", got["new"])
	}
}

func TestLabelColorsTie(t *testing.T) {
	// The FNV-1a 32 hash of "b" is 0xe70c2de5, which is 2 modulo 5.
	s := OpenLabelColors(t.TempDir(), testPalette, nil)
	if got := s.Colors([]string{"B"}); got["b"] != testPalette[2] {
		t.Fatalf("b = %d, want %d", got["b"], testPalette[2])
	}
	// With the colors from that position in use, the search goes on from
	// the start.
	s = OpenLabelColors(t.TempDir(), testPalette, map[string]string{"x": "63", "y": "64", "z": "69"})
	if got := s.Colors([]string{"b"}); got["b"] != testPalette[0] {
		t.Fatalf("b = %d, want %d", got["b"], testPalette[0])
	}
}

func TestLabelColorsReopen(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	want := OpenLabelColors(dir, testPalette, nil).Colors([]string{"Bug", "ui", "docs"})
	if got := readLabelFile(t, dir); !maps.Equal(got, want) {
		t.Fatalf("file = %v, want %v", got, want)
	}
	got := OpenLabelColors(dir, testPalette, nil).Colors([]string{"docs", "bug", "UI"})
	if !maps.Equal(got, want) {
		t.Fatalf("after reopen: %v, want %v", got, want)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("state dir holds %v, want only %s", entries, LabelColorsFile)
	}
}

func TestLabelColorsTwoStores(t *testing.T) {
	dir := t.TempDir()
	a, b := OpenLabelColors(dir, testPalette, nil), OpenLabelColors(dir, testPalette, nil)
	bug := a.Colors([]string{"bug"})["bug"]
	ui := b.Colors([]string{"ui"})["ui"]
	if want := map[string]int{"bug": bug, "ui": ui}; bug == ui || !maps.Equal(readLabelFile(t, dir), want) {
		t.Fatalf("file = %v, want %v with two colors", readLabelFile(t, dir), want)
	}

	// The other store saved a color that this store would not choose.
	free := slices.IndexFunc(testPalette, func(c int) bool { return c != bug && c != ui })
	for _, c := range []int{bug, testPalette[free]} {
		writeLabelFile(t, dir, fmt.Sprintf(`{"bug": %d, "ui": %d, "docs-%d": %d}`, bug, ui, c, c))
		name := fmt.Sprintf("docs-%d", c)
		if got := a.Colors([]string{name})[name]; got != c {
			t.Fatalf("%s = %d, want the saved %d", name, got, c)
		}
	}
}

func TestLabelColorsBadFile(t *testing.T) {
	t.Run("damaged", func(t *testing.T) {
		for _, body := range []string{"{", "null", `{"bug": "red"}`} {
			dir := t.TempDir()
			writeLabelFile(t, dir, body)
			got := OpenLabelColors(dir, testPalette, nil).Colors([]string{"bug"})
			if !slices.Contains(testPalette, got["bug"]) {
				t.Fatalf("%s: bug = %v, want a palette color", body, got)
			}
			if file := readLabelFile(t, dir); !maps.Equal(file, got) {
				t.Fatalf("%s: file = %v, want %v", body, file, got)
			}
		}
	})
	t.Run("outside the palette", func(t *testing.T) {
		dir := t.TempDir()
		writeLabelFile(t, dir, `{"bug": 999, "ui": 63}`)
		got := OpenLabelColors(dir, testPalette, nil).Colors([]string{"bug", "ui"})
		if !slices.Contains(testPalette, got["bug"]) || got["bug"] == 63 || got["ui"] != 63 {
			t.Fatalf("colors = %v, want a new palette color for bug and 63 for ui", got)
		}
		if file := readLabelFile(t, dir); !maps.Equal(file, got) {
			t.Fatalf("file = %v, want %v", file, got)
		}
	})
	t.Run("failed write", func(t *testing.T) {
		// A file in place of the state directory makes the write fail.
		dir := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(dir, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		s := OpenLabelColors(dir, testPalette, nil)
		first := s.Colors(labelNames(0, 4))
		s.Colors(labelNames(4, 9))
		if got := s.Colors(labelNames(0, 4)); len(first) != 4 || !maps.Equal(got, first) {
			t.Fatalf("colors = %v, want %v", got, first)
		}
	})
}
