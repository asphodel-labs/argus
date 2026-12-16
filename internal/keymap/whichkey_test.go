package keymap

import (
	"bytes"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/teatest/v2"
)

func TestHints(t *testing.T) {
	e := NewEngine(nil)
	e.Feed("space")
	hints := e.Hints()
	if len(hints) != 8 {
		t.Fatalf("hints %+v, want 8", hints)
	}
	if hints[0].Key != "@" || hints[0].Text != "Assign users" {
		t.Fatalf("first hint %+v", hints[0])
	}
	km, err := Parse("keymap.toml", []byte("[normal]\n\"<leader>gx\" = \"open\"\n\"<leader>gy\" = \"copy_url\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	e = NewEngine(km)
	e.Feed("space")
	var group Hint
	for _, h := range e.Hints() {
		if h.Key == "g" {
			group = h
		}
	}
	if !group.Group || group.Text != "+2 more" {
		t.Fatalf("group hint %+v", group)
	}
	if e.PendingText() != "<Space>" {
		t.Fatalf("PendingText %q", e.PendingText())
	}
	e.Reset()
	if e.Hints() != nil {
		t.Fatal("hints without a prefix")
	}
}

func TestRenderWhichKeyWidth(t *testing.T) {
	e := NewEngine(nil)
	e.Feed("space")
	for _, w := range []int{20, 40, 80, 200} {
		out := RenderWhichKey(e.PendingText(), e.Hints(), w)
		for i, l := range strings.Split(out, "\n") {
			if n := ansi.StringWidth(l); n != w {
				t.Fatalf("width %d: line %d is %d cells: %q", w, i, n, ansi.Strip(l))
			}
		}
	}
}

// popupModel is a small Bubble Tea model that shows the which-key popup of
// an engine.
type popupModel struct {
	keys Engine
	w    int
}

func (m popupModel) Init() tea.Cmd { return nil }

func (m popupModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w = msg.Width
	case tea.KeyPressMsg:
		if r := m.keys.Feed(msg.String()); r.Pending {
			return m, m.keys.Wait()
		}
	case TimeoutMsg:
		m.keys.Timeout(msg)
	}
	return m, nil
}

func (m popupModel) View() tea.View {
	if !m.keys.Popup() {
		return tea.NewView("no popup")
	}
	return tea.NewView(RenderWhichKey(m.keys.PendingText(), m.keys.Hints(), m.w))
}

func TestWhichKeyGolden(t *testing.T) {
	tm := teatest.NewTestModel(t, popupModel{keys: NewEngine(nil)},
		teatest.WithInitialTermSize(80, 24),
		teatest.WithProgramOptions(
			tea.WithColorProfile(colorprofile.ANSI),
			tea.WithEnvironment([]string{"TERM=xterm-256color"}),
		))
	start := time.Now()
	tm.Send(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return bytes.Contains(b, []byte("Update the branch"))
	}, teatest.WithDuration(5*time.Second))
	if d := time.Since(start); d < WhichKeyDelay {
		t.Fatalf("the popup shows after %v, before %v", d, WhichKeyDelay)
	}
	if err := tm.Quit(); err != nil {
		t.Fatal(err)
	}
	final := tm.FinalModel(t, teatest.WithFinalTimeout(5*time.Second)).(popupModel)
	teatest.RequireEqualOutput(t, []byte(final.View().Content))
}
