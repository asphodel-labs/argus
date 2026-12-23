package tui

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestReplyBoxShowsThread(t *testing.T) {
	env := newActionModel(t, actionPR())
	env.press("l", "J", "r")
	if env.m.Dialogs() != 0 || env.m.detail.compose == nil {
		t.Fatalf("dialogs %d, box %v: want the inline box", env.m.Dialogs(), env.m.detail.compose)
	}
	env.typeText("ok")
	got := detailText(env.m)
	// The thread opens, and the box comes after its last comment.
	first, second := strings.Index(got, "first"), strings.Index(got, "second")
	title, text := strings.Index(got, "Reply to a.go:3"), strings.Index(got, "│ ok")
	if first < 0 || second < first || title < second || text < title {
		t.Fatalf("the box is not under the thread:\n%s", got)
	}
	if !strings.Contains(got, "[ctrl+s] or [cmd+enter] send") {
		t.Fatalf("the box has no key help:\n%s", got)
	}
	env.send(ctrlS)
	wantCalls(t, env.gh.Calls(), "ReplyToThread T1 ok")
	if env.m.detail.compose != nil || strings.Contains(detailText(env.m), "Reply to a.go:3") {
		t.Fatal("the box stays open after the send")
	}
}

func TestReplyBoxErrorKeepsText(t *testing.T) {
	env := newActionModel(t, actionPR())
	env.gh.setErr("ReplyToThread", errors.New("boom"))
	env.press("l", "J", "r")
	env.typeText("ok")
	env.send(ctrlS)
	c := env.m.detail.compose
	if c == nil || c.d.value() != "ok" || c.d.sending {
		t.Fatalf("box after the error: %+v", c)
	}
	if got := detailText(env.m); !strings.Contains(got, "Error: boom") {
		t.Fatalf("the box shows no error:\n%s", got)
	}
}

func TestReplyBoxEscCloses(t *testing.T) {
	env := newActionModel(t, actionPR())
	env.press("l", "J", "r")
	env.typeText("x")
	env.press("esc")
	if env.m.detail.compose != nil || len(env.gh.Calls()) != 0 {
		t.Fatalf("esc: box %v calls %v", env.m.detail.compose, env.gh.Calls())
	}
	// The keys work in the detail pane again.
	env.press("J")
	if env.m.detail.cur != 1 {
		t.Fatalf("cur %d after J, want 1", env.m.detail.cur)
	}
}

func TestCommentBoxAtConversationEnd(t *testing.T) {
	env := newActionModel(t, actionPR())
	if env.m.detail.tab != tabOverview {
		t.Fatalf("setup: tab %v, want Overview", env.m.detail.tab)
	}
	env.press("c")
	if env.m.Dialogs() != 0 || env.m.Focus() != FocusDetail || env.m.detail.tab != tabDiscussions {
		t.Fatalf("dialogs %d focus %v tab %v", env.m.Dialogs(), env.m.Focus(), env.m.detail.tab)
	}
	env.typeText("hi")
	got := detailText(env.m)
	if review, box := strings.Index(got, "dave reviewed"), strings.Index(got, "Comment on acme/api#7"); review < 0 || box < review {
		t.Fatalf("the box is not at the end of the conversation:\n%s", got)
	}
	env.send(ctrlS)
	wantCalls(t, env.gh.Calls(), "AddComment PR_1 hi")
}

func TestCommentWithoutDetailIsModal(t *testing.T) {
	env := newActionModel(t, actionPR())
	delete(env.m.detail.cache, "PR_1")
	env.press("h", "c")
	if _, ok := env.m.topDialog().(*textDialog); !ok || env.m.detail.compose != nil {
		t.Fatalf("top %T box %v, want the modal dialog", env.m.topDialog(), env.m.detail.compose)
	}
}

func TestReplyBoxStaysOnScreen(t *testing.T) {
	env := newActionModel(t, actionPR())
	env.m.Update(tea.WindowSizeMsg{Width: 160, Height: 12})
	env.press("l", "J", "r")
	d := &env.m.detail
	for range 8 {
		env.typeText("a")
		env.press("enter")
	}
	if d.composeEnd < d.offset || d.composeEnd >= d.offset+d.height {
		t.Fatalf("box end %d is off the screen [%d, %d)", d.composeEnd, d.offset, d.offset+d.height)
	}
}

func TestReplyBoxPasteAndEditor(t *testing.T) {
	fakeEditor(t, `printf 'from editor' > "$1"`)
	env := newActionModel(t, actionPR())
	env.press("l", "J", "r")
	drive(env.m, func() tea.Cmd { _, c := env.m.Update(tea.PasteMsg{Content: "pasted"}); return c }())
	if v := env.m.detail.compose.d.value(); v != "pasted" {
		t.Fatalf("value %q after paste", v)
	}
	env.send(ctrlE)
	if got := detailText(env.m); !strings.Contains(got, "│ from editor") {
		t.Fatalf("the box has no editor text:\n%s", got)
	}
	env.send(ctrlS)
	wantCalls(t, env.gh.Calls(), "ReplyToThread T1 from editor")
}

func TestReplyBoxUnsentAsksBeforeQuit(t *testing.T) {
	env := newActionModel(t, actionPR())
	env.press("l", "J", "r")
	env.typeText("draft")
	env.press("ctrl+c")
	if _, ok := env.m.topDialog().(*confirmQuitDialog); !ok {
		t.Fatalf("top %T after ctrl+c, want the quit confirmation", env.m.topDialog())
	}
}

func TestReplyBoxKeepsUnsentText(t *testing.T) {
	env := newActionModel(t, actionPR())
	env.press("l", "J", "r")
	env.typeText("draft")
	// A click on the list moves the focus, then r on the second thread.
	env.m.focus = FocusList
	env.press("r")
	c := env.m.detail.compose
	if c == nil || c.key != "T1" || c.d.value() != "draft" || env.m.Focus() != FocusDetail {
		t.Fatalf("box %+v focus %v", c, env.m.Focus())
	}
	if msg := env.m.Status().Message(); msg != "send or close the open reply first" {
		t.Fatalf("message %q", msg)
	}
}
