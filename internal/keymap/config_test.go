package keymap

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDefaultLoads(t *testing.T) {
	km := Default()
	if km.Leader() != "space" {
		t.Fatalf("leader %q", km.Leader())
	}
	for keys, want := range map[string]Action{
		"ctrl+d": ActHalfPageDown, "home": ActTop, "pgdown": ActPageDown, "shift+tab": ActFocusPrev,
		"space U": ActUpdateBranch, "space l": ActLoad, "g g": ActTop, "z a": ActToggleFold, "w": ActToggleDiffWrap,
	} {
		if got, a := km.lookup(strings.Split(keys, " ")); got != matchExact || a != want {
			t.Errorf("%s: %v %q, want %q", keys, got, a, want)
		}
	}
	// The plain keys of the leader actions have no binding.
	for _, k := range []string{"U", "R", "@", "f", "F", "C"} {
		if got, _ := km.lookup([]string{k}); got != matchNone {
			t.Errorf("%s has a binding", k)
		}
	}
}

func TestLoadMissingFile(t *testing.T) {
	km, err := Load(filepath.Join(t.TempDir(), "keymap.toml"))
	if err != nil || km == nil {
		t.Fatalf("missing file: %v", err)
	}
}

func TestLoadUserOverride(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keymap.toml")
	body := `leader = ","

[normal]
"<leader>x" = "approve"
"g" = "top"
"<C-n>" = "down"
"<Up>" = "half_page_up"
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	km, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	e := NewEngine(km)
	if r := feed(&e, ",", "x"); r.Action != ActApprove {
		t.Fatalf(",x: %+v", r)
	}
	if r := feed(&e, ",", "U"); r.Action != ActUpdateBranch {
		t.Fatalf("the default leader bindings use the new leader: %+v", r)
	}
	if r := e.Feed("space"); r.Pending {
		t.Fatal("the old leader still waits")
	}
	// "g" replaces the default "gg", the key that starts with it.
	if r := e.Feed("g"); r.Action != ActTop || r.Pending {
		t.Fatalf("g: %+v", r)
	}
	if r := e.Feed("ctrl+n"); r.Action != ActDown {
		t.Fatalf("<C-n>: %+v", r)
	}
	// "<Up>" replaces the equal default key.
	if r := e.Feed("up"); r.Action != ActHalfPageUp {
		t.Fatalf("<Up>: %+v", r)
	}
	// The other defaults stay.
	if r := e.Feed("k"); r.Action != ActUp {
		t.Fatalf("k: %+v", r)
	}
}

// TestUserPrefixReplacesLonger checks the third part of the rule: a user
// binding replaces a default binding that the user keys start.
func TestUserPrefixReplacesLonger(t *testing.T) {
	km, err := Parse("keymap.toml", []byte("[normal]\n\"z\" = \"toggle_fold\"\n\"<leader>\" = \"help\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	e := NewEngine(km)
	if r := e.Feed("z"); r.Action != ActToggleFold || r.Pending {
		t.Fatalf("z: %+v", r)
	}
	if r := e.Feed("space"); r.Action != ActHelp || r.Pending {
		t.Fatalf("space: %+v", r)
	}
	if got := km.KeysFor(ActUpdateBranch); len(got) != 0 {
		t.Fatalf("update_branch keys %v, want none", got)
	}
}

// problems returns the problems of a ConfigError.
func problems(t *testing.T, err error) []Problem {
	t.Helper()
	var ce *ConfigError
	if !errors.As(err, &ce) {
		t.Fatalf("error %v is not a *ConfigError", err)
	}
	return ce.Problems
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		name string
		body string
		line int
		msg  string
	}{
		{"conflict", "[normal]\n\"x\" = \"up\"\n\"xy\" = \"down\"\n", 3, `"xy" conflicts with "x" on line 2`},
		{"conflict via leader", "[normal]\n\"<leader>\" = \"up\"\n\"<Space>q\" = \"down\"\n", 3, "conflicts with"},
		{"default conflict from the leader", "\n\nleader = \"j\"\n", 3, `the leader "j" makes the default bindings`},
		{"unknown action", "[normal]\n\n\"q\" = \"quit_now\"\n", 3, `unknown action "quit_now"`},
		{"custom action name", "[normal]\n\"q\" = \"custom:x\"\n", 2, `unknown action "custom:x"`},
		{"unknown table", "[normal]\n\"q\" = \"up\"\n\n[insert]\n\"q\" = \"up\"\n", 4, "unknown table [insert]; use [normal]"},
		{"array table", "[[normal]]\n", 1, "unknown table [[normal]]; use [normal]"},
		{"top-level binding", "\"q\" = \"up\"\n", 1, `unknown key "q"`},
		{"esc binding", "[normal]\n\"<Esc>\" = \"quit\"\n", 2, "<Esc> closes a dialog"},
		{"ctrl+c binding", "[normal]\n\n\"<C-c>\" = \"help\"\n", 3, "<C-c> always quits"},
		{"unknown key name", "[normal]\n\"<Foo>\" = \"up\"\n", 2, "unknown key <Foo>"},
		{"action not a string", "[normal]\n\"q\" = 1\n", 2, "must be a string"},
		{"dotted key", "[normal]\na.b = \"up\"\n", 2, "put the keys"},
		{"leader two keys", "leader = \"ab\"\n", 1, "leader must be one key"},
		{"leader not a string", "leader = 1\n", 1, "leader must be a string"},
		{"syntax error", "[normal]\n\"q\" = \n", 2, "toml:"},
		{"duplicate key", "[normal]\n\"q\" = \"up\"\n\"q\" = \"down\"\n", 3, "toml:"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse("keymap.toml", []byte(tt.body))
			if err == nil {
				t.Fatal("no error")
			}
			ps := problems(t, err)
			if len(ps) == 0 || ps[0].Line != tt.line || !strings.Contains(ps[0].Msg, tt.msg) {
				t.Fatalf("problems %+v; want line %d with %q", ps, tt.line, tt.msg)
			}
			if !strings.HasPrefix(err.Error(), "keymap: keymap.toml:") {
				t.Fatalf("error text %q has no file name", err)
			}
		})
	}
}

func TestParseReportsEachProblem(t *testing.T) {
	body := "[normal]\n\"q\" = \"nope\"\n\"w\" = \"nada\"\n"
	_, err := Parse("keymap.toml", []byte(body))
	ps := problems(t, err)
	if len(ps) != 2 || ps[0].Line != 2 || ps[1].Line != 3 {
		t.Fatalf("problems %+v", ps)
	}
	want := "keymap: keymap.toml:2: unknown action \"nope\" for \"q\"\nkeymap.toml:3: unknown action \"nada\" for \"w\""
	if err.Error() != want {
		t.Fatalf("error text:\n%s\nwant:\n%s", err, want)
	}
}

func TestParseKeys(t *testing.T) {
	tests := []struct {
		in   string
		want []string
	}{
		{"gg", []string{"g", "g"}},
		{"G", []string{"G"}},
		{"<leader>k", []string{leaderTok, "k"}},
		{"<Space>", []string{"space"}},
		{" ", []string{"space"}},
		{"<C-d>", []string{"ctrl+d"}},
		{"<C-D>", []string{"ctrl+d"}},
		{"<c-Space>", []string{"ctrl+space"}},
		{"<A-x>", []string{"alt+x"}},
		{"<M-Enter>", []string{"alt+enter"}},
		{"<CR><Tab><BS>", []string{"enter", "tab", "backspace"}},
		{"<Home><End><PageUp><PageDown>", []string{"home", "end", "pgup", "pgdown"}},
		{"<lt>", []string{"<"}},
		{"<", []string{"<"}},
		{"<>", []string{"<", ">"}},
		{"+", []string{"+"}},
		{"é", []string{"é"}},
		{"<S-Tab>", []string{"shift+tab"}},
		{"<s-left>", []string{"shift+left"}},
	}
	for _, tt := range tests {
		got, err := parseKeys(tt.in)
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("parseKeys(%q) = %q, %v; want %q", tt.in, got, err, tt.want)
		}
	}
	for _, bad := range []string{"", "<Esc>", "<esc>", "<C-c>", "<Nope>", "<C-ab>", "<S-x>", "<S-Space>", "\x01", "\xff"} {
		if _, err := parseKeys(bad); err == nil {
			t.Errorf("parseKeys(%q): no error", bad)
		}
	}
}

func TestDisplayKey(t *testing.T) {
	for in, want := range map[string]string{
		"space": "<Space>", "ctrl+d": "<C-d>", "alt+enter": "<A-Enter>", "g": "g", "<": "<lt>", "ctrl+space": "<C-Space>",
		"shift+tab": "<S-Tab>", "home": "<Home>", "end": "<End>", "pgup": "<PageUp>", "pgdown": "<PageDown>",
	} {
		if got := DisplayKey(in); got != want {
			t.Errorf("DisplayKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckKeys(t *testing.T) {
	for _, ok := range []string{"X", "S", "<C-t>", "<leader>x", "gx"} {
		if err := CheckKeys(ok); err != nil {
			t.Errorf("CheckKeys(%q): %v", ok, err)
		}
	}
	for in, want := range map[string]string{
		"ctrl+t": `"ctrl+t" is a Bubble Tea key name; use "<C-t>"`,
		"enter":  `"enter" is a Bubble Tea key name; use "<Enter>"`,
		"<Esc>":  "<Esc> closes a dialog",
		"<Nope>": "unknown key <Nope>",
	} {
		if err := CheckKeys(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("CheckKeys(%q) = %v, want %q", in, err, want)
		}
	}
}

func TestWithCommands(t *testing.T) {
	km, err := Default().WithCommands([]Command{{Name: "sync", Keys: "<leader>x"}, {Name: "plain", Keys: "X"}, {Name: "none"}})
	if err != nil {
		t.Fatal(err)
	}
	e := NewEngine(km)
	if r := feed(&e, "space", "x"); r.Action != CustomAction("sync") {
		t.Fatalf("<Space>x: %+v", r)
	}
	if r := e.Feed("X"); r.Action != CustomAction("plain") {
		t.Fatalf("X: %+v", r)
	}
	if name, ok := CustomAction("sync").Custom(); !ok || name != "sync" || CustomAction("sync").Text() != "sync" {
		t.Fatalf("custom action %q %v", name, ok)
	}
	if _, ok := Default().bind["X"]; ok {
		t.Fatal("WithCommands changed the source keymap")
	}

	for _, tt := range []struct {
		cmds []Command
		want string
	}{
		{[]Command{{Name: "s", Keys: "gg"}}, `command s: key "gg" conflicts with the binding "gg" (top)`},
		{[]Command{{Name: "s", Keys: "g"}}, `command s: key "g" conflicts with the binding "gg" (top)`},
		{[]Command{{Name: "s", Keys: "<leader>U"}}, `command s: key "<leader>U" conflicts with the binding "<leader>U" (update_branch)`},
		{[]Command{{Name: "s", Keys: "<Space>U"}}, `command s: key "<Space>U" conflicts with the binding "<leader>U" (update_branch)`},
		{[]Command{{Name: "s", Keys: "ctrl+t"}}, `command s: key "ctrl+t": "ctrl+t" is a Bubble Tea key name; use "<C-t>"`},
		{[]Command{{Name: "a", Keys: "X"}, {Name: "b", Keys: "XY"}}, `command b: key "XY" conflicts with the key "X" of command a`},
	} {
		_, err := Default().WithCommands(tt.cmds)
		if err == nil || err.Error() != tt.want {
			t.Errorf("WithCommands(%v) = %v, want %q", tt.cmds, err, tt.want)
		}
	}
}
