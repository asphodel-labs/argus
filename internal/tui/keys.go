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
		keymap.ActNextSection, keymap.ActPrevSection, keymap.ActToggleFold, keymap.ActSelect, keymap.ActToggleDiffWrap,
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
	if m.focus == FocusDetail {
		m.detail.layout()
	}
	files := m.detail.tab == tabOverview && len(m.detail.items) > 0
	lines := func(actions []keymap.Action) []HelpLine {
		var out []HelpLine
		for _, a := range actions {
			if keys := km.KeysFor(a); len(keys) > 0 {
				desc := a.Text()
				if m.focus == FocusList {
					switch a {
					case keymap.ActNextTab:
						desc = "Focus detail"
					case keymap.ActPrevTab:
						continue
					case keymap.ActDown:
						desc = "Move down one row"
					case keymap.ActUp:
						desc = "Move up one row"
					}
				} else {
					switch a {
					case keymap.ActNextTab:
						if m.detail.tab == tabCI {
							continue
						}
					case keymap.ActPrevTab:
						if m.detail.tab == tabOverview {
							desc = "Return to list"
						}
					case keymap.ActToggleDiffWrap:
						if m.detail.tab != tabOverview {
							continue
						}
					case keymap.ActSelect, keymap.ActToggleFold:
						if files {
							desc = "Fold or open file"
						} else if m.detail.tab != tabDiscussions {
							continue
						} else {
							desc = "Fold or open item"
						}
					case keymap.ActNextItem:
						if files {
							desc = "Next file"
						}
					case keymap.ActPrevItem:
						if files {
							desc = "Previous file"
						}
					case keymap.ActDown:
						desc = "Scroll down one line"
					case keymap.ActUp:
						desc = "Scroll up one line"
					case keymap.ActLoad:
						desc = "Load the current PR"
					}
				}
				out = append(out, HelpLine{Keys: strings.Join(keys, " "), Desc: desc})
			}
		}
		return out
	}
	pane := HelpSection{Title: "List pane", Lines: lines(listActions)}
	if m.focus == FocusDetail {
		pane = HelpSection{Title: "Detail pane", Lines: lines(detailActions)}
		if files || m.detail.tab == tabDiscussions {
			pane.Lines = append(pane.Lines, lines([]keymap.Action{keymap.ActNextItem, keymap.ActPrevItem})...)
		}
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
