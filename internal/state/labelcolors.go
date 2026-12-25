package state

import (
	"encoding/json"
	"hash/fnv"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// LabelColorsFile is the name of the file in the state directory that
// holds the automatic color of each label.
const LabelColorsFile = "label-colors.json"

// LabelColors holds the automatic label colors: lowercase label name to
// ANSI number. It is not safe for use from more than one goroutine.
type LabelColors struct {
	path    string
	palette []int
	config  map[string]string
	colors  map[string]int
}

// OpenLabelColors reads the label colors from dir. A missing or damaged
// file gives an empty store. palette holds the ANSI numbers to choose from.
// config maps a lowercase label name to its color in the config file.
func OpenLabelColors(dir string, palette []int, config map[string]string) *LabelColors {
	s := &LabelColors{path: filepath.Join(dir, LabelColorsFile), palette: palette, config: config}
	s.colors = s.read()
	return s
}

// Colors returns the ANSI number of each label in names that has no config
// color, by lowercase name. It chooses a color for each new label and saves
// the new colors with one write. If the write fails, the colors stay in
// memory and the next write includes them.
func (s *LabelColors) Colors(names []string) map[string]int {
	out := map[string]int{}
	var missing []string
	for _, name := range names {
		name = strings.ToLower(name)
		if _, ok := s.config[name]; ok {
			continue
		}
		if c, ok := s.colors[name]; ok {
			out[name] = c
		} else if !slices.Contains(missing, name) {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return out
	}

	// Another argus program can have changed the file since the last read.
	saved := s.read()
	for name, c := range saved {
		if _, ok := s.colors[name]; !ok {
			s.colors[name] = c
		}
	}
	chosen := false
	for _, name := range missing {
		if _, ok := s.colors[name]; !ok {
			s.colors[name] = s.choose(name)
			chosen = true
		}
		out[name] = s.colors[name]
	}
	if chosen {
		// The file keeps its own color for a label that has another color
		// in memory.
		for name, c := range s.colors {
			if _, ok := saved[name]; !ok {
				saved[name] = c
			}
		}
		if data, err := json.MarshalIndent(saved, "", "  "); err == nil {
			_ = writeAtomic(s.path, data)
		}
	}
	return out
}

// read returns the colors of the file that are in the palette.
func (s *LabelColors) read() map[string]int {
	colors := map[string]int{}
	data, err := os.ReadFile(s.path)
	if err != nil {
		return colors
	}
	var file map[string]int
	if json.Unmarshal(data, &file) != nil {
		return colors
	}
	for name, c := range file {
		if slices.Contains(s.palette, c) {
			colors[name] = c
		}
	}
	return colors
}

// choose returns the palette color that the fewest labels use. On a tie it
// takes the first tied color at or after a position from the hash of name.
func (s *LabelColors) choose(name string) int {
	used := map[int]int{}
	for label, c := range s.colors {
		if _, ok := s.config[label]; !ok {
			used[c]++
		}
	}
	for _, value := range s.config {
		if c, err := strconv.Atoi(value); err == nil {
			used[c]++
		}
	}
	h := fnv.New32a()
	h.Write([]byte(name))
	start := int(h.Sum32() % uint32(len(s.palette)))
	best := s.palette[start]
	for i := range s.palette {
		if c := s.palette[(start+i)%len(s.palette)]; used[c] < used[best] {
			best = c
		}
	}
	return best
}
