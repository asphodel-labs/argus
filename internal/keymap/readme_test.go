package keymap

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// codeRE matches one `code` span of a markdown cell.
var codeRE = regexp.MustCompile("`([^`]+)`")

// readmeBindings returns the key and action pairs of the rows in the Keys
// section of README.md. A row has three cells: the keys, the action, and
// the text. The table of the fixed keys has two cells, so it is not read.
func readmeBindings(t *testing.T) map[Binding]int {
	t.Helper()
	data, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(data), "\n## Keys\n")
	if !ok {
		t.Fatal("README.md has no Keys section")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	out := map[Binding]int{}
	for i, line := range strings.Split(section, "\n") {
		cells := strings.Split(strings.Trim(line, "|"), "|")
		if !strings.HasPrefix(line, "|") || len(cells) != 3 {
			continue
		}
		action := codeRE.FindStringSubmatch(cells[1])
		if action == nil {
			continue // the header row and the separator row
		}
		keys := codeRE.FindAllStringSubmatch(cells[0], -1)
		if len(keys) == 0 {
			t.Errorf("Keys section line %d has no key: %q", i+1, line)
		}
		for _, k := range keys {
			out[Binding{Keys: k[1], Action: Action(action[1])}] = i + 1
		}
	}
	if len(out) < 20 {
		t.Fatalf("found %d key rows in the README Keys section; the parse misses some", len(out))
	}
	return out
}

// TestREADMEKeysMatchDefaults checks that the Keys tables of README.md
// list each default binding, and no other binding.
func TestREADMEKeysMatchDefaults(t *testing.T) {
	readme := readmeBindings(t)
	def := map[Binding]bool{}
	for _, b := range Default().Bindings() {
		def[b] = true
		if _, ok := readme[b]; !ok {
			t.Errorf("README.md has no row for %s = %s", b.Keys, b.Action)
		}
	}
	for b, line := range readme {
		if !def[b] {
			t.Errorf("README.md Keys line %d: %s = %s is not a default binding", line, b.Keys, b.Action)
		}
	}
}
