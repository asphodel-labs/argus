package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/charmbracelet/x/ansi"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/asphodel-labs/argus/internal/keymap"
	"github.com/asphodel-labs/argus/internal/model"
	"github.com/asphodel-labs/argus/internal/poller"
)

const waitTimeout = 3 * time.Second

type fakePoller struct {
	ch chan poller.Update

	mu       sync.Mutex
	refresh  int
	loadMore []poller.Scope
}

func newFakePoller() *fakePoller { return &fakePoller{ch: make(chan poller.Update, 8)} }

func (p *fakePoller) Updates() <-chan poller.Update { return p.ch }

func (p *fakePoller) RefreshNow() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.refresh++
}

func (p *fakePoller) LoadMore(s poller.Scope) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.loadMore = append(p.loadMore, s)
}

func (p *fakePoller) refreshCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.refresh
}

// fakeNotifier sends each snapshot to calls and returns err.
type fakeNotifier struct {
	calls chan *poller.Snapshot
	err   error
}

func (n *fakeNotifier) Process(_ context.Context, snap *poller.Snapshot) error {
	n.calls <- snap
	return n.err
}

// fakeDialog passes every key to the root model.
type fakeDialog struct{ unsent bool }

func (d *fakeDialog) Update(tea.KeyPressMsg) (Dialog, tea.Cmd, bool) { return d, nil, false }
func (d *fakeDialog) View(int) string                                { return "fake dialog" }
func (d *fakeDialog) Unsent() bool                                   { return d.unsent }

func testStyles(t *testing.T) Styles {
	t.Helper()
	st, err := NewStyles(nil)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func newTestProgram(t *testing.T, opts Options) *teatest.TestModel {
	t.Helper()
	opts.Styles = testStyles(t)
	return teatest.NewTestModel(t, mustNew(t, opts), teatest.WithInitialTermSize(100, 30))
}

func key(s string) tea.KeyPressMsg {
	switch s {
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "shift+tab":
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	case "ctrl+r":
		return tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl}
	case "ctrl+d":
		return tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl}
	case "ctrl+u":
		return tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "home":
		return tea.KeyPressMsg{Code: tea.KeyHome}
	case "end":
		return tea.KeyPressMsg{Code: tea.KeyEnd}
	case "pgup":
		return tea.KeyPressMsg{Code: tea.KeyPgUp}
	case "pgdown":
		return tea.KeyPressMsg{Code: tea.KeyPgDown}
	case "ctrl+a":
		return tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl}
	}
	r := []rune(s)[0]
	return tea.KeyPressMsg{Code: r, Text: s}
}

func waitForText(t *testing.T, tm *teatest.TestModel, texts ...string) {
	t.Helper()
	teatest.WaitFor(t, tm.Output(), func(out []byte) bool {
		// The renderer can put escape codes inside a text, for example the
		// insert mode codes when it changes part of a line.
		plain := []byte(ansi.Strip(string(out)))
		for _, s := range texts {
			if !bytes.Contains(plain, []byte(s)) {
				return false
			}
		}
		return true
	}, teatest.WithDuration(waitTimeout), teatest.WithCheckInterval(10*time.Millisecond))
}

func finalModel(t *testing.T, tm *teatest.TestModel) *Model {
	t.Helper()
	m, ok := tm.FinalModel(t, teatest.WithFinalTimeout(waitTimeout)).(*Model)
	if !ok {
		t.Fatal("final model is not *Model")
	}
	return m
}

func TestFocusSwitch(t *testing.T) {
	tm := newTestProgram(t, Options{})
	for _, k := range []string{"tab", "tab", "l", "h", "l"} {
		tm.Send(key(k))
	}
	// The help overlay names the focused pane.
	tm.Send(key("?"))
	waitForText(t, tm, "Detail pane", "Next detail tab")
	tm.Send(key("q"))
	if got := finalModel(t, tm).Focus(); got != FocusDetail {
		t.Fatalf("focus = %v, want detail", got)
	}
}

func TestFocusKeys(t *testing.T) {
	m := mustNew(t, Options{Styles: testStyles(t)})
	steps := []struct {
		key  string
		want Focus
		tab  detailTab
	}{
		{"tab", FocusDetail, tabOverview},
		{"tab", FocusList, tabOverview},
		{"left", FocusList, tabOverview},
		{"l", FocusDetail, tabOverview},
		{"l", FocusDetail, tabDiscussions},
		{"l", FocusDetail, tabCI},
		{"right", FocusDetail, tabCI},
		{"shift+tab", FocusList, tabCI},
		{"h", FocusList, tabCI},
		{"right", FocusDetail, tabCI},
		{"h", FocusDetail, tabDiscussions},
		{"left", FocusDetail, tabOverview},
		{"right", FocusDetail, tabDiscussions},
		{"h", FocusDetail, tabOverview},
		{"left", FocusList, tabOverview},
	}
	for i, s := range steps {
		m.Update(key(s.key))
		if m.Focus() != s.want || m.detail.tab != s.tab {
			t.Fatalf("step %d (%s): focus %v tab %v, want %v %v", i, s.key, m.Focus(), m.detail.tab, s.want, s.tab)
		}
	}
}

func TestHelpOverlay(t *testing.T) {
	tm := newTestProgram(t, Options{})
	tm.Send(key("?"))
	waitForText(t, tm, "List pane", "Hide approved PRs", "Global")
	// tab moves the focus under the overlay, and the help follows the focus.
	tm.Send(key("tab"))
	waitForText(t, tm, "Detail pane")
	tm.Send(key("esc"))
	tm.Send(key("q"))
	m := finalModel(t, tm)
	if m.HelpVisible() {
		t.Fatal("help is visible after esc")
	}
	if m.Focus() != FocusDetail {
		t.Fatalf("focus = %v, want detail", m.Focus())
	}
}

func TestHelpToggle(t *testing.T) {
	m := mustNew(t, Options{Styles: testStyles(t)})
	m.Update(key("?"))
	if !m.HelpVisible() {
		t.Fatal("help is not visible after ?")
	}
	if v := m.View().Content; !strings.Contains(v, "Hide approved PRs") {
		t.Fatalf("help view has no list bindings:\n%s", v)
	}
	m.Update(key("?"))
	if m.HelpVisible() {
		t.Fatal("help is visible after the second ?")
	}
}

func TestQuitConfirmationWithUnsentText(t *testing.T) {
	tm := newTestProgram(t, Options{})
	tm.Send(PushDialogMsg{Dialog: &fakeDialog{unsent: true}})
	waitForText(t, tm, "fake dialog")

	tm.Send(key("q"))
	waitForText(t, tm, "Quit and drop the text?")
	tm.Send(key("n"))
	waitForText(t, tm, "fake dialog")

	tm.Send(key("ctrl+c"))
	waitForText(t, tm, "Quit and drop the text?")
	tm.Send(key("y"))
	m := finalModel(t, tm)
	if m.Dialogs() != 2 {
		t.Fatalf("dialogs = %d, want 2 (the dialog and the confirmation)", m.Dialogs())
	}
}

func TestQuitWithoutUnsentText(t *testing.T) {
	tm := newTestProgram(t, Options{})
	tm.Send(PushDialogMsg{Dialog: &fakeDialog{}})
	waitForText(t, tm, "fake dialog")
	tm.Send(key("q"))
	if m := finalModel(t, tm); m.Dialogs() != 1 {
		t.Fatalf("dialogs = %d, want 1: no confirmation", m.Dialogs())
	}
}

func TestQuitConfirmationKeys(t *testing.T) {
	m := mustNew(t, Options{Styles: testStyles(t)})
	m.Update(PushDialogMsg{Dialog: &fakeDialog{unsent: true}})
	if _, cmd := m.Update(key("q")); cmd != nil {
		t.Fatal("q with unsent text returned a command, want the confirmation")
	}
	if m.Dialogs() != 2 {
		t.Fatalf("dialogs = %d, want 2", m.Dialogs())
	}
	// A second q in the confirmation closes it.
	_, cmd := m.Update(key("q"))
	m.Update(cmd())
	if m.Dialogs() != 1 {
		t.Fatalf("dialogs = %d after q in the confirmation, want 1", m.Dialogs())
	}
	// esc with no handled key closes the top dialog.
	m.Update(key("esc"))
	if m.Dialogs() != 0 {
		t.Fatalf("dialogs = %d after esc, want 0", m.Dialogs())
	}
	if _, cmd := m.Update(key("q")); cmd == nil {
		t.Fatal("q with no dialog returned no command, want quit")
	} else if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("q with no dialog did not quit")
	}
}

func TestDialogBlocksPaneKeys(t *testing.T) {
	m := mustNew(t, Options{Styles: testStyles(t)})
	m.Update(PushDialogMsg{Dialog: &fakeDialog{}})
	m.Update(key("tab"))
	m.Update(key("?"))
	if m.Focus() != FocusList || m.HelpVisible() {
		t.Fatal("pane keys work under a dialog")
	}
	m.Update(CloseDialogMsg{})
	if m.Dialogs() != 0 {
		t.Fatalf("dialogs = %d after CloseDialogMsg, want 0", m.Dialogs())
	}
}

func testSnapshot(at time.Time, n int) *poller.Snapshot {
	prs := make([]model.PR, n)
	return &poller.Snapshot{
		RefreshedAt: at,
		Sections:    []poller.Section{{Scope: poller.Scope{Kind: poller.ScopeMine}, PRs: prs, Total: n}},
	}
}

func TestPollerSnapshotRunsNotifier(t *testing.T) {
	p := newFakePoller()
	n := &fakeNotifier{calls: make(chan *poller.Snapshot, 4)}
	tm := newTestProgram(t, Options{Poller: p, Notifier: n})

	at := time.Date(2026, 11, 16, 14, 5, 0, 0, time.Local)
	snap := testSnapshot(at, 3)
	p.ch <- poller.Update{Snapshot: snap}
	select {
	case got := <-n.calls:
		if got != snap {
			t.Fatal("notifier got a different snapshot")
		}
	case <-time.After(waitTimeout):
		t.Fatal("notifier was not called")
	}
	waitForText(t, tm, "refreshed 14:05", "My PRs")

	p.ch <- poller.Update{Err: errors.New("search: HTTP 502")}
	waitForText(t, tm, "refresh failed: search: HTTP 502")

	tm.Send(key("q"))
	m := finalModel(t, tm)
	if m.Snapshot() != snap {
		t.Fatal("an error replaced the last snapshot")
	}
	if m.Status().Err == nil {
		t.Fatal("status bar has no refresh error")
	}
	select {
	case <-n.calls:
		t.Fatal("notifier was called for an error update")
	default:
	}
}

func TestPollerClosedChannel(t *testing.T) {
	p := newFakePoller()
	close(p.ch)
	m := mustNew(t, Options{Poller: p, Styles: testStyles(t)})
	if msg := m.Init()(); msg != (pollerClosedMsg{}) {
		t.Fatalf("Init command returned %T, want pollerClosedMsg", msg)
	}
	if _, cmd := m.Update(pollerClosedMsg{}); cmd != nil {
		t.Fatal("closed channel returned a command")
	}
}

func TestNotifierRunsInOrderOneAtATime(t *testing.T) {
	p := newFakePoller()
	n := &fakeNotifier{calls: make(chan *poller.Snapshot, 4)}
	m := mustNew(t, Options{Poller: p, Notifier: n, Styles: testStyles(t)})

	s1, s2, s3 := testSnapshot(time.Now(), 1), testSnapshot(time.Now(), 2), testSnapshot(time.Now(), 3)
	m.Update(pollerMsg{Snapshot: s1})
	if !m.notifying {
		t.Fatal("first snapshot did not start the notifier")
	}
	m.Update(pollerMsg{Snapshot: s2})
	m.Update(pollerMsg{Snapshot: s3})
	if m.pendingNotify != s3 {
		t.Fatal("the newest snapshot does not wait for the running call")
	}

	_, cmd := m.Update(notifyDoneMsg{})
	if cmd == nil || !m.notifying || m.pendingNotify != nil {
		t.Fatal("done did not start the waiting snapshot")
	}
	if msg := cmd(); msg != (notifyDoneMsg{}) {
		t.Fatalf("command returned %#v, want notifyDoneMsg", msg)
	}
	if got := <-n.calls; got != s3 {
		t.Fatal("notifier did not get the newest snapshot")
	}
	m.Update(notifyDoneMsg{})
	if m.notifying {
		t.Fatal("notifier still runs after the last done")
	}
}

func TestNotifierErrorShowsMessage(t *testing.T) {
	m := mustNew(t, Options{Notifier: &fakeNotifier{}, Styles: testStyles(t)})
	m.notifying = true
	m.Update(notifyDoneMsg{err: errors.New("write seen state: disk full")})
	if got := m.Status().Message(); got != "notify: write seen state: disk full" {
		t.Fatalf("message = %q", got)
	}
}

// TestNotifierJoinedErrorShowsAll checks that the status bar shows each
// error of a joined notifier error, not only the first one.
func TestNotifierJoinedErrorShowsAll(t *testing.T) {
	m := mustNew(t, Options{Notifier: &fakeNotifier{}, Styles: testStyles(t)})
	m.notifying = true
	desktop := errors.Join(errors.New("agtermctl notify: exit 1: no session"), errors.New("agtermctl notify: exit 1: gone"))
	hook := errors.New("stats hook: exit code 2: line one\nline two")
	m.Update(notifyDoneMsg{err: errors.Join(desktop, hook)})
	want := "notify: agtermctl notify: exit 1: no session; agtermctl notify: exit 1: gone; stats hook: exit code 2: line one"
	if got := m.Status().Message(); got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
}

func TestNotifiers(t *testing.T) {
	errA, errB := errors.New("a failed"), errors.New("b failed")
	a := &fakeNotifier{calls: make(chan *poller.Snapshot, 1), err: errA}
	b := &fakeNotifier{calls: make(chan *poller.Snapshot, 1), err: errB}
	snap := &poller.Snapshot{}
	err := Notifiers{a, b}.Process(context.Background(), snap)
	if got := <-a.calls; got != snap {
		t.Fatal("first notifier got a different snapshot")
	}
	if got := <-b.calls; got != snap {
		t.Fatal("second notifier got a different snapshot")
	}
	if !errors.Is(err, errA) || !errors.Is(err, errB) {
		t.Fatalf("error = %v, want both errors", err)
	}
}

func TestNotifiersNoError(t *testing.T) {
	a := &fakeNotifier{calls: make(chan *poller.Snapshot, 1)}
	if err := (Notifiers{a}).Process(context.Background(), &poller.Snapshot{}); err != nil {
		t.Fatalf("error = %v, want nil", err)
	}
}

func TestRefreshKey(t *testing.T) {
	p := newFakePoller()
	m := mustNew(t, Options{Poller: p, Styles: testStyles(t)})
	_, cmd := m.Update(key("ctrl+r"))
	if p.refreshCount() != 1 {
		t.Fatalf("RefreshNow calls = %d, want 1", p.refreshCount())
	}
	if cmd == nil || m.Status().Message() != "refresh requested" {
		t.Fatal("ctrl+r shows no message")
	}
}

func TestViewFitsSize(t *testing.T) {
	for _, size := range [][2]int{{90, 20}, {60, 12}, {160, 40}} {
		w, h := size[0], size[1]
		m := mustNew(t, Options{Poller: newFakePoller(), Styles: testStyles(t)})
		m.Update(tea.WindowSizeMsg{Width: w, Height: h})
		m.Update(pollerMsg{Snapshot: testSnapshot(time.Now(), 2)})
		for _, view := range []string{"panes", "help"} {
			if view == "help" {
				m.Update(key("?"))
			}
			lines := strings.Split(m.View().Content, "\n")
			if len(lines) != h {
				t.Fatalf("%dx%d %s: view has %d lines, want %d", w, h, view, len(lines), h)
			}
			for i, l := range lines {
				if lw := lipgloss.Width(l); lw > w {
					t.Fatalf("%dx%d %s: line %d has width %d", w, h, view, i, lw)
				}
			}
		}
	}
}

// mustNew returns New(opts) and stops the test on an error.
func mustNew(t *testing.T, opts Options) *Model {
	t.Helper()
	m, err := New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return m
}

func TestActionSuccessRequestsRefresh(t *testing.T) {
	cases := []struct {
		name    string
		refresh bool
		err     error
		want    int
	}{
		{name: "refresh action succeeds", refresh: true, want: 1},
		{name: "refresh action fails", refresh: true, err: errors.New("boom"), want: 0},
		{name: "action without refresh", refresh: false, want: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := newFakePoller()
			m := mustNew(t, Options{Poller: p, Styles: testStyles(t)})
			m.Update(actionDoneMsg{prID: "PR_1", desc: "mark o/r#1 ready", refresh: tc.refresh, err: tc.err})
			if got := p.refreshCount(); got != tc.want {
				t.Fatalf("RefreshNow calls = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestWhichKeyPopupAfterDelay(t *testing.T) {
	m := mustNew(t, Options{Styles: testStyles(t)})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	start := time.Now()
	_, cmd := m.Update(key("space"))
	if m.keys.Popup() || strings.Contains(m.View().Content, "Update the branch") {
		t.Fatal("the popup shows before the delay")
	}
	msg := cmd()
	if d := time.Since(start); d < keymap.WhichKeyDelay {
		t.Fatalf("the timer ends after %v, before %v", d, keymap.WhichKeyDelay)
	}
	if _, ok := msg.(keymap.TimeoutMsg); !ok {
		t.Fatalf("timer message %T, want keymap.TimeoutMsg", msg)
	}
	m.Update(msg)
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"<Space>", "U → Update the branch", "l → Load the PR, stay in the list"} {
		if !strings.Contains(view, want) {
			t.Fatalf("view has no %q:\n%s", want, view)
		}
	}
	if lines := strings.Split(m.View().Content, "\n"); len(lines) != 30 {
		t.Fatalf("view has %d lines with the popup, want 30", len(lines))
	}
	m.Update(key("esc"))
	if m.keys.Popup() || len(m.keys.Pending()) != 0 {
		t.Fatal("esc keeps the prefix")
	}
	// A key that completes no sequence clears the prefix and does nothing.
	m.Update(key("space"))
	m.Update(key("j"))
	if len(m.keys.Pending()) != 0 || m.list.cursor != 0 {
		t.Fatalf("pending %v, cursor %d after <Space>j", m.keys.Pending(), m.list.cursor)
	}
}

func TestPlainLeaderKeysDoNothing(t *testing.T) {
	env := newActionModel(t, actionPR())
	for _, k := range []string{"U", "R", "@", "f", "F", "C"} {
		env.press(k)
		if env.m.Dialogs() != 0 || len(env.gh.Calls()) != 0 || env.m.Status().Message() != "" {
			t.Fatalf("%s: dialogs %d, calls %v, message %q", k, env.m.Dialogs(), env.gh.Calls(), env.m.Status().Message())
		}
	}
	env.press("space", "U")
	if _, ok := env.m.topDialog().(*updateDialog); !ok {
		t.Fatalf("<Space>U opened %T, want the update dialog", env.m.topDialog())
	}
}

func TestUserKeymapChangesKeysAndHelp(t *testing.T) {
	km, err := keymap.Parse("keymap.toml", []byte("[normal]\n\"<C-a>\" = \"approve\"\n\"A\" = \"help\"\n\"U\" = \"update_branch\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	m := mustNew(t, Options{Keymap: km, Styles: testStyles(t)})
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 50})
	m.Update(key("A"))
	if !m.HelpVisible() {
		t.Fatal("A does not show the help")
	}
	lines := map[string]string{}
	for _, sec := range m.helpSections() {
		for _, l := range sec.Lines {
			lines[l.Desc] = l.Keys
		}
	}
	for desc, want := range map[string]string{
		"Approve": "<C-a>", "Show the key help": "? A", "Update the branch": "U <Space>U",
	} {
		if lines[desc] != want {
			t.Errorf("help keys of %q = %q, want %q", desc, lines[desc], want)
		}
	}
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "<C-a>") {
		t.Fatalf("help view has no <C-a>:\n%s", view)
	}
}

// recordDialog handles each key and records it.
type recordDialog struct{ keys []string }

func (d *recordDialog) Update(msg tea.KeyPressMsg) (Dialog, tea.Cmd, bool) {
	d.keys = append(d.keys, msg.String())
	return d, nil, true
}
func (d *recordDialog) View(int) string { return "record dialog" }
func (d *recordDialog) Unsent() bool    { return false }

func TestDialogGetsKeysBeforeKeymap(t *testing.T) {
	m := newListModel(t)
	m.Update(key("space"))
	if len(m.keys.Pending()) != 1 {
		t.Fatal("space is not a prefix")
	}
	d := &recordDialog{}
	m.Update(PushDialogMsg{Dialog: d})
	if len(m.keys.Pending()) != 0 || m.keys.Popup() {
		t.Fatal("a dialog that opens keeps the prefix")
	}
	sendKeys(m, "j", "space", "g", "q", "?")
	if got := strings.Join(d.keys, " "); got != "j space g q ?" {
		t.Fatalf("dialog keys %q", got)
	}
	if m.list.cursor != 0 || len(m.keys.Pending()) != 0 || m.HelpVisible() {
		t.Fatalf("the keymap got a key: cursor %d, pending %v", m.list.cursor, m.keys.Pending())
	}
}

func TestPaneKeysOfBothPanes(t *testing.T) {
	m := newListModel(t)
	steps := []struct {
		key  string
		want Focus
	}{
		{"tab", FocusDetail}, {"shift+tab", FocusList}, {"l", FocusDetail}, {"h", FocusList},
	}
	for _, s := range steps {
		sendKeys(m, s.key)
		if m.Focus() != s.want {
			t.Fatalf("%s: focus %v, want %v", s.key, m.Focus(), s.want)
		}
	}
	for _, f := range []Focus{FocusList, FocusDetail} {
		m.focus = f
		sendKeys(m, "?")
		if !m.HelpVisible() {
			t.Fatalf("focus %v: ? shows no help", f)
		}
		want := map[Focus]string{FocusList: "List pane", FocusDetail: "Detail pane"}[f]
		if title := m.helpSections()[0].Title; title != want {
			t.Fatalf("focus %v: help title %q", f, title)
		}
		sendKeys(m, "?")
		_, cmd := m.Update(key("/"))
		m.Update(cmd())
		if _, ok := m.topDialog().(*finder); !ok {
			t.Fatalf("focus %v: / opened %T, want the finder", f, m.topDialog())
		}
		sendKeys(m, "esc")
	}
}

// changedSnapshot is a single-PR refresh: the RefreshedAt of detailSnapshot
// and the changed PR IDs.
func changedSnapshot(changed []string, prs ...model.PR) *poller.Snapshot {
	s := detailSnapshot(prs...)
	s.Changed = changed
	return s
}

func TestPollerChangedSnapshotMarksAndReloadsShownPR(t *testing.T) {
	a := testPR("A", "acme/api", 1, "First", "alice")
	b := testPR("B", "acme/api", 2, "Second", "bob")
	det := &fakeDetailer{prs: map[string]model.PR{"A": a, "B": b}}
	m := newPolledModel(t, det, detailSnapshot(a, b))
	press(m, "j", "j", "j")
	a2, b2 := commented(a, "carol"), commented(b, "carol")
	a2.Title = "First, changed"
	det.prs["A"] = a2
	poll(m, changedSnapshot([]string{"A"}, a2, b))
	det.prs["B"] = b2
	poll(m, changedSnapshot([]string{"B"}, a2, b2))
	if !m.list.marks["A"].Activity || !m.list.marks["B"].Activity {
		t.Errorf("marks %v, want Activity on A and B", m.list.marks)
	}
	if fmt.Sprint(det.calls) != "[A B A B]" || m.detail.cache["A"].pr.Title != a2.Title || m.detail.sel.ID != "B" {
		t.Errorf("calls %v, cached title %q, shown %s", det.calls, m.detail.cache["A"].pr.Title, m.detail.sel.ID)
	}
	if m.status.LastRefresh != listNow {
		t.Errorf("LastRefresh = %v, want the RefreshedAt of the full refresh", m.status.LastRefresh)
	}
}

// TestPollerChangedSnapshotRunsNotifier checks that a single-PR refresh
// goes to the notifier as a full refresh does.
func TestPollerChangedSnapshotRunsNotifier(t *testing.T) {
	p := newFakePoller()
	n := &fakeNotifier{calls: make(chan *poller.Snapshot, 4)}
	tm := newTestProgram(t, Options{Poller: p, Notifier: n})

	at := time.Date(2026, 11, 16, 14, 5, 0, 0, time.Local)
	first := testSnapshot(at, 1)
	first.Sections[0].PRs[0].ID = "A"
	changed := testSnapshot(at, 1)
	changed.Sections[0].PRs[0].ID = "A"
	changed.Changed = []string{"A"}
	for _, snap := range []*poller.Snapshot{first, changed} {
		p.ch <- poller.Update{Snapshot: snap}
		select {
		case got := <-n.calls:
			if got != snap {
				t.Fatal("notifier got a different snapshot")
			}
		case <-time.After(waitTimeout):
			t.Fatal("notifier was not called")
		}
	}
	tm.Send(key("q"))
	if m := finalModel(t, tm); m.Snapshot() != changed {
		t.Fatal("the model does not hold the single-PR snapshot")
	}
}

func TestOverviewChangesNavigation(t *testing.T) {
	a, det := overviewFixture()
	b := testPR("B", "acme/api", 2, "Second", "alice")
	det.prs["B"] = b
	m := newDetailModel(t, det, fixedNow, detailSnapshot(a, b))
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 10})
	press(m, "j", "j", "enter")
	d := &m.detail
	d.layout()
	last := len(d.lines) - d.height
	if last <= d.height || m.Focus() != FocusDetail {
		t.Fatal(overviewLines(m))
	}
	for _, step := range []struct {
		keys []string
		want int
	}{
		{[]string{"ctrl+d"}, d.height / 2}, {[]string{"ctrl+u"}, 0}, {[]string{"pgdown"}, d.height}, {[]string{"pgup"}, 0}, {[]string{"G"}, last}, {[]string{"g", "g"}, 0},
	} {
		press(m, step.keys...)
		if d.offset != step.want || selectedID(t, m) != "A" || step.want == last && !strings.Contains(detailText(m), "+xxx") {
			t.Fatalf("%v offset %d: %s", step.keys, d.offset, detailText(m))
		}
	}
	press(m, "j")
	if selectedID(t, m) != "A" || d.offset != 1 || m.Focus() != FocusDetail {
		t.Fatal("j did not scroll Overview")
	}
	press(m, "k")
	if selectedID(t, m) != "A" || d.offset != 0 || len(det.requests) != 1 {
		t.Fatal(det.requests)
	}
	for _, tab := range []detailTab{tabDiscussions, tabCI} {
		press(m, "l")
		got := overviewLines(m)
		e := d.cache["A"]
		e.pr.ChangeTotals = nil
		d.cache["A"] = e
		d.dirty = true
		if d.tab != tab || got != overviewLines(m) || strings.Contains(got, "Changes") {
			t.Fatal(got)
		}
		e.pr.ChangeTotals = a.ChangeTotals
		d.cache["A"] = e
	}
}

func TestOverviewChangesQueue(t *testing.T) {
	a, det := overviewFixture()
	b := testPR("B", "acme/api", 2, "Second", "alice")
	b.ChangeTotals = a.ChangeTotals
	det.prs["B"] = b
	det.files[2] = []model.ChangedFile{{Filename: "second.go"}}
	m := newDetailModel(t, det, fixedNow, detailSnapshot(a, b))
	_, first := m.Update(m.openPR(a)())
	_, second := m.Update(m.openPR(b)())
	if len(m.detail.running) != 2 || m.syncDetail() != nil {
		t.Fatal("files did not retain both queue slots")
	}
	run(m, second)
	run(m, first)
	if got := overviewLines(m); !strings.Contains(got, "second.go") || strings.Contains(got, "file.go") {
		t.Fatal(got)
	}
	run(m, m.openPR(a))
	m.Update(tea.WindowSizeMsg{Width: 125, Height: 30})
	run(m, m.syncDetail())
	if got := overviewLines(m); !strings.Contains(got, "file.go") || len(det.requests) != 2 || det.callCount() != 2 {
		t.Fatal(got, det.requests)
	}
	for _, force := range []bool{false, true} {
		_, pending := m.Update(m.refreshDetail("A")())
		stale := pending()
		if force {
			run(m, m.refreshDetail("A"))
		} else {
			a.UpdatedAt = a.UpdatedAt.Add(time.Minute)
			det.prs["A"] = a
			m.list.setSnapshot(detailSnapshot(a, b))
			run(m, m.syncDetail())
		}
		_, next := m.Update(stale)
		if next == nil || m.detail.cache["A"].changes != nil {
			t.Fatal("accepted obsolete files")
		}
		det.files[1] = []model.ChangedFile{{Filename: "fresh.go"}}
		run(m, next)
		if got := overviewLines(m); !strings.Contains(got, "fresh.go") || !m.detail.cache["A"].summary.matches(a) {
			t.Fatal(got)
		}
	}
	if len(det.requests) != 6 || det.callCount() != 6 {
		t.Fatal(det.requests, det.calls)
	}
}

func TestPaneNavigationWorkflow(t *testing.T) {
	a, det := overviewFixture()
	p := reviewPR()
	p.ChangeTotals = a.ChangeTotals
	det.files[p.Number] = det.files[a.Number]
	det.prs[p.ID] = p
	next := testPR("B", "acme/api", 8, "Next", "alice")
	m := newDetailModel(t, det, fixedNow, detailSnapshot(a, p, next))
	det.prs[next.ID] = next
	reviewer := &fakeReviewer{}
	env := &actionEnv{m: m, gh: &fakeGitHub{}}
	m.github, m.reviewer = env.gh, reviewer
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 12})
	env.press("j", "down", "j", "right", "G")
	if selectedID(t, m) != p.ID || !strings.Contains(detailText(m), "+xxx") {
		t.Fatal(detailText(m))
	}
	env.press("v")
	wantCalls(t, reviewer.Calls(), `Prepare PR_1 abc123 main "PR body"`, "Open PR_1 mb1")
	if !strings.Contains(env.dialogText(), "Approve acme/api#7?") {
		t.Fatal(env.dialogText())
	}
	env.press("esc", "l", "J", "enter")
	if !strings.Contains(detailText(m), "second") || !strings.HasPrefix(headerLine(t, m, "a.go"), "›▾") {
		t.Fatal(detailText(m))
	}
	env.press("r")
	env.typeText("jkJKhl[]")
	env.send(ctrlS)
	env.press("A")
	env.typeText("]J")
	env.send(ctrlS)
	wantCalls(t, env.gh.Calls(), "ReplyToThread T1 jkJKhl[]", "Approve PR_1 ]J ")
	env.press("]")
	if pr, ok := m.Opened(); !ok || pr.ID != next.ID || m.focus != FocusDetail || m.detail.tab != tabDiscussions {
		t.Fatalf("opened %s focus %v tab %v", pr.ID, m.focus, m.detail.tab)
	}
}

func TestPaneMotions(t *testing.T) {
	for tab := tabOverview; tab < tabCount; tab++ {
		a := longThreadPR()
		a.Body = strings.Repeat("description ", 500)
		a.Checks = make([]model.Check, 24)
		b := testPR("B", "acme/api", 2, "Second", "bob")
		det := &fakeDetailer{prs: map[string]model.PR{a.ID: a, b.ID: b}}
		m := newDetailModel(t, det, fixedNow, detailSnapshot(a, b))
		m.Update(tea.WindowSizeMsg{Width: 160, Height: 10})
		d := &m.detail
		d.setTab(tab)
		press(m, "j", "j")
		for _, step := range []struct{ k, id string }{{"down", b.ID}, {"up", a.ID}, {"j", b.ID}, {"k", a.ID}} {
			press(m, step.k)
			if pr, ok := m.Opened(); !ok || pr.ID != step.id || selectedID(t, m) != step.id || m.focus != FocusList || d.tab != tab {
				t.Fatalf("tab %v %s opened %s", tab, step.k, pr.ID)
			}
		}
		press(m, "J", "K", "right")
		if d.cur != -1 || d.offset != 0 || det.callCount() != 2 {
			t.Fatalf("tab %v cur %d offset %d loads %d", tab, d.cur, d.offset, det.callCount())
		}
		if tab == tabDiscussions {
			openAll(m)
		}
		d.layout()
		end := len(d.lines) - d.height
		if end < 2 {
			t.Fatalf("tab %v too short", tab)
		}
		back := end - 1
		if tab == tabDiscussions {
			// The preceding item's final line is still visible at the bottom of the page.
			back = end
		}
		for _, step := range []struct {
			k      string
			offset int
		}{{"up", 0}, {"j", 1}, {"down", 2}, {"k", 1}, {"up", 0}, {"G", end}, {"down", end}, {"k", back}} {
			press(m, step.k)
			if d.offset != step.offset || m.list.cursor != 2 || d.sel.ID != a.ID || m.focus != FocusDetail || d.tab != tab {
				t.Fatalf("tab %v %s offset %d want %d cursor %d", tab, step.k, d.offset, step.offset, m.list.cursor)
			}
		}
		if tab == tabDiscussions && d.cur != len(d.items)-2 {
			t.Fatalf("k selected item %d, want the penultimate item", d.cur)
		}
		press(m, "tab", "left", "l")
		if d.offset != back || d.tab != tab || m.focus != FocusDetail {
			t.Fatalf("reenter tab %v offset %d", tab, d.offset)
		}
		if tab != tabDiscussions {
			press(m, "J", "K")
			if d.offset != back || d.cur != -1 {
				t.Fatal("item jump outside Discussions")
			}
		}
	}
}

func TestDiscussionKeysAndHints(t *testing.T) {
	km, err := keymap.Parse("keymap.toml", []byte(`[normal]
"J" = "down"
"K" = "up"
"j" = "next_item"
"k" = "prev_item"
"l" = "next_pr"
"h" = "prev_pr"
"]" = "next_tab"
"[" = "prev_tab"
`))
	if err != nil {
		t.Fatal(err)
	}
	env := newActionModel(t, actionPR())
	m := env.m
	m.keys = keymap.NewEngine(km)
	env.press("r")
	if msg := m.Status().Message(); msg != "open Discussions with ]" {
		t.Fatal(msg)
	}
	env.press("]", "r")
	if msg := m.Status().Message(); msg != "select a discussion item with j" {
		t.Fatal(msg)
	}
	env.press("j", "J")
	if m.detail.cur != 1 {
		t.Fatal("remapped down did not advance to the second folded item")
	}
	env.press("K")
	if m.detail.cur != 0 {
		t.Fatal("remapped up did not return to the first folded item")
	}
	env.press("j", "j", "k")
	if m.detail.cur != 1 || m.detail.offset != 0 || !strings.HasPrefix(headerLine(t, m, "b.go"), "›") {
		t.Fatal(detailText(m))
	}
	keys := map[string]string{}
	for _, line := range m.helpSections()[0].Lines {
		keys[line.Desc] = line.Keys
	}
	if keys["Next discussion item"] != "j" || keys["Previous discussion item"] != "k" {
		t.Fatal(keys)
	}
	env.press("[")
	if m.detail.tab != tabOverview || strings.Contains(m.helpView(), "Next discussion item") {
		t.Fatal(m.helpView())
	}
	next := testPR("B", "acme/api", 8, "Next", "bob")
	env.det.prs[next.ID] = next
	m.list.setSnapshot(detailSnapshot(actionPR(), next))
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 10})
	env.press("J")
	if m.detail.offset != 1 {
		t.Fatal("remapped down")
	}
	env.press("K")
	if m.detail.offset != 0 {
		t.Fatal("remapped up")
	}
	env.press("l")
	if selectedID(t, m) != next.ID {
		t.Fatal("remapped next PR")
	}
	env.press("h")
	if selectedID(t, m) != "PR_1" {
		t.Fatal("remapped previous PR")
	}
}

func TestDiscussionHintsWithDisplacedBindings(t *testing.T) {
	for _, tt := range []struct {
		name, bindings string
		press          []string
		want           string
		selectKeys     []string
	}{
		{"previous item only", `"J" = "down"`, []string{"l"}, "select a discussion item with K", []string{"K"}},
		{"no item keys", `"J" = "down"
"K" = "up"`, []string{"l"}, "select a discussion item", nil},
		{"no next tab", `"l" = "down"
"<Right>" = "up"`, nil, "open Discussions", nil},
		{"alternate focus", `"l" = "down"
"<Right>" = "up"`, []string{"l", "tab"}, "select a discussion item with <Tab> then J", []string{"tab", "J"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			km, err := keymap.Parse("keymap.toml", []byte("[normal]\n"+tt.bindings))
			if err != nil {
				t.Fatal(err)
			}
			env := newActionModel(t, actionPR())
			env.press(tt.press...)
			env.m.keys = keymap.NewEngine(km)
			env.press("r")
			if got := env.m.Status().Message(); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
			if len(tt.selectKeys) > 0 {
				env.press(tt.selectKeys...)
				if _, ok := env.m.currentItem(); !ok {
					t.Fatalf("%v did not select an item", tt.selectKeys)
				}
			}
		})
	}
}

func TestEmptyDiscussions(t *testing.T) {
	env := newActionModel(t, testPR("B", "acme/api", 2, "Second", "bob"))
	env.press("l", "j", "down", "J", "K", "k", "up", "enter")
	for _, k := range []string{"r", "+", "x", "space"} {
		env.press(k)
		if k == "space" {
			env.press("r")
		}
		if _, ok := env.m.currentItem(); ok || env.m.detail.offset != 0 || env.m.Status().Message() != "No discussion items" || env.input() != nil || env.m.Dialogs() != 0 {
			t.Fatalf("%s: %s", k, env.m.Status().Message())
		}
	}
}

func TestShortAndEmptyPaneMotions(t *testing.T) {
	p := actionPR()
	for _, snap := range []*poller.Snapshot{detailSnapshot(), detailSnapshot(p)} {
		m := newDetailModel(t, &fakeDetailer{prs: map[string]model.PR{p.ID: p}}, fixedNow, snap)
		press(m, "j", "j", "right")
		cursor := m.list.cursor
		for tab := tabOverview; tab < tabCount; tab++ {
			m.detail.setTab(tab)
			for _, k := range []string{"down", "j", "k", "up"} {
				press(m, k)
				if m.detail.offset != 0 || m.list.cursor != cursor || m.detail.tab != tab || m.focus != FocusDetail {
					t.Fatalf("PRs %d tab %v after %s: offset %d cursor %d tab %v focus %v", len(snap.Sections[0].PRs), tab, k, m.detail.offset, m.list.cursor, m.detail.tab, m.focus)
				}
			}
		}
	}
}

func TestOverviewChangesRemapped(t *testing.T) {
	m, _ := overviewFilesModel(t)
	km, err := keymap.Parse("keymap.toml", []byte(`[normal]
"j" = "next_item"
"k" = "prev_item"
"x" = "toggle_fold"
"w" = "top"
"b" = "toggle_diff_wrap"
"y" = "select"
`))
	if err != nil {
		t.Fatal(err)
	}
	m.keys = keymap.NewEngine(km)
	help := map[string]string{}
	for _, line := range m.helpSections()[0].Lines {
		for _, k := range strings.Fields(line.Keys) {
			help[k] = line.Desc
		}
	}
	if help["b"] != "Toggle diff wrap" || help["j"] != "Next file" || help["k"] != "Previous file" || help["x"] != "Fold or open file" || help["y"] != "Fold or open file" {
		t.Fatal(help)
	}
	press(m, "j", "j", "x", "k", "y")
	if got := overviewLines(m); !strings.Contains(got, "›▸ --- /dev/null") || !strings.Contains(got, "▸ --- a/gone.go") {
		t.Fatal(got)
	}
	press(m, "b", "w")
	if !m.detail.diffWrap {
		t.Fatal(help)
	}
}
