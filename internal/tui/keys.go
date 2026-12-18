package tui

import (
	"strings"

	"github.com/asphodel-labs/argus/internal/config"
	"github.com/asphodel-labs/argus/internal/keymap"
)

// The actions of each help group. An action works on the pane that has the
// focus, so each pane group has only the actions of its pane.
var (
	listActions = []keymap.Action{
		keymap.ActDown, keymap.ActUp, keymap.ActTop, keymap.ActBottom,
		keymap.ActHalfPageDown, keymap.ActHalfPageUp, keymap.ActPageDown, keymap.ActPageUp,
		keymap.ActNextSection, keymap.ActPrevSection, keymap.ActToggleFold,
		keymap.ActSelect, keymap.ActLoad, keymap.ActFind, keymap.ActFindNext, keymap.ActFindPrev,
		keymap.ActHideApproved, keymap.ActHideDrafts, keymap.ActBots, keymap.ActAuthorFilter,
		keymap.ActLabelSort, keymap.ActLabelFilter, keymap.ActLoadMore,
	}
	detailActions = []keymap.Action{
		keymap.ActDown, keymap.ActUp, keymap.ActTop, keymap.ActBottom,
		keymap.ActHalfPageDown, keymap.ActHalfPageUp, keymap.ActPageDown, keymap.ActPageUp,
		keymap.ActNextSection, keymap.ActPrevSection, keymap.ActToggleFold, keymap.ActSelect,
		keymap.ActLoad, keymap.ActFind, keymap.ActFindNext, keymap.ActFindPrev,
	}
	prActions = []keymap.Action{
		keymap.ActApprove, keymap.ActMerge, keymap.ActUpdateBranch, keymap.ActRequestReview, keymap.ActAssign,
		keymap.ActRerunFailed, keymap.ActRerunAll, keymap.ActComment, keymap.ActReply, keymap.ActQuoteReply,
		keymap.ActReaction, keymap.ActResolve, keymap.ActOpen, keymap.ActCopyURL, keymap.ActCommand, keymap.ActClaude,
		keymap.ActReview, keymap.ActCIRuns,
	}
	globalActions = []keymap.Action{
		keymap.ActHelp, keymap.ActRefresh, keymap.ActFocusNext, keymap.ActFocusPrev,
		keymap.ActNextTab, keymap.ActPrevTab, keymap.ActNextPR, keymap.ActPrevPR,
		keymap.ActFocusLeft, keymap.ActFocusRight, keymap.ActQuit,
	}
)

// HelpLine is one line of the help overlay: the keys and the text.
type HelpLine struct {
	Keys string
	Desc string
}

// HelpSection is one titled group of lines in the help overlay.
type HelpSection struct {
	Title string
	Lines []HelpLine
}

// helpSections returns the help sections for the focused pane from the
// live keymap. An action with no binding does not show.
func (m *Model) helpSections() []HelpSection {
	km := m.keys.Keymap()
	lines := func(actions []keymap.Action) []HelpLine {
		var out []HelpLine
		for _, a := range actions {
			if keys := km.KeysFor(a); len(keys) > 0 {
				out = append(out, HelpLine{Keys: strings.Join(keys, " "), Desc: a.Text()})
			}
		}
		return out
	}
	pane := HelpSection{Title: "List pane", Lines: lines(listActions)}
	if m.focus == FocusDetail {
		pane = HelpSection{Title: "Detail pane", Lines: lines(detailActions)}
	}
	actions := HelpSection{Title: "PR actions", Lines: lines(prActions)}
	for _, c := range m.commands {
		actions.Lines = append(actions.Lines, lines([]keymap.Action{keymap.CustomAction(c.Name)})...)
	}
	global := HelpSection{Title: "Global", Lines: lines(globalActions)}
	fixed := HelpSection{Title: "Fixed keys", Lines: []HelpLine{
		{Keys: "<Esc>", Desc: "Close a dialog, the help, or the prefix"},
		{Keys: "<C-c>", Desc: "Quit"},
	}}
	return []HelpSection{pane, actions, global, fixed}
}

// keyText returns the shortest key of the action for a message, for
// example "<Space>U". It returns the action name if no key is bound.
func (m *Model) keyText(a keymap.Action) string {
	if keys := m.keys.Keymap().KeysFor(a); len(keys) > 0 {
		return keys[0]
	}
	return string(a)
}

// withCommands returns km with a binding for each custom command that has
// a key. It returns an error if a key is not valid or conflicts with a
// binding.
func withCommands(km *keymap.Keymap, cmds []config.Command) (*keymap.Keymap, error) {
	list := make([]keymap.Command, len(cmds))
	for i, c := range cmds {
		list[i] = keymap.Command{Name: c.Name, Keys: c.Key}
	}
	return km.WithCommands(list)
}
