package keymap

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

//go:embed default.toml
var defaultTOML []byte

// leaderTok is the token of "<leader>" until the leader key is known.
// It cannot be a key name because a key name has no NUL.
const leaderTok = "\x00leader"

// tableName is the name of the one table of bindings in keymap.toml.
const tableName = "normal"

// Problem is one error in a keymap file.
type Problem struct {
	// Line is the line number in the file, starting at 1.
	Line int
	Msg  string
}

// ConfigError holds the problems of a keymap file.
type ConfigError struct {
	Path     string
	Problems []Problem
}

// Error returns one line for each problem: "<path>:<line>: <message>".
func (e *ConfigError) Error() string {
	lines := make([]string, 0, len(e.Problems))
	for _, p := range e.Problems {
		lines = append(lines, fmt.Sprintf("%s:%d: %s", e.Path, p.Line, p.Msg))
	}
	return "keymap: " + strings.Join(lines, "\n")
}

// entry is one binding from a file.
type entry struct {
	keys   []string // leaderTok for <leader> until resolve
	text   string   // the key text as written in the file
	action Action
	line   int
	user   bool
}

// file is the parsed content of one keymap file.
type file struct {
	leader     string // "" if the file does not set it
	leaderLine int
	entries    []entry
}

// DefaultPath returns ~/.config/argus/keymap.toml.
func DefaultPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("keymap: find the home folder: %w", err)
	}
	return filepath.Join(home, ".config", "argus", "keymap.toml"), nil
}

// Default returns the default keymap from default.toml.
func Default() *Keymap {
	km, err := Parse("default.toml", nil)
	if err != nil {
		// default.toml is part of the binary; a test loads it.
		panic(err)
	}
	return km
}

// Load reads the user keymap file at path over the defaults. A missing
// file gives the default keymap. An error is a *ConfigError with the line
// number of each problem, or a read error.
func Load(path string) (*Keymap, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("keymap: read the keymap file: %w", err)
	}
	return Parse(path, data)
}

// Parse builds a keymap from the user file content data over the
// defaults. name is the file name for the error text.
func Parse(name string, data []byte) (*Keymap, error) {
	def, probs := parseFile(defaultTOML, false)
	if len(probs) > 0 {
		return nil, &ConfigError{Path: "default.toml", Problems: probs}
	}
	usr, probs := parseFile(data, true)
	if len(probs) > 0 {
		return nil, &ConfigError{Path: name, Problems: probs}
	}
	km, probs := build(def, usr)
	if len(probs) > 0 {
		return nil, &ConfigError{Path: name, Problems: probs}
	}
	return km, nil
}

// parseFile reads the leader and the bindings of one file.
func parseFile(data []byte, user bool) (file, []Problem) {
	var f file
	// The full decoder finds the syntax errors and duplicate keys, with
	// the line number.
	if err := toml.Unmarshal(data, &map[string]any{}); err != nil {
		var de *toml.DecodeError
		if errors.As(err, &de) {
			line, _ := de.Position()
			return f, []Problem{{Line: line, Msg: de.Error()}}
		}
		return f, []Problem{{Line: 1, Msg: err.Error()}}
	}
	var probs []Problem
	add := func(line int, format string, args ...any) {
		probs = append(probs, Problem{Line: line, Msg: fmt.Sprintf(format, args...)})
	}
	// table is "" at the top level, tableName in [normal], and "?" in an
	// unknown table.
	var p unstable.Parser
	p.Reset(data)
	table := ""
	for p.NextExpression() {
		e := p.Expression()
		if e.Kind != unstable.Table && e.Kind != unstable.ArrayTable && e.Kind != unstable.KeyValue {
			continue
		}
		var parts []string
		line := 0
		it := e.Key()
		for it.Next() {
			n := it.Node()
			if line == 0 {
				line = p.Shape(n.Raw).Start.Line
			}
			parts = append(parts, string(n.Data))
		}
		name := strings.Join(parts, ".")
		switch e.Kind {
		case unstable.ArrayTable:
			add(line, "unknown table [[%s]]; use [%s]", name, tableName)
			table = "?" // skip the keys of this table
		case unstable.Table:
			table = tableName
			if name != tableName {
				add(line, "unknown table [%s]; use [%s]", name, tableName)
				table = "?"
			}
		case unstable.KeyValue:
			v := e.Value()
			switch {
			case table == "?":
				// The table is unknown; its error is already recorded.
			case table == "" && name == "leader":
				if v.Kind != unstable.String {
					add(line, "leader must be a string")
					continue
				}
				keys, err := parseKeys(string(v.Data))
				switch {
				case err != nil:
					add(line, "leader: %v", err)
				case len(keys) != 1 || keys[0] == leaderTok:
					add(line, "leader must be one key, not %q", string(v.Data))
				default:
					f.leader, f.leaderLine = keys[0], line
				}
			case table == "":
				add(line, "unknown key %q; put a binding in the table [%s]", name, tableName)
			case len(parts) != 1:
				add(line, "put the keys %q in quotes", name)
			case v.Kind != unstable.String:
				add(line, "the action of %q must be a string", name)
			default:
				keys, err := parseKeys(name)
				if err != nil {
					add(line, "%q: %v", name, err)
					continue
				}
				a := Action(v.Data)
				if _, ok := actionText[a]; !ok {
					add(line, "unknown action %q for %q", a, name)
					continue
				}
				f.entries = append(f.entries, entry{keys: keys, text: name, action: a, line: line, user: user})
			}
		}
	}
	if err := p.Error(); err != nil {
		// toml.Unmarshal accepted the data, so this does not occur.
		add(1, "%v", err)
	}
	return f, probs
}

// specialKeys maps a lower-case name in angle brackets to the key name.
var specialKeys = map[string]string{
	"space":     keySpace,
	"enter":     "enter",
	"cr":        "enter",
	"return":    "enter",
	"tab":       "tab",
	"bs":        "backspace",
	"backspace": "backspace",
	"up":        "up",
	"down":      "down",
	"left":      "left",
	"right":     "right",
	"home":      "home",
	"end":       "end",
	"pageup":    "pgup",
	"pagedown":  "pgdown",
	"lt":        "<",
	"leader":    leaderTok,
}

// parseKeys splits a key text such as "gg", "<leader>k", or "<C-d>" into
// key names.
func parseKeys(s string) ([]string, error) {
	if s == "" {
		return nil, errors.New("no keys")
	}
	var keys []string
	for s != "" {
		if s[0] == '<' {
			if end := strings.IndexByte(s, '>'); end > 1 {
				k, err := parseSpecial(s[1:end])
				if err != nil {
					return nil, err
				}
				keys = append(keys, k)
				s = s[end+1:]
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(s)
		if r == utf8.RuneError && size <= 1 {
			return nil, errors.New("the text is not valid UTF-8")
		}
		switch {
		case r == ' ':
			keys = append(keys, keySpace)
		case r < 0x20 || r == 0x7f:
			return nil, fmt.Errorf("control character %U; use a name in angle brackets", r)
		default:
			keys = append(keys, string(r))
		}
		s = s[size:]
	}
	return keys, nil
}

// parseSpecial returns the key name of the text in angle brackets.
func parseSpecial(name string) (string, error) {
	lower := strings.ToLower(name)
	switch lower {
	case keyEsc:
		return "", errors.New("<Esc> closes a dialog and clears the prefix; do not bind it")
	case "c-c":
		return "", errors.New("<C-c> always quits; do not bind it")
	}
	if k, ok := specialKeys[lower]; ok {
		return k, nil
	}
	if len(name) > 2 && name[1] == '-' {
		var mod string
		switch strings.ToLower(name[:1]) {
		case "c":
			mod = "ctrl+"
		case "a", "m":
			mod = "alt+"
		case "s":
			// Shift with a printable character is the upper-case
			// character, so <S-x> takes only the special keys.
			rest := strings.ToLower(name[2:])
			if k, ok := specialKeys[rest]; ok && k != leaderTok && k != keySpace && k != "<" {
				return "shift+" + k, nil
			}
		}
		if mod != "" {
			rest := name[2:]
			if k, ok := specialKeys[strings.ToLower(rest)]; ok && k != leaderTok && k != keySpace {
				return mod + k, nil
			}
			if strings.EqualFold(rest, "space") {
				return mod + keySpace, nil
			}
			if r, size := utf8.DecodeRuneInString(rest); size == len(rest) && r > 0x20 && r != 0x7f {
				if mod == "ctrl+" {
					// The terminal sends Ctrl+D and Ctrl+d as one key.
					return mod + strings.ToLower(rest), nil
				}
				return mod + rest, nil
			}
		}
	}
	return "", fmt.Errorf("unknown key <%s>", name)
}

// teaNames are the Bubble Tea names of the special keys that a config
// from before the keymap can hold.
var teaNames = map[string]bool{
	"space": true, "enter": true, "tab": true, "backspace": true, "esc": true,
	"up": true, "down": true, "left": true, "right": true,
	"home": true, "end": true, "pgup": true, "pgdown": true,
}

// CheckKeys reports an error if s is not a valid key text, for example
// the key of a custom command. A Bubble Tea name such as "ctrl+t" or
// "enter" gets a hint with the keymap form.
func CheckKeys(s string) error {
	mod, rest, found := strings.Cut(s, "+")
	isMod := found && rest != "" && (mod == "ctrl" || mod == "alt" || mod == "shift")
	if isMod || teaNames[s] {
		return fmt.Errorf("%q is a Bubble Tea key name; use %q", s, DisplayKey(s))
	}
	_, err := parseKeys(s)
	return err
}

// build merges the user file over the default file.
func build(def, usr file) (*Keymap, []Problem) {
	leader, leaderLine := def.leader, def.leaderLine
	if usr.leader != "" {
		leader, leaderLine = usr.leader, usr.leaderLine
	}
	defs, users := resolve(def.entries, leader), resolve(usr.entries, leader)

	// A user binding replaces each default binding that conflicts with it.
	all := make([]entry, 0, len(defs)+len(users))
	for _, d := range defs {
		if !slices.ContainsFunc(users, func(u entry) bool { return conflict(d, u) }) {
			all = append(all, d)
		}
	}
	all = append(all, users...)

	var probs []Problem
	for i, a := range all {
		for _, b := range all[:i] {
			if !conflict(a, b) {
				continue
			}
			switch {
			case a.user && b.user:
				probs = append(probs, Problem{Line: a.line, Msg: fmt.Sprintf(
					"[%s] %q conflicts with %q on line %d: one starts with the other",
					tableName, a.text, b.text, b.line)})
			default:
				// Only a new leader key makes two default bindings conflict.
				probs = append(probs, Problem{Line: leaderLine, Msg: fmt.Sprintf(
					"the leader %q makes the default bindings %q and %q conflict",
					leader, a.text, b.text)})
			}
		}
	}
	if len(probs) > 0 {
		return nil, probs
	}
	km := &Keymap{leader: leader, bind: map[string]Action{}}
	for _, e := range all {
		km.bind[seqKey(e.keys)] = e.action
	}
	return km, nil
}

// resolve replaces the leader token of each entry with the leader key.
func resolve(list []entry, leader string) []entry {
	out := make([]entry, 0, len(list))
	for _, e := range list {
		e.keys = resolveKeys(e.keys, leader)
		out = append(out, e)
	}
	return out
}

// resolveKeys returns a copy of keys with the leader key in place of the
// leader token.
func resolveKeys(keys []string, leader string) []string {
	keys = slices.Clone(keys)
	for i, k := range keys {
		if k == leaderTok {
			keys[i] = leader
		}
	}
	return keys
}

// conflict reports whether the keys of a start with the keys of b, or the
// keys of b start with the keys of a. Two such bindings cannot both work:
// the engine cannot know if the shorter sequence is complete.
func conflict(a, b entry) bool {
	n := min(len(a.keys), len(b.keys))
	return slices.Equal(a.keys[:n], b.keys[:n])
}

// Command is the name and the key text of one custom command.
type Command struct {
	Name string
	Keys string
}

// WithCommands returns a copy of the keymap with a binding for each command
// that has keys. The action of a command is CustomAction(name). It returns
// an error if the keys of a command are not valid, or conflict with a
// binding or with the keys of another command by the rule of the keymap
// file: the keys of one start with the keys of the other.
func (k *Keymap) WithCommands(cmds []Command) (*Keymap, error) {
	out := &Keymap{leader: k.leader, bind: make(map[string]Action, len(k.bind)+len(cmds))}
	for seq, a := range k.bind {
		out.bind[seq] = a
	}
	var added []entry
	for _, c := range cmds {
		if c.Keys == "" {
			continue
		}
		if err := CheckKeys(c.Keys); err != nil {
			return nil, fmt.Errorf("command %s: key %q: %w", c.Name, c.Keys, err)
		}
		keys, _ := parseKeys(c.Keys)
		e := entry{keys: resolveKeys(keys, k.leader), text: c.Keys, action: CustomAction(c.Name)}
		for seq, a := range k.bind {
			if conflict(e, entry{keys: strings.Split(seq, " ")}) {
				return nil, fmt.Errorf("command %s: key %q conflicts with the binding %q (%s)", c.Name, c.Keys, k.display(seq), a)
			}
		}
		for _, o := range added {
			if conflict(e, o) {
				other, _ := o.action.Custom()
				return nil, fmt.Errorf("command %s: key %q conflicts with the key %q of command %s", c.Name, c.Keys, o.text, other)
			}
		}
		added = append(added, e)
		out.bind[seqKey(e.keys)] = e.action
	}
	return out, nil
}
