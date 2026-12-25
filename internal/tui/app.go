// Package tui is the Bubble Tea terminal UI of argus.
package tui

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/asphodel-labs/argus/internal/config"
	"github.com/asphodel-labs/argus/internal/execx"
	"github.com/asphodel-labs/argus/internal/keymap"
	"github.com/asphodel-labs/argus/internal/model"
	"github.com/asphodel-labs/argus/internal/poller"
	"github.com/asphodel-labs/argus/internal/state"
)

// Focus is the pane that gets the pane keys.
type Focus int

// The two panes.
const (
	FocusList Focus = iota
	FocusDetail
)

// Poller is the part of poller.Poller that the TUI uses.
type Poller interface {
	Updates() <-chan poller.Update
	RefreshNow()
	LoadMore(scope poller.Scope)
}

// Notifier handles each new snapshot off the update loop. notify.Notifier
// sends the desktop notifications, stats.Hook runs the stats hook, and
// Notifiers runs a list of notifiers.
type Notifier interface {
	Process(ctx context.Context, snap *poller.Snapshot) error
}

// Notifiers runs a list of notifiers in order. An error of one item does not
// stop the next items.
type Notifiers []Notifier

// Process calls Process of each item with snap and joins the errors.
func (ns Notifiers) Process(ctx context.Context, snap *poller.Snapshot) error {
	var errs []error
	for _, n := range ns {
		if err := n.Process(ctx, snap); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Dialog is a modal dialog on the dialog stack. The top dialog gets each
// key press first.
type Dialog interface {
	// Update handles a key press. If handled is false, the root model
	// applies the global keys: quit and esc.
	Update(msg tea.KeyPressMsg) (d Dialog, cmd tea.Cmd, handled bool)
	// View returns the dialog content for the width.
	View(width int) string
	// Unsent reports whether the dialog has text that the user did not send.
	Unsent() bool
}

// PushDialogMsg puts a dialog on top of the dialog stack.
type PushDialogMsg struct{ Dialog Dialog }

// CloseDialogMsg removes the top dialog from the dialog stack.
type CloseDialogMsg struct{}

// PushDialog returns a command that opens d.
func PushDialog(d Dialog) tea.Cmd {
	return func() tea.Msg { return PushDialogMsg{Dialog: d} }
}

// CloseDialog returns a command that closes the top dialog.
func CloseDialog() tea.Cmd {
	return func() tea.Msg { return CloseDialogMsg{} }
}

// pollerMsg carries one update from the poller channel.
type pollerMsg poller.Update

// pollerClosedMsg tells that the poller closed its channel.
type pollerClosedMsg struct{}

// notifyDoneMsg tells that Notifier.Process returned.
type notifyDoneMsg struct{ err error }

// Options configure the root model.
type Options struct {
	Cache *state.CacheWriter
	Saved *state.PRCache
	// Context is the context of the notifier calls. It is
	// context.Background when nil.
	Context  context.Context
	Poller   Poller
	Notifier Notifier
	// Detail loads the PR detail for the detail pane. Without it the
	// detail pane shows "Loading" for each PR.
	Detail Detailer
	// Search finds a PR by number on GitHub for the finder. Without it the
	// finder does not offer the GitHub search.
	Search PRSearcher
	// Orgs are the configured organizations. The finder search uses them.
	Orgs []string
	// GitHub runs the PR actions. Without it the action keys show a
	// message.
	GitHub GitHub
	// Merges keeps the last merge method for each repository. It is
	// optional.
	Merges MergeMemory
	// Runner runs the command that opens a URL in the browser.
	Runner execx.Runner
	// Cloner clones a repository after the user confirms the clone prompt.
	Cloner Cloner
	// Reviewer runs revdiff for the v key and submits the review. Without
	// it the v key shows a message.
	Reviewer Reviewer
	// Launcher starts the Claude session for the p key. Without it the p
	// key shows a message.
	Launcher Launcher
	// Commands are the custom commands of the config. A command runs with
	// ":name", or with its key if it has one.
	Commands []config.Command
	// Commander runs the custom commands. Without it a custom command
	// shows a message.
	Commander Commander
	// LogViewer opens the failed log of a run for the L key of the CI
	// dialog. Without it the L key shows a message.
	LogViewer LogViewer
	// OpenCommand is the command that opens a URL. It is "open" on macOS
	// and "xdg-open" on other systems when empty.
	OpenCommand string
	Styles      Styles
	// LabelConfig is the result of ParseLabelColors.
	LabelConfig map[string]string
	// LabelStore gives the color of a label that LabelConfig does not have.
	// Without it such a label has no color.
	LabelStore LabelStore
	// Keymap holds the key bindings. It is keymap.Default when nil.
	Keymap *keymap.Keymap
	// Me is the login of the user. It drives the derived PR status.
	Me string
	// BotLogins are the logins that the bot filter counts as bots.
	BotLogins []string
	// Now gives the time for the PR age. It is time.Now when nil.
	Now func() time.Time
}

// Model is the root Bubble Tea model: two panes, the status bar, the help
// overlay, and the dialog stack.
type Model struct {
	cache     *state.CacheWriter
	checks    checkQueue
	ctx       context.Context
	poller    Poller
	notifier  Notifier
	detailer  Detailer
	searcher  PRSearcher
	orgs      []string
	github    GitHub
	merges    MergeMemory
	runner    execx.Runner
	cloner    Cloner
	reviewer  Reviewer
	launcher  Launcher
	commands  []config.Command
	commander Commander
	logViewer LogViewer
	openCmd   string
	// pbcopy is true on macOS. Then the y key also runs pbcopy.
	pbcopy bool
	styles Styles
	labels labelColors
	// keys is the key engine: the keymap and the pending prefix.
	keys keymap.Engine
	// findQuery is the last query of the PR finder. find_next and
	// find_prev use it.
	findQuery string

	width, height  int
	focus          Focus
	help           bool
	dialogs        []Dialog
	commandHistory []string
	status         StatusBar
	toast          reviewToast
	snapshot       *poller.Snapshot
	list           listPane
	detail         detailPane
	// cursorID is the ID of the PR under the list cursor at the last
	// followCursor step, or "" for a row that is not a PR row.
	cursorID string

	// notifying is true while a Notifier.Process call runs. The calls run
	// one at a time and in order. pendingNotify is the newest snapshot that
	// waits for the running call.
	notifying     bool
	pendingNotify *poller.Snapshot

	// reviewing holds the ids of the PRs whose revdiff overlay is open.
	reviewing map[string]bool
}

// New returns the root model. New returns an error if the key of a custom
// command is not valid, or conflicts with a binding of the keymap.
func New(opts Options) (*Model, error) {
	ctx := opts.Context
	if ctx == nil {
		ctx = context.Background()
	}
	km := opts.Keymap
	if km == nil {
		km = keymap.Default()
	}
	km, err := withCommands(km, opts.Commands)
	if err != nil {
		return nil, err
	}
	openCmd := opts.OpenCommand
	if openCmd == "" {
		openCmd = openCommand()
	}
	m := &Model{
		ctx:       ctx,
		github:    opts.GitHub,
		searcher:  opts.Search,
		orgs:      opts.Orgs,
		merges:    opts.Merges,
		runner:    opts.Runner,
		cloner:    opts.Cloner,
		reviewer:  opts.Reviewer,
		launcher:  opts.Launcher,
		commands:  opts.Commands,
		commander: opts.Commander,
		logViewer: opts.LogViewer,
		openCmd:   openCmd,
		pbcopy:    runtime.GOOS == "darwin",
		poller:    opts.Poller,
		notifier:  opts.Notifier,
		detailer:  opts.Detail,
		styles:    opts.Styles,
		labels:    labelColors{config: opts.LabelConfig, store: opts.LabelStore},
		keys:      keymap.NewEngine(km),
		width:     80,
		height:    24,
		list:      newListPane(opts.Me, opts.BotLogins, opts.Now),
		detail:    newDetailPane(opts.Me, opts.Now, opts.Styles),

		reviewing: map[string]bool{},
	}
	m.detail.labels = m.labels
	m.resize()
	m.cache = opts.Cache
	if opts.Saved != nil {
		m.restore(opts.Saved)
	}
	return m, nil
}

// Selected returns the PR under the list cursor, or false if the cursor is
// not on a PR.
func (m *Model) Selected() (model.PR, bool) { return m.list.Selected() }

// Opened returns the PR that the detail pane shows, or false if no PR is
// open. The action keys act on this PR.
func (m *Model) Opened() (model.PR, bool) { return m.detail.sel, m.detail.hasSel }

// Filters returns the list filters.
func (m *Model) Filters() Filters { return m.list.filters }

// layout returns the width of the list pane and the height of the panes.
// Both include the pane border.
func (m *Model) layout() (listWidth, mainHeight int) {
	return max(m.width*2/5, 20), max(m.height-1, 3)
}

// resize gives the panes their size inside the border.
func (m *Model) resize() {
	listWidth, h := m.layout()
	m.list.setHeight(h - 2)
	m.detail.setSize(m.detailWidth(listWidth)-2, h-2)
}

// detailWidth returns the width of the detail pane with its border.
func (m *Model) detailWidth(listWidth int) int {
	return max(m.width-listWidth, 20)
}

// Focus returns the focused pane.
func (m *Model) Focus() Focus { return m.focus }

// HelpVisible reports whether the help overlay is open.
func (m *Model) HelpVisible() bool { return m.help }

// Dialogs returns the number of open dialogs.
func (m *Model) Dialogs() int { return len(m.dialogs) }

// Snapshot returns the last snapshot from the poller, or nil.
func (m *Model) Snapshot() *poller.Snapshot { return m.snapshot }

// Status returns the status bar.
func (m *Model) Status() *StatusBar { return &m.status }

// Init starts to read the poller channel.
func (m *Model) Init() tea.Cmd {
	if m.poller == nil {
		return nil
	}
	return waitForUpdate(m.poller.Updates())
}

// Update handles one message and follows changes to the list cursor.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmd := m.update(msg)
	if len(m.dialogs) > 0 {
		// The keymap and the prefix work only when no dialog is open.
		m.keys.Reset()
	}
	if m.followCursor() && m.detailer != nil && m.detail.errs[m.cursorID] == nil {
		m.detail.enqueue(m.detail.sel, false)
		cmd = tea.Batch(cmd, m.startDetails())
	}
	return m, cmd
}

func (m *Model) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.resize()
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	case keymap.TimeoutMsg:
		m.keys.Timeout(msg)
	case tea.MouseClickMsg, tea.MouseWheelMsg:
		return m.handleMouse(msg.(tea.MouseMsg))
	case PushDialogMsg:
		m.dialogs = append(m.dialogs, msg.Dialog)
	case CloseDialogMsg:
		m.popDialog()
	case pollerMsg:
		return m.handlePoller(poller.Update(msg))
	case pollerClosedMsg:
		return nil
	case notifyDoneMsg:
		return m.handleNotifyDone(msg.err)
	case actionDoneMsg:
		return m.handleActionDone(msg)
	case yankDoneMsg:
		return m.handleYankDone(msg)
	case CloneNeededMsg:
		return m.handleCloneNeeded(msg)
	case revdiffDoneMsg:
		return m.handleRevdiffDone(msg)
	case claudeDoneMsg:
		return m.handleClaudeDone(msg)
	case tea.PasteMsg:
		if p, ok := m.topDialog().(paster); ok {
			p.paste(msg.Content)
		} else if len(m.dialogs) == 0 && m.composeActive() {
			m.detail.compose.d.paste(msg.Content)
			m.detail.showCompose()
		}
	case checksMsg:
		return m.checksLoaded(msg)
	case fileDiffMsg:
		m.fileDiffLoaded(msg)
		return nil
	case filesLoadedMsg:
		return m.filesLoaded(msg)
	case detailLoadedMsg:
		return m.detailLoaded(msg)
	case clearMessageMsg:
		m.status.clearMessage(msg.id)
	case clearReviewToastMsg:
		m.toast.clear(msg.id)
	case commandLineMsg:
		return m.handleCommandLine(msg)
	case finderPickMsg:
		return m.handleFinderPick(msg.entry)
	case finderSearchDoneMsg:
		return m.handleFinderSearchDone(msg)
	case userPickerLoadedMsg:
		return m.handleUserPickerLoaded(msg)
	case ciRunsMsg:
		m.handleCIRuns(msg)
	case editorDoneMsg:
		m.handleEditorDone(msg)
	case ciActionMsg:
		return m.handleCIAction(msg)
	case authorFilterMsg:
		m.list.filters.Author = msg.login
		m.filtersChanged()
	case labelFilterMsg:
		m.list.filters.Label = msg.name
		m.filtersChanged()
	}
	return nil
}

// handleKey gives the key to the top dialog first. A key that the dialog
// does not handle can close the dialog (esc) or quit. With no dialog, the
// key goes to the key engine.
func (m *Model) handleKey(msg tea.KeyPressMsg) tea.Cmd {
	s := literalKey(msg)
	if n := len(m.dialogs); n > 0 {
		d, cmd, handled := m.dialogs[n-1].Update(msg)
		m.dialogs[n-1] = d
		if handled {
			return cmd
		}
		switch {
		case s == "ctrl+c" || m.keys.Keymap().Action(s) == keymap.ActQuit:
			return m.requestQuit()
		case s == "esc":
			m.popDialog()
		}
		return nil
	}
	if m.composeActive() && len(m.keys.Pending()) == 0 {
		return m.handleComposeKey(msg)
	}
	switch {
	case s == "ctrl+c":
		return m.requestQuit()
	case s == "esc" && len(m.keys.Pending()) == 0:
		m.help = false
		return nil
	}
	// Dispatch clears the prefix on a match. Modified shortcuts can
	// carry the same associated text as a standalone p or P.
	singleKey := s
	if len(m.keys.Pending()) != 0 || msg.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModMeta|tea.ModSuper|tea.ModHyper) != 0 {
		singleKey = ""
	}
	r := feedNavigation(&m.keys, msg)
	if r.Pending {
		return m.keys.Wait()
	}
	if r.Action == "" {
		return nil
	}
	return m.runAction(r.Action, singleKey)
}

// runAction runs a bound action. While the help shows, only the global
// actions work.
func (m *Model) runAction(a keymap.Action, singleKey string) tea.Cmd {
	switch a {
	case keymap.ActQuit:
		return m.requestQuit()
	case keymap.ActHelp:
		m.help = !m.help
		return nil
	case keymap.ActRefresh:
		if m.poller != nil {
			m.poller.RefreshNow()
		}
		return m.status.SetMessage("refresh requested")
	case keymap.ActFocusNext, keymap.ActFocusPrev:
		m.focus = 1 - m.focus
		return nil
	case keymap.ActFocusLeft:
		m.focus = FocusList
		return nil
	case keymap.ActFocusRight:
		m.focus = FocusDetail
		return nil
	}
	if m.help {
		return nil
	}
	switch a {
	case keymap.ActFind:
		return PushDialog(m.newFinder(m.list.finderEntries()))
	case keymap.ActFindNext:
		return m.findStep(1)
	case keymap.ActFindPrev:
		return m.findStep(-1)
	case keymap.ActNextTab:
		m.stepTab(1)
		return nil
	case keymap.ActPrevTab:
		m.stepTab(-1)
		return nil
	case keymap.ActNextPR:
		return m.stepPR(1)
	case keymap.ActPrevPR:
		return m.stepPR(-1)
	}
	if cmd, ok := m.handlePRAction(a, singleKey); ok {
		return cmd
	}
	if m.focus == FocusList {
		return m.handleListAction(a)
	}
	return m.handleDetailAction(a)
}

// requestQuit quits at once, or opens the quit confirmation if a dialog has
// unsent text.
func (m *Model) requestQuit() tea.Cmd {
	for _, d := range m.dialogs {
		if _, ok := d.(*confirmQuitDialog); ok {
			return nil
		}
	}
	unsent := m.detail.compose != nil && m.detail.compose.d.Unsent()
	for _, d := range m.dialogs {
		unsent = unsent || d.Unsent()
	}
	if unsent {
		m.dialogs = append(m.dialogs, &confirmQuitDialog{})
		return nil
	}
	return tea.Quit
}

func (m *Model) popDialog() {
	if n := len(m.dialogs); n > 0 {
		m.dialogs[n-1] = nil
		m.dialogs = m.dialogs[:n-1]
	}
}

func (m *Model) handlePoller(u poller.Update) tea.Cmd {
	cmds := []tea.Cmd{waitForUpdate(m.poller.Updates())}
	if u.Err != nil {
		m.status.Err = u.Err
		return tea.Batch(cmds...)
	}
	if u.Snapshot == nil {
		return tea.Batch(cmds...)
	}
	// A full refresh sets a new RefreshedAt. A load more and a single-PR
	// refresh keep the old one. A single-PR refresh sets Changed.
	full := m.status.Saved || (m.snapshot != nil && !u.Snapshot.RefreshedAt.Equal(m.snapshot.RefreshedAt))
	single := m.snapshot != nil && !full && len(u.Snapshot.Changed) > 0
	if full || single {
		m.list.addMarks(diffMarks(m.snapshot, u.Snapshot, m.list.me))
	}
	_, wasListed := m.list.findPR(m.detail.sel.ID)
	m.status.Saved = false
	m.snapshot = u.Snapshot
	m.list.setSnapshot(u.Snapshot)
	if _, listed := m.list.findPR(m.detail.sel.ID); full && m.detail.hasSel && wasListed && !listed {
		m.detail.hasSel = false
		m.detail.dirty = true
		m.list.opened = ""
	}
	m.followCursor()
	cmds = append(cmds, m.syncDetail())
	if full {
		cmds = append(cmds, m.verifyChecks())
	}
	m.saveCache()
	m.status.Err = nil
	m.status.Queue = u.Snapshot.QueueLabel()
	m.status.LastRefresh = u.Snapshot.RefreshedAt
	m.status.PausedUntil = u.Snapshot.PausedUntil
	if m.notifier != nil {
		if m.notifying {
			m.pendingNotify = u.Snapshot
		} else {
			cmds = append(cmds, m.startNotify(u.Snapshot))
		}
	}
	return tea.Batch(cmds...)
}

// startNotify runs Notifier.Process in a command, off the update loop.
func (m *Model) startNotify(snap *poller.Snapshot) tea.Cmd {
	m.notifying = true
	n, ctx := m.notifier, m.ctx
	return func() tea.Msg { return notifyDoneMsg{err: n.Process(ctx, snap)} }
}

func (m *Model) handleNotifyDone(err error) tea.Cmd {
	m.notifying = false
	var cmds []tea.Cmd
	if err != nil {
		cmds = append(cmds, m.status.SetMessage("notify: "+errLine(err)))
	}
	if snap := m.pendingNotify; snap != nil {
		m.pendingNotify = nil
		cmds = append(cmds, m.startNotify(snap))
	}
	return tea.Batch(cmds...)
}

func waitForUpdate(ch <-chan poller.Update) tea.Cmd {
	return func() tea.Msg {
		u, ok := <-ch
		if !ok {
			return pollerClosedMsg{}
		}
		return pollerMsg(u)
	}
}

// View renders the panes and the status bar, with the help overlay or the
// top dialog over the panes.
func (m *Model) View() tea.View {
	mainHeight := max(m.height-1, 3)
	bar := m.status
	bar.finished, bar.total = m.detail.preloadProgress()
	bottom := bar.Render(m.width, m.styles)
	var main string
	toastRow := 1 // Inside the pane borders.
	if cl, ok := m.topDialog().(*commandLine); ok {
		// The command line takes the place of the status bar.
		main, bottom = m.panes(mainHeight), cl.View(m.width)
	}
	switch {
	case main != "":
	case len(m.dialogs) > 0:
		main = m.overlay(mainHeight, m.dialogs[len(m.dialogs)-1].View(min(m.width-4, 72)))
		toastRow = 0 // Keep the dialog content visible even on short screens.
	case m.help:
		main = m.overlay(mainHeight, m.helpView())
		toastRow = 0
	default:
		main = m.panes(mainHeight)
	}
	if m.keys.Popup() {
		main = m.whichKey(main, mainHeight)
	}
	main = m.toast.overlay(main, toastRow, m.width, m.styles.ReviewToast)
	v := tea.NewView(main + "\n" + bottom)
	v.AltScreen = true
	v.KeyboardEnhancements = tea.KeyboardEnhancements{
		ReportAlternateKeys:        true,
		ReportAllKeysAsEscapeCodes: true,
		ReportAssociatedText:       true,
	}
	v.MouseMode = tea.MouseModeCellMotion
	return v
}

func (m *Model) panes(height int) string {
	listWidth, _ := m.layout()
	list := m.pane(FocusList, listWidth, height, m.list.view(listWidth-2, m.styles, m.focus == FocusList))
	detail := m.pane(FocusDetail, m.detailWidth(listWidth), height, m.detail.view())
	return lipgloss.JoinHorizontal(lipgloss.Top, list, detail)
}

func (m *Model) pane(f Focus, width, height int, content string) string {
	style := m.styles.PaneBorder
	if m.focus == f {
		style = m.styles.PaneBorderFocused
	}
	return style.Width(width).Height(height).MaxHeight(height).Render(content)
}

// helpView renders the help sections for the focused pane. It puts the
// sections side by side when the width permits.
func (m *Model) helpView() string {
	sections := m.helpSections()
	blocks := make([]string, len(sections))
	for i, sec := range sections {
		keyWidth := 0
		for _, l := range sec.Lines {
			keyWidth = max(keyWidth, lipgloss.Width(l.Keys))
		}
		lines := []string{m.styles.Title.Render(sec.Title)}
		for _, l := range sec.Lines {
			keys := m.styles.HelpKey.Render(l.Keys)
			lines = append(lines, "  "+padRight(keys, keyWidth)+"  "+l.Desc)
		}
		blocks[i] = strings.Join(lines, "\n")
	}
	// The sections are the pane, the PR actions, the global keys, and the
	// fixed keys. Try all sections in one row, then two columns, then one
	// column.
	layouts := [][][]string{
		blockColumns(blocks...),
		{{blocks[0], blocks[3]}, blocks[1:3]},
		{blocks},
	}
	var out string
	for _, layout := range layouts {
		cols := make([]string, len(layout))
		for i, col := range layout {
			cols[i] = strings.Join(col, "\n\n")
			if i < len(layout)-1 {
				cols[i] = padBlock(cols[i], 3)
			}
		}
		out = lipgloss.JoinHorizontal(lipgloss.Top, cols...)
		if lipgloss.Width(out) <= m.width-4 {
			break
		}
	}
	return out
}

// whichKey puts the which-key popup over the last lines of main, which has
// the height h.
func (m *Model) whichKey(main string, h int) string {
	popup := strings.Split(keymap.RenderWhichKey(m.keys.PendingText(), m.keys.Hints(), m.width), "\n")
	lines := strings.Split(main, "\n")
	if len(popup) > h || len(lines) != h {
		return main
	}
	copy(lines[h-len(popup):], popup)
	return strings.Join(lines, "\n")
}

func blockColumns(blocks ...string) [][]string {
	cols := make([][]string, len(blocks))
	for i, b := range blocks {
		cols[i] = []string{b}
	}
	return cols
}

// padBlock adds n spaces on the right of each line of a block.
func padBlock(block string, n int) string {
	return lipgloss.NewStyle().PaddingRight(n).Render(block)
}

func (m *Model) overlay(height int, content string) string {
	box := m.styles.Dialog.Render(content)
	placed := lipgloss.Place(m.width, height, lipgloss.Center, lipgloss.Center, box)
	return lipgloss.NewStyle().MaxHeight(height).MaxWidth(m.width).Render(placed)
}

func padRight(s string, width int) string {
	if w := lipgloss.Width(s); w < width {
		return s + strings.Repeat(" ", width-w)
	}
	return s
}

// confirmQuitDialog asks before quit when a dialog has unsent text.
type confirmQuitDialog struct{}

func (d *confirmQuitDialog) Update(msg tea.KeyPressMsg) (Dialog, tea.Cmd, bool) {
	switch literalKey(msg) {
	case "y", "enter", "ctrl+c":
		return d, tea.Quit, true
	case "n", "esc", "q":
		return d, CloseDialog(), true
	}
	return d, nil, true
}

func (d *confirmQuitDialog) View(int) string {
	return "A dialog has unsent text.\nQuit and drop the text? [y/enter] quit  [n/esc] stay"
}

func (d *confirmQuitDialog) Unsent() bool { return false }
