package keymap

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"testing"
)

// feed gives keys to e and returns the last result.
func feed(e *Engine, keys ...string) Result {
	var r Result
	for _, k := range keys {
		r = e.Feed(k)
	}
	return r
}

func TestGG(t *testing.T) {
	e := NewEngine(nil)
	r := e.Feed("g")
	if !r.Pending || r.Action != "" || !slices.Equal(e.Pending(), []string{"g"}) {
		t.Fatalf("g: %+v, pending %v", r, e.Pending())
	}
	if r = e.Feed("g"); r.Pending || r.Action != ActTop || len(e.Pending()) != 0 {
		t.Fatalf("gg: %+v, pending %v", r, e.Pending())
	}
	if r = e.Feed("G"); r.Action != ActBottom {
		t.Fatalf("G: %+v", r)
	}
	// A key that completes no sequence clears the prefix and does nothing.
	feed(&e, "g")
	if r = e.Feed("j"); r.Action != "" || r.Pending || len(e.Pending()) != 0 {
		t.Fatalf("gj: %+v", r)
	}
	if r = e.Feed("j"); r.Action != ActDown {
		t.Fatalf("j after gj: %+v", r)
	}
	// Esc clears the prefix.
	feed(&e, "g")
	if r = e.Feed("esc"); r.Action != "" || len(e.Pending()) != 0 {
		t.Fatalf("g esc: %+v", r)
	}
	if r = e.Feed("g"); !r.Pending {
		t.Fatalf("g after esc: %+v", r)
	}
	// A key with no binding and no prefix does nothing.
	e.Reset()
	if r = e.Feed("U"); r.Action != "" || r.Pending {
		t.Fatalf("U: %+v", r)
	}
}

func TestLeaderSequences(t *testing.T) {
	want := map[string]Action{
		"U": ActUpdateBranch, "R": ActRequestReview, "@": ActAssign, "f": ActRerunFailed,
		"F": ActRerunAll, "C": ActCIRuns, "l": ActLoad,
	}
	for key, a := range want {
		e := NewEngine(nil)
		if r := e.Feed("space"); !r.Pending {
			t.Fatalf("space: %+v", r)
		}
		if r := e.Feed(key); r.Action != a {
			t.Errorf("<leader>%s: %+v, want %q", key, r, a)
		}
	}
}

func TestTimeout(t *testing.T) {
	e := NewEngine(nil)
	e.Feed("space")
	if e.Popup() {
		t.Fatal("the popup shows before the timeout")
	}
	old := TimeoutMsg{id: e.id}
	if !e.Timeout(old) || !e.Popup() {
		t.Fatal("the popup does not show after the timeout")
	}
	if r := e.Feed("U"); r.Action != ActUpdateBranch || e.Popup() {
		t.Fatalf("the key after the popup: %+v, popup %v", r, e.Popup())
	}
	// A timer of an old prefix does nothing.
	e.Feed("space")
	if e.Timeout(old) || e.Popup() {
		t.Fatal("an old timer shows the popup")
	}
	// A timer for a prefix that is complete does nothing.
	cur := TimeoutMsg{id: e.id}
	e.Feed("l")
	if e.Timeout(cur) || e.Popup() {
		t.Fatal("a timer after the sequence shows the popup")
	}
	// Reset clears the popup.
	e.Feed("space")
	e.Timeout(TimeoutMsg{id: e.id})
	e.Reset()
	if e.Popup() || len(e.Pending()) != 0 {
		t.Fatal("Reset keeps the popup")
	}
	if e.Wait() == nil {
		t.Fatal("Wait gives no command")
	}
}

func TestEngineCopy(t *testing.T) {
	a := NewEngine(nil)
	a.Feed("g")
	b := a
	b.Feed("g")
	if !slices.Equal(a.Pending(), []string{"g"}) {
		t.Fatalf("a copy changed the pending prefix: %v", a.Pending())
	}
}

func TestKeysFor(t *testing.T) {
	km := Default()
	tests := []struct {
		a    Action
		want []string
	}{
		{ActDown, []string{"j", "<Down>"}},
		{ActTop, []string{"<Home>", "gg"}},
		{ActUpdateBranch, []string{"<Space>U"}},
		{ActHalfPageDown, []string{"<C-d>"}},
	}
	for _, tt := range tests {
		if got := km.KeysFor(tt.a); !slices.Equal(got, tt.want) {
			t.Errorf("KeysFor(%q) = %q, want %q", tt.a, got, tt.want)
		}
	}
	user, err := Parse("keymap.toml", []byte("leader = \",\"\n[normal]\n\"<C-a>\" = \"approve\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := user.KeysFor(ActUpdateBranch); !slices.Equal(got, []string{",U"}) {
		t.Errorf("user KeysFor(update_branch) = %q", got)
	}
	if got := user.KeysFor(ActApprove); !slices.Equal(got, []string{"A", "<C-a>"}) {
		t.Errorf("user KeysFor(approve) = %q", got)
	}
}

// unboundActions are the actions that default.toml does not bind.
var unboundActions = map[Action]bool{ActFocusLeft: true, ActFocusRight: true}

// TestActionText checks that each Act constant of keymap.go has a text in
// actionText, and that default.toml binds each action except
// unboundActions. The test reads the
// constants from the source file, so a new action without a help text
// fails it.
func TestActionText(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "keymap.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	bound := map[Action]bool{}
	for _, b := range Default().Bindings() {
		bound[b.Action] = true
	}
	n := 0
	for _, d := range f.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.CONST {
			continue
		}
		for _, sp := range g.Specs {
			vs := sp.(*ast.ValueSpec)
			if id, ok := vs.Type.(*ast.Ident); !ok || id.Name != "Action" {
				continue
			}
			for i, name := range vs.Names {
				lit := vs.Values[i].(*ast.BasicLit)
				a := Action(lit.Value[1 : len(lit.Value)-1])
				n++
				if text := a.Text(); text == string(a) || text == "" {
					t.Errorf("%s (%q) has no text in actionText", name.Name, a)
				}
				if bound[a] == unboundActions[a] {
					t.Errorf("default.toml binding of %s (%q): got %v, want %v", name.Name, a, bound[a], !unboundActions[a])
				}
			}
		}
	}
	if n != len(actionText) || n < 40 {
		t.Fatalf("found %d action constants and %d texts; the parse misses some", n, len(actionText))
	}
}

func TestBindings(t *testing.T) {
	got := Default().Bindings()
	if !slices.IsSortedFunc(got, func(a, b Binding) int { return strings.Compare(a.Keys, b.Keys) }) {
		t.Fatalf("Bindings() is not sorted by keys: %v", got)
	}
	for _, b := range []Binding{
		{"j", ActDown}, {"<Down>", ActDown}, {"gg", ActTop}, {"<C-d>", ActHalfPageDown},
		{"<S-Tab>", ActFocusPrev}, {"<leader>U", ActUpdateBranch}, {"za", ActToggleFold},
		{"J", ActNextItem}, {"K", ActPrevItem}, {"<PageDown>", ActPageDown}, {"l", ActNextTab}, {"<Right>", ActNextTab}, {"h", ActPrevTab},
		{"<Left>", ActPrevTab}, {"]", ActNextPR}, {"[", ActPrevPR}, {"}", ActNextSection}, {"{", ActPrevSection},
	} {
		if !slices.Contains(got, b) {
			t.Errorf("Bindings() has no %+v", b)
		}
	}
	km, err := Parse("keymap.toml", []byte("leader = \",\"\n\n[normal]\n\"R\" = \"reply\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	user := km.Bindings()
	for _, b := range []Binding{{"R", ActReply}, {"r", ActReply}, {"<leader>R", ActRequestReview}} {
		if !slices.Contains(user, b) {
			t.Errorf("user Bindings() has no %+v", b)
		}
	}
	for _, b := range user {
		if b.Keys == "," || strings.HasPrefix(b.Keys, "<Space>") {
			t.Errorf("the leader shows as a plain key: %+v", b)
		}
	}
}
