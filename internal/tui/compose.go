package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/asphodel-labs/argus/internal/model"
)

// composeConversation is the compose key of a PR comment. The box shows at
// the end of the Conversation list.
const composeConversation = "\x00conversation"

// composeBox is the inline reply box of the detail pane. It shows under the
// last comment of a thread, or at the end of the Conversation list, so the
// thread stays visible while you write.
type composeBox struct {
	d *textDialog
	// prID is the PR of the box, and key is the thread ID or
	// composeConversation.
	prID, key string
}

// openCompose shows the text dialog as the inline box of the PR in the
// detail pane, shows the Discussions tab, and gives the focus to the detail
// pane. Without a loaded
// detail, the box has no place, so the dialog opens as a modal dialog. A
// box with unsent text stays: the user sends it or closes it first.
func (m *Model) openCompose(pr model.PR, key string, d *textDialog) tea.Cmd {
	det := &m.detail
	if _, ok := det.cache[pr.ID]; !ok || !det.hasSel || det.sel.ID != pr.ID {
		return PushDialog(d)
	}
	if c := det.compose; c != nil && c.d.Unsent() {
		m.focus = FocusDetail
		det.setTab(tabDiscussions)
		det.showCompose()
		return m.status.SetMessage("send or close the open reply first")
	}
	det.compose = &composeBox{d: d, prID: pr.ID, key: key}
	if key != composeConversation {
		det.folds[key] = false
	}
	m.focus = FocusDetail
	det.setTab(tabDiscussions)
	det.showCompose()
	return nil
}

// composeActive reports whether keys and pastes go to the inline box: the
// box is open on the shown PR, the Discussions tab shows, and the detail
// pane has the focus.
func (m *Model) composeActive() bool {
	c := m.detail.compose
	return c != nil && m.focus == FocusDetail && m.detail.tab == tabDiscussions &&
		m.detail.hasSel && m.detail.sel.ID == c.prID
}

// handleComposeKey gives a key to the inline box. esc closes the box.
// ctrl+c asks before it quits, as in a dialog.
func (m *Model) handleComposeKey(msg tea.KeyPressMsg) tea.Cmd {
	det := &m.detail
	_, cmd, handled := det.compose.d.Update(msg)
	if !handled {
		switch literalKey(msg) {
		case "ctrl+c":
			return m.requestQuit()
		case "esc":
			det.closeCompose()
		}
		return nil
	}
	det.showCompose()
	return cmd
}

// closeCompose removes the inline box.
func (d *detailPane) closeCompose() {
	d.compose = nil
	d.dirty = true
	d.layout()
}

// showCompose draws the box again and scrolls so that the end of the box
// is on the screen.
func (d *detailPane) showCompose() {
	d.dirty = true
	d.layout()
	if d.composeEnd < 0 {
		return
	}
	if d.composeEnd >= d.offset+d.height {
		d.offset = d.composeEnd - d.height + 1
	}
	d.clamp()
}

// composer adds the inline box if it belongs to key of the PR.
func (b *detailBuilder) composer(pr model.PR, key string) {
	c := b.d.compose
	if c == nil || c.prID != pr.ID || c.key != key {
		return
	}
	st := b.d.styles
	const pad = "   "
	bar := st.Title.Render("│") + " "
	width := max(b.width-len(pad)-2, 10)
	b.add(pad + st.Title.Render(ansi.Truncate(c.d.title, width, "…")))
	for _, l := range c.d.text(width) {
		b.add(pad + bar + l)
	}
	for _, l := range c.d.footer(width) {
		for _, w := range strings.Split(l, "\n") {
			b.add(pad + bar + st.Muted.Render(w))
		}
	}
	b.d.composeEnd = len(b.lines) - 1
}
