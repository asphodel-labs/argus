// Package keymap is the key engine of the TUI. It has key sequences with a
// pending prefix (for example "gg" and the leader key) and the which-key
// popup. The bindings come from default.toml and the user file keymap.toml.
// The package is a copy of the styx keymap engine with one mode.
package keymap

import (
	"slices"
	"strings"
)

// Action is the name of a bound action.
type Action string

// The actions.
const (
	ActDown           Action = "down"
	ActUp             Action = "up"
	ActTop            Action = "top"
	ActBottom         Action = "bottom"
	ActHalfPageDown   Action = "half_page_down"
	ActHalfPageUp     Action = "half_page_up"
	ActPageDown       Action = "page_down"
	ActPageUp         Action = "page_up"
	ActFocusNext      Action = "focus_next"
	ActFocusPrev      Action = "focus_prev"
	ActFocusLeft      Action = "focus_left"
	ActFocusRight     Action = "focus_right"
	ActNextSection    Action = "next_section"
	ActPrevSection    Action = "prev_section"
	ActNextItem       Action = "next_item"
	ActPrevItem       Action = "prev_item"
	ActNextTab        Action = "next_tab"
	ActPrevTab        Action = "prev_tab"
	ActNextPR         Action = "next_pr"
	ActPrevPR         Action = "prev_pr"
	ActToggleDiffWrap Action = "toggle_diff_wrap"
	ActToggleFold     Action = "toggle_fold"
	ActSelect         Action = "select"
	ActLoad           Action = "load"
	ActFind           Action = "find"
	ActFindNext       Action = "find_next"
	ActFindPrev       Action = "find_prev"
	ActHelp           Action = "help"
	ActCommand        Action = "command"
	ActApprove        Action = "approve"
	ActMerge          Action = "merge"
	ActComment        Action = "comment"
	ActReply          Action = "reply"
	ActQuoteReply     Action = "quote_reply"
	ActReaction       Action = "reaction"
	ActResolve        Action = "resolve"
	ActOpen           Action = "open"
	ActCopyURL        Action = "copy_url"
	ActReview         Action = "review"
	ActClaude         Action = "claude"
	ActHideApproved   Action = "hide_approved"
	ActHideDrafts     Action = "hide_drafts"
	ActBots           Action = "bots"
	ActAuthorFilter   Action = "author_filter"
	ActLabelSort      Action = "label_sort"
	ActLabelFilter    Action = "label_filter"
	ActLoadMore       Action = "load_more"
	ActQuit           Action = "quit"
	ActRefresh        Action = "refresh"
	ActUpdateBranch   Action = "update_branch"
	ActRequestReview  Action = "request_review"
	ActAssign         Action = "assign"
	ActRerunFailed    Action = "rerun_failed"
	ActRerunAll       Action = "rerun_all"
	ActCIRuns         Action = "ci_runs"
)

// actionText holds the which-key and help text of each known action.
var actionText = map[Action]string{
	ActDown:           "Move down",
	ActUp:             "Move up",
	ActTop:            "Go to the top",
	ActBottom:         "Go to the bottom",
	ActHalfPageDown:   "Half page down",
	ActHalfPageUp:     "Half page up",
	ActPageDown:       "Page down",
	ActPageUp:         "Page up",
	ActFocusNext:      "Next pane",
	ActFocusPrev:      "Previous pane",
	ActFocusLeft:      "Focus the list pane",
	ActFocusRight:     "Focus the detail pane",
	ActNextSection:    "Next section",
	ActPrevSection:    "Previous section",
	ActNextItem:       "Next discussion item",
	ActPrevItem:       "Previous discussion item",
	ActNextTab:        "Next detail tab",
	ActPrevTab:        "Previous detail tab",
	ActNextPR:         "Open the next PR",
	ActPrevPR:         "Open the previous PR",
	ActToggleDiffWrap: "Toggle diff wrap",
	ActToggleFold:     "Fold or open",
	ActSelect:         "Open the PR, or fold the item",
	ActLoad:           "Load the PR, stay in the list",
	ActFind:           "Find a PR",
	ActFindNext:       "Next PR of the find query",
	ActFindPrev:       "Previous PR of the find query",
	ActHelp:           "Show the key help",
	ActCommand:        "Command line",
	ActApprove:        "Approve",
	ActMerge:          "Merge",
	ActComment:        "Comment",
	ActReply:          "Reply to the thread",
	ActQuoteReply:     "Quote reply",
	ActReaction:       "Add a reaction",
	ActResolve:        "Resolve the thread",
	ActOpen:           "Open in the browser",
	ActCopyURL:        "Copy the PR URL",
	ActReview:         "Review with revdiff",
	ActClaude:         "Claude /pr session",
	ActHideApproved:   "Hide approved PRs",
	ActHideDrafts:     "Hide draft PRs",
	ActBots:           "Bots: all, only, none",
	ActAuthorFilter:   "Author filter",
	ActLabelSort:      "Sort: update time or label",
	ActLabelFilter:    "Label filter",
	ActLoadMore:       "Load more PRs",
	ActQuit:           "Quit",
	ActRefresh:        "Refresh now",
	ActUpdateBranch:   "Update the branch",
	ActRequestReview:  "Request a review",
	ActAssign:         "Assign users",
	ActRerunFailed:    "Rerun the failed checks",
	ActRerunAll:       "Rerun all checks",
	ActCIRuns:         "CI runs of the default branch",
}

// customPrefix starts the action name of a custom command. An action name
// in a keymap file cannot have it, because actionText has no such name.
const customPrefix = "custom:"

// CustomAction returns the action of the custom command with the name.
func CustomAction(name string) Action {
	return Action(customPrefix + name)
}

// Custom returns the command name of a custom command action.
func (a Action) Custom() (string, bool) {
	return strings.CutPrefix(string(a), customPrefix)
}

// Text returns the which-key text of a. The text of a custom command is its
// name.
func (a Action) Text() string {
	if t, ok := actionText[a]; ok {
		return t
	}
	if name, ok := a.Custom(); ok {
		return name
	}
	return string(a)
}

// The key names. A key is the string of tea.KeyPressMsg.String(), for
// example "g", "G", "space", "enter", or "ctrl+d".
const (
	keyEsc   = "esc"
	keySpace = "space"
)

// Keymap holds the bindings. Do not change a Keymap after Default, Load, or
// WithCommands returns it: engines share it.
type Keymap struct {
	leader string
	// bind maps the keys of a sequence, joined with a space, to the action.
	// A key name never has a space in it ("space" is the space key).
	bind map[string]Action
}

// Leader returns the leader key.
func (k *Keymap) Leader() string {
	return k.leader
}

// Action returns the action of the one-key sequence key, or "".
func (k *Keymap) Action(key string) Action {
	return k.bind[key]
}

// KeysFor returns the display text of each key sequence that is bound to
// a, for example "j" and "<Down>", or "<Space>U" for "<leader>U". The
// leader shows as its key. The shortest sequence comes first. Sequences
// of one length are in sort order.
func (k *Keymap) KeysFor(a Action) []string {
	var seqs []string
	for seq, b := range k.bind {
		if b == a {
			seqs = append(seqs, seq)
		}
	}
	slices.SortFunc(seqs, func(x, y string) int {
		if n := strings.Count(x, " ") - strings.Count(y, " "); n != 0 {
			return n
		}
		if n := len(x) - len(y); n != 0 {
			return n
		}
		return strings.Compare(x, y)
	})
	out := make([]string, len(seqs))
	for i, seq := range seqs {
		var b strings.Builder
		for _, key := range strings.Split(seq, " ") {
			b.WriteString(DisplayKey(key))
		}
		out[i] = b.String()
	}
	return out
}

// display returns the keymap.toml text of the sequence map key seq. The
// leader key becomes "<leader>".
func (k *Keymap) display(seq string) string {
	var out strings.Builder
	for _, key := range strings.Split(seq, " ") {
		if key == k.leader {
			out.WriteString("<leader>")
			continue
		}
		out.WriteString(DisplayKey(key))
	}
	return out.String()
}

// Binding is one live key binding.
type Binding struct {
	// Keys is the keymap.toml text of the key sequence, for example "gg",
	// "<C-d>", or "<leader>U".
	Keys   string
	Action Action
}

// Bindings returns each binding of the keymap, sorted by Keys. Two key
// sequences of one action give two bindings.
func (k *Keymap) Bindings() []Binding {
	out := make([]Binding, 0, len(k.bind))
	for seq, a := range k.bind {
		out = append(out, Binding{Keys: k.display(seq), Action: a})
	}
	slices.SortFunc(out, func(a, b Binding) int { return strings.Compare(a.Keys, b.Keys) })
	return out
}

// seqKey returns the map key of a key sequence.
func seqKey(keys []string) string {
	return strings.Join(keys, " ")
}

// match is the result of a lookup.
type match int

const (
	matchNone   match = iota
	matchExact        // a binding has these keys
	matchPrefix       // a longer binding starts with these keys
)

// lookup finds keys.
func (k *Keymap) lookup(keys []string) (match, Action) {
	s := seqKey(keys)
	if a, ok := k.bind[s]; ok {
		return matchExact, a
	}
	for b := range k.bind {
		if strings.HasPrefix(b, s+" ") {
			return matchPrefix, ""
		}
	}
	return matchNone, ""
}

// Result is the result of one key.
type Result struct {
	// Action is the bound action that the key completes, or "".
	Action Action
	// Pending is true if the key started or continued a sequence that
	// waits for more keys. Start the which-key timer with Engine.Wait.
	Pending bool
}

// Engine is the key state: the pending prefix and the popup. The zero
// Engine is not valid; use NewEngine. Engine is a value type, so that a
// copy of a Bubble Tea model gets its own key state. The Keymap is shared.
type Engine struct {
	km         *Keymap
	pending    []string
	translated bool // a pending key came from another layout
	// id changes each time the pending prefix changes, so that an old
	// which-key timer does nothing.
	id    uint64
	popup bool
}

// NewEngine returns an engine with no pending prefix. A nil km uses
// Default.
func NewEngine(km *Keymap) Engine {
	if km == nil {
		km = Default()
	}
	return Engine{km: km}
}

// Keymap returns the keymap of the engine.
func (e *Engine) Keymap() *Keymap {
	return e.km
}

// Pending returns the keys of the pending prefix.
func (e *Engine) Pending() []string {
	return slices.Clone(e.pending)
}

// Reset clears the pending prefix and the popup.
func (e *Engine) Reset() {
	if len(e.pending) == 0 && !e.popup {
		return
	}
	e.pending = nil
	e.translated = false
	e.popup = false
	e.id++
}

// navigationBinding reports whether key can start or complete a motion
// at the current prefix, including user-defined sequences.
func (e *Engine) navigationBinding(key string) bool {
	seq := seqKey(append(slices.Clip(e.pending), key))
	for binding, action := range e.km.bind {
		if binding != seq && !strings.HasPrefix(binding, seq+" ") {
			continue
		}
		switch action {
		case ActDown, ActUp, ActTop, ActBottom, ActHalfPageDown, ActHalfPageUp,
			ActPageDown, ActPageUp, ActFocusNext, ActFocusPrev, ActFocusLeft, ActFocusRight,
			ActNextSection, ActPrevSection, ActNextItem, ActPrevItem, ActNextTab, ActPrevTab,
			ActNextPR, ActPrevPR, ActToggleFold, ActToggleDiffWrap, ActFind, ActFindNext, ActFindPrev:
			return true
		}
	}
	return false
}

// HasBinding reports whether key completes or extends the current sequence.
func (e *Engine) HasBinding(key string) bool {
	got, _ := e.km.lookup(append(slices.Clip(e.pending), key))
	return got != matchNone
}

// FeedLayout gives navigation priority to the physical key. Once a
// prefix was translated, even a literal suffix may only finish a motion.
func (e *Engine) FeedLayout(literal, physical string) Result {
	if literal == physical && !e.translated {
		return e.Feed(literal)
	}
	if e.navigationBinding(physical) {
		r := e.Feed(physical)
		e.translated = r.Pending
		return r
	}
	if e.translated || e.navigationBinding(literal) {
		e.Reset()
		return Result{}
	}
	return e.Feed(literal)
}

// Feed gives one key to the engine. key is tea.KeyPressMsg.String().
//
// Esc clears the pending prefix. A key that completes no sequence clears
// the pending prefix and gives no action.
func (e *Engine) Feed(key string) Result {
	if key == keyEsc {
		e.Reset()
		return Result{}
	}
	seq := append(slices.Clip(e.pending), key)
	switch got, a := e.km.lookup(seq); got {
	case matchExact:
		e.Reset()
		return Result{Action: a}
	case matchPrefix:
		e.pending = seq
		e.popup = false
		e.id++
		return Result{Pending: true}
	}
	e.Reset()
	return Result{}
}
