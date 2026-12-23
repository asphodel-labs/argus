package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/asphodel-labs/argus/internal/gh"
	"github.com/asphodel-labs/argus/internal/model"
	"github.com/asphodel-labs/argus/internal/poller"
)

// fakeGitHub records each action call and returns the error of its name.
// AssignableUsers returns users and total for an empty query, and
// found[query] for other queries. A non-nil gate blocks AssignableUsers
// until the gate closes.
type fakeGitHub struct {
	mu        sync.Mutex
	calls     []string
	errs      map[string]error
	users     []model.Actor
	total     int
	found     map[string][]model.Actor
	suggested []model.Actor
	gate      chan struct{}
	branch    string
	runs      []model.WorkflowRun
}

func (f *fakeGitHub) record(name string, args ...any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	parts := []string{name}
	for _, a := range args {
		parts = append(parts, fmt.Sprint(a))
	}
	f.calls = append(f.calls, strings.Join(parts, " "))
	return f.errs[name]
}

func (f *fakeGitHub) setErr(name string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.errs == nil {
		f.errs = map[string]error{}
	}
	f.errs[name] = err
}

func (f *fakeGitHub) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fakeGitHub) Approve(_ context.Context, prID, body, commitOID string) error {
	return f.record("Approve", prID, body, commitOID)
}

func (f *fakeGitHub) Merge(_ context.Context, prID string, method model.MergeMethod, headSHA string) error {
	return f.record("Merge", prID, method, headSHA)
}

func (f *fakeGitHub) EnableAutoMerge(_ context.Context, prID string, method model.MergeMethod, headSHA string) error {
	return f.record("EnableAutoMerge", prID, method, headSHA)
}

func (f *fakeGitHub) AddComment(_ context.Context, subjectID, body string) error {
	return f.record("AddComment", subjectID, body)
}

func (f *fakeGitHub) ReplyToThread(_ context.Context, threadID, body string) error {
	return f.record("ReplyToThread", threadID, body)
}

func (f *fakeGitHub) AddReaction(_ context.Context, subjectID, content string) error {
	return f.record("AddReaction", subjectID, content)
}

func (f *fakeGitHub) ResolveThread(_ context.Context, threadID string) error {
	return f.record("ResolveThread", threadID)
}

func (f *fakeGitHub) UnresolveThread(_ context.Context, threadID string) error {
	return f.record("UnresolveThread", threadID)
}

func (f *fakeGitHub) RerunFailedJobs(_ context.Context, repo model.Repo, runID int64) error {
	return f.record("RerunFailedJobs", repo.FullName(), runID)
}

func (f *fakeGitHub) RerunWorkflow(_ context.Context, repo model.Repo, runID int64) error {
	return f.record("RerunWorkflow", repo.FullName(), runID)
}

func (f *fakeGitHub) UpdateBranch(_ context.Context, prID string, method gh.UpdateMethod, headSHA string) error {
	return f.record("UpdateBranch", prID, method, headSHA)
}

func (f *fakeGitHub) AssignableUsers(_ context.Context, owner, repo, query string) ([]model.Actor, int, error) {
	if f.gate != nil {
		<-f.gate
	}
	err := f.record("AssignableUsers", owner+"/"+repo, query)
	f.mu.Lock()
	defer f.mu.Unlock()
	if query == "" {
		return f.users, f.total, err
	}
	return f.found[query], len(f.found[query]), err
}

func (f *fakeGitHub) SuggestedReviewers(_ context.Context, prID string) ([]model.Actor, error) {
	err := f.record("SuggestedReviewers", prID)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.suggested, err
}

func (f *fakeGitHub) RequestReviews(_ context.Context, prID string, userIDs, teamIDs, botIDs []string) error {
	return f.record("RequestReviews", prID, userIDs, teamIDs, botIDs)
}

func (f *fakeGitHub) AddAssignees(_ context.Context, assignableID string, ids []string) error {
	return f.record("AddAssignees", assignableID, ids)
}

func (f *fakeGitHub) RemoveAssignees(_ context.Context, assignableID string, ids []string) error {
	return f.record("RemoveAssignees", assignableID, ids)
}

// fakeMemory is an in-memory MergeMemory.
type fakeMemory struct {
	mu      sync.Mutex
	methods map[string]model.MergeMethod
	err     error
}

func (f *fakeMemory) MergeMethod(repo string) (model.MergeMethod, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, ok := f.methods[repo]
	return m, ok
}

func (f *fakeMemory) SetMergeMethod(repo string, method model.MergeMethod) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.methods == nil {
		f.methods = map[string]model.MergeMethod{}
	}
	f.methods[repo] = method
	return f.err
}

// fakeRunner records each command and returns code.
type fakeRunner struct {
	mu     sync.Mutex
	calls  [][]string
	code   int
	stderr string
	err    error
	// stdout maps a full command line to its stdout.
	stdout map[string]string
}

func (r *fakeRunner) Run(_ context.Context, name string, args ...string) (string, string, int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	call := append([]string{name}, args...)
	r.calls = append(r.calls, call)
	return r.stdout[strings.Join(call, " ")], r.stderr, r.code, r.err
}

// actionPR is a PR of bob that the user can merge with MERGE or SQUASH.
func actionPR() model.PR {
	p := testPR("PR_1", "acme/api", 7, "Add retry", "bob")
	p.URL = "https://github.com/acme/api/pull/7"
	p.HeadSHA = "abc123"
	p.Mergeable = model.MergeableYes
	p.MergeStateStatus = "CLEAN"
	p.Rollup = model.CheckSuccess
	p.MergeMethods = []model.MergeMethod{model.MergeMethodMerge, model.MergeMethodSquash}
	p.Threads = []model.Thread{
		{ID: "T1", Path: "a.go", Line: 3, Comments: []model.Comment{
			{ID: "C1", Author: model.Actor{Login: "alice"}, Body: "first"},
			{ID: "C2", Author: model.Actor{Login: "bob"}, Body: "second"},
		}},
		{ID: "T2", Path: "b.go", Line: 9, IsResolved: true, Comments: []model.Comment{
			{ID: "C3", Author: model.Actor{Login: "alice"}, Body: "done"},
		}},
	}
	p.Comments = []model.Comment{{ID: "IC1", Author: model.Actor{Login: "carol"}, Body: "PR comment", CreatedAt: listNow}}
	p.Reviews = []model.Review{{ID: "RV1", Author: model.Actor{Login: "dave"}, State: "COMMENTED", Body: "review body", SubmittedAt: listNow.Add(time.Minute)}}
	return p
}

type actionEnv struct {
	m      *Model
	gh     *fakeGitHub
	det    *fakeDetailer
	mem    *fakeMemory
	runner *fakeRunner
}

// newActionModel returns a model with pr in the list. The cursor is on pr,
// pr is open, and its detail is loaded.
func newActionModel(t *testing.T, pr model.PR) *actionEnv {
	t.Helper()
	env := &actionEnv{
		gh:     &fakeGitHub{},
		det:    &fakeDetailer{prs: map[string]model.PR{pr.ID: pr}},
		mem:    &fakeMemory{},
		runner: &fakeRunner{},
	}
	env.m = mustNew(t, Options{
		Detail: env.det, GitHub: env.gh, Merges: env.mem, Runner: env.runner, OpenCommand: "open-url",
		Styles: testStyles(t), Me: "me", Now: fixedNow,
	})
	drive(env.m, env.m.update(tea.WindowSizeMsg{Width: 160, Height: 60}))
	env.m.list.setSnapshot(detailSnapshot(pr))
	env.press("j", "j", "enter")
	return env
}

// drive runs the command and gives each message to the model, until no
// command is left. A command that does not return in a short time, such
// as the timer of a status message, is skipped.
func drive(m *Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	ch := make(chan tea.Msg, 1)
	go func() { ch <- cmd() }()
	var msg tea.Msg
	select {
	case msg = <-ch:
	case <-time.After(200 * time.Millisecond):
		return
	}
	switch msg := msg.(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			drive(m, c)
		}
	case nil:
	default:
		_, next := m.Update(msg)
		drive(m, next)
	}
}

// press gives each key to the model and runs the commands. While a key
// prefix waits, the command is the which-key timer, so press skips it.
func (e *actionEnv) press(keys ...string) {
	for _, k := range keys {
		_, cmd := e.m.Update(key(k))
		if len(e.m.keys.Pending()) == 0 {
			drive(e.m, cmd)
		}
	}
}

func (e *actionEnv) send(msg tea.KeyPressMsg) {
	_, cmd := e.m.Update(msg)
	drive(e.m, cmd)
}

// typeText types each rune of s.
func (e *actionEnv) typeText(s string) {
	for _, r := range s {
		if r == ' ' {
			e.send(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
			continue
		}
		e.send(key(string(r)))
	}
}

var ctrlS = tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl}

func (e *actionEnv) dialogText() string {
	d := e.m.topDialog()
	if d == nil {
		if c := e.m.detail.compose; c != nil {
			lines := append([]string{c.d.title}, c.d.text(72)...)
			return ansi.Strip(strings.Join(append(lines, c.d.footer(72)...), "\n"))
		}
		return ""
	}
	return ansi.Strip(d.View(72))
}

// input returns the open text input: the top text dialog, or the inline
// box of the detail pane, or nil.
func (e *actionEnv) input() *textDialog {
	if d, ok := e.m.topDialog().(*textDialog); ok {
		return d
	}
	if c := e.m.detail.compose; c != nil {
		return c.d
	}
	return nil
}

// waitUntil polls cond until it is true or waitTimeout passes.
func waitUntil(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func wantCalls(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("calls:\n got %q\nwant %q", got, want)
	}
}

func TestMergePlan(t *testing.T) {
	base := actionPR()
	tests := []struct {
		name    string
		edit    func(*model.PR)
		blocked string
		auto    bool
	}{
		{"clean", func(*model.PR) {}, "", false},
		{"unstable", func(p *model.PR) { p.MergeStateStatus = "UNSTABLE"; p.Rollup = model.CheckFailure }, "", false},
		{"pending checks not required", func(p *model.PR) { p.Rollup = model.CheckPending }, "", false},
		{"open", func(p *model.PR) { p.State = "OPEN" }, "", false},
		{"merged", func(p *model.PR) { p.State = "MERGED" }, "the PR is not open", false},
		{"closed", func(p *model.PR) { p.State = "CLOSED" }, "the PR is not open", false},
		{"draft", func(p *model.PR) { p.IsDraft = true }, "draft", false},
		{"conflict", func(p *model.PR) { p.Mergeable = model.MergeableConflicting }, "conflicts", false},
		{"dirty", func(p *model.PR) { p.MergeStateStatus = "DIRTY" }, "conflicts", false},
		{"no methods", func(p *model.PR) { p.MergeMethods = nil }, "no merge method", false},
		{"blocked pending", func(p *model.PR) { p.MergeStateStatus = "BLOCKED"; p.Rollup = model.CheckPending }, "", true},
		{"blocked expected", func(p *model.PR) { p.MergeStateStatus = "BLOCKED"; p.Rollup = model.CheckExpected }, "", true},
		{"blocked", func(p *model.PR) { p.MergeStateStatus = "BLOCKED" }, "branch protection", false},
		{"behind", func(p *model.PR) { p.MergeStateStatus = "BEHIND" }, "behind", false},
		{"unknown state", func(p *model.PR) { p.MergeStateStatus = "UNKNOWN" }, "not computed", false},
		{"unknown mergeable", func(p *model.PR) { p.Mergeable = model.MergeableUnknown }, "not computed", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := base
			tt.edit(&p)
			blocked, auto := mergePlan(p, "<Space>U", false)
			if auto != tt.auto || (tt.blocked == "") != (blocked == "") || !strings.Contains(blocked, tt.blocked) {
				t.Fatalf("got %q %v, want %q %v", blocked, auto, tt.blocked, tt.auto)
			}
		})
	}
}

func TestMergePlanForce(t *testing.T) {
	tests := []struct {
		name    string
		edit    func(*model.PR)
		blocked string
	}{
		{"blocked", func(p *model.PR) { p.MergeStateStatus = "BLOCKED" }, ""},
		{"blocked pending", func(p *model.PR) { p.MergeStateStatus = "BLOCKED"; p.Rollup = model.CheckPending }, ""},
		{"behind", func(p *model.PR) { p.MergeStateStatus = "BEHIND" }, ""},
		{"closed", func(p *model.PR) { p.State = "CLOSED" }, "the PR is not open"},
		{"draft", func(p *model.PR) { p.IsDraft = true }, "draft"},
		{"dirty", func(p *model.PR) { p.MergeStateStatus = "DIRTY" }, "conflicts"},
		{"no methods", func(p *model.PR) { p.MergeMethods = nil }, "no merge method"},
		{"unknown", func(p *model.PR) { p.MergeStateStatus = "UNKNOWN" }, "not computed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := actionPR()
			tt.edit(&p)
			blocked, auto := mergePlan(p, "<Space>U", true)
			if auto || (tt.blocked == "") != (blocked == "") || !strings.Contains(blocked, tt.blocked) {
				t.Fatalf("got %q %v, want %q false", blocked, auto, tt.blocked)
			}
		})
	}
}

// newActionProgram starts a teatest program with pr in the list, the
// cursor on pr, pr open, and its detail loaded.
func newActionProgram(t *testing.T, pr model.PR, gh *fakeGitHub, mem *fakeMemory) (*teatest.TestModel, *fakeDetailer) {
	t.Helper()
	p := newFakePoller()
	det := &fakeDetailer{prs: map[string]model.PR{pr.ID: pr}}
	tm := teatest.NewTestModel(t, mustNew(t, Options{
		Poller: p, Detail: det, GitHub: gh, Merges: mem, Runner: &fakeRunner{},
		Styles: testStyles(t), Me: "me", Now: fixedNow,
	}), teatest.WithInitialTermSize(160, 50))
	p.ch <- poller.Update{Snapshot: detailSnapshot(pr)}
	waitForText(t, tm, "Needs my review")
	tm.Send(key("j"))
	tm.Send(key("j"))
	tm.Send(key("enter"))
	waitForText(t, tm, "Reviews:")
	return tm, det
}

func TestMergeDialogAllowed(t *testing.T) {
	gh := &fakeGitHub{}
	mem := &fakeMemory{methods: map[string]model.MergeMethod{"acme/api": model.MergeMethodSquash}}
	tm, det := newActionProgram(t, actionPR(), gh, mem)
	tm.Send(key("M"))
	waitForText(t, tm, "› squash and merge", "[y/enter] merge")
	tm.Send(key("y"))
	waitForText(t, tm, "merge acme/api#7: done")
	waitUntil(t, func() bool { return det.callCount() == 2 })
	tm.Send(key("q"))
	m := finalModel(t, tm)

	wantCalls(t, gh.Calls(), "Merge PR_1 SQUASH abc123")
	if got, _ := mem.MergeMethod("acme/api"); got != model.MergeMethodSquash {
		t.Fatalf("stored method %q", got)
	}
	if m.Dialogs() != 0 {
		t.Fatalf("%d dialogs open after the merge", m.Dialogs())
	}
	if n := det.callCount(); n != 2 {
		t.Fatalf("detail calls = %d, want 2 (load and refresh after the merge)", n)
	}
}

func TestMergeDialogMethodChoice(t *testing.T) {
	env := newActionModel(t, actionPR())
	env.press("M")
	if !strings.Contains(env.dialogText(), "› merge commit") {
		t.Fatalf("default is not the first method:\n%s", env.dialogText())
	}
	env.press("j", "j", "k", "j", "enter")
	wantCalls(t, env.gh.Calls(), "Merge PR_1 SQUASH abc123")
	if got, _ := env.mem.MergeMethod("acme/api"); got != model.MergeMethodSquash {
		t.Fatalf("stored method %q", got)
	}
}

func TestMergeDialogLastMethodNotAllowed(t *testing.T) {
	env := newActionModel(t, actionPR())
	env.mem.methods = map[string]model.MergeMethod{"acme/api": model.MergeMethodRebase}
	env.press("M")
	got := env.dialogText()
	if !strings.Contains(got, "› merge commit") || strings.Contains(got, "rebase") {
		t.Fatalf("dialog shows a method that is not allowed:\n%s", got)
	}
}

func TestMergeDialogBlocked(t *testing.T) {
	pr := actionPR()
	pr.MergeStateStatus = "BLOCKED"
	gh := &fakeGitHub{}
	tm, _ := newActionProgram(t, pr, gh, &fakeMemory{})
	tm.Send(key("M"))
	waitForText(t, tm, "Blocked: branch protection blocks the merge")
	tm.Send(key("y"))
	tm.Send(key("enter"))
	tm.Send(key("esc"))
	tm.Send(key("q"))
	m := finalModel(t, tm)
	wantCalls(t, gh.Calls())
	if m.Dialogs() != 0 {
		t.Fatalf("%d dialogs open", m.Dialogs())
	}
}

func TestMergeDialogAutoMerge(t *testing.T) {
	pr := actionPR()
	pr.MergeStateStatus = "BLOCKED"
	pr.Rollup = model.CheckPending
	gh := &fakeGitHub{}
	mem := &fakeMemory{}
	tm, _ := newActionProgram(t, pr, gh, mem)
	tm.Send(key("M"))
	waitForText(t, tm, "Checks are pending", "[y/enter] enable auto-merge")
	tm.Send(key("enter"))
	waitForText(t, tm, "enable auto-merge for acme/api#7: done")
	tm.Send(key("q"))
	finalModel(t, tm)
	wantCalls(t, gh.Calls(), "EnableAutoMerge PR_1 MERGE abc123")
	if got, _ := mem.MergeMethod("acme/api"); got != model.MergeMethodMerge {
		t.Fatalf("stored method %q", got)
	}
}

func TestMergeErrorKeepsDialog(t *testing.T) {
	env := newActionModel(t, actionPR())
	env.gh.setErr("Merge", errors.New("head moved"))
	env.mem.err = errors.New("unused")
	env.press("M", "y")
	if env.m.Dialogs() != 1 || !strings.Contains(env.dialogText(), "Error: head moved") {
		t.Fatalf("dialog after error:\n%s", env.dialogText())
	}
	if _, ok := env.mem.MergeMethod("acme/api"); ok {
		t.Fatal("failed merge stored the method")
	}
	env.gh.setErr("Merge", nil)
	env.press("y")
	if env.m.Dialogs() != 0 {
		t.Fatal("dialog open after the retry")
	}
	if msg := env.m.Status().Message(); !strings.Contains(msg, "merge acme/api#7: done; save merge method: unused") {
		t.Fatalf("message %q", msg)
	}
}

func TestApproveHiddenOnOwnPR(t *testing.T) {
	pr := actionPR()
	pr.Author.Login = "Me"
	gh := &fakeGitHub{}
	tm, _ := newActionProgram(t, pr, gh, &fakeMemory{})
	tm.Send(key("A"))
	waitForText(t, tm, "you cannot approve your own PR")
	tm.Send(key("q"))
	m := finalModel(t, tm)
	if m.Dialogs() != 0 {
		t.Fatalf("%d dialogs open", m.Dialogs())
	}
	wantCalls(t, gh.Calls())
}

func TestApproveWithAndWithoutBody(t *testing.T) {
	env := newActionModel(t, actionPR())
	env.press("A")
	env.typeText("looks good")
	env.send(ctrlS)
	env.press("A")
	env.send(ctrlS)
	wantCalls(t, env.gh.Calls(), "Approve PR_1 looks good ", "Approve PR_1  ")
	if env.m.Dialogs() != 0 {
		t.Fatal("approve dialog is open")
	}
}

func TestCommentErrorKeepsText(t *testing.T) {
	gh := &fakeGitHub{}
	gh.setErr("AddComment", errors.New("boom"))
	tm, _ := newActionProgram(t, actionPR(), gh, &fakeMemory{})
	tm.Send(key("c"))
	waitForText(t, tm, "Comment on acme/api#7")
	for _, k := range []string{"h", "i", "q"} {
		tm.Send(key(k))
	}
	tm.Send(ctrlS)
	waitForText(t, tm, "Error: boom")
	tm.Send(key("esc"))
	tm.Send(key("q"))
	m := finalModel(t, tm)
	wantCalls(t, gh.Calls(), "AddComment PR_1 hiq")
	// esc closed the dialog that kept the text.
	if m.Dialogs() != 0 {
		t.Fatalf("%d dialogs open", m.Dialogs())
	}
}

func TestCommentErrorKeepsTextSync(t *testing.T) {
	env := newActionModel(t, actionPR())
	env.gh.setErr("AddComment", errors.New("boom"))
	env.press("c")
	env.send(ctrlS)
	if !strings.Contains(env.dialogText(), "type a text first") {
		t.Fatalf("empty comment:\n%s", env.dialogText())
	}
	env.typeText("ab")
	env.press("enter", "c", "x", "backspace")
	env.send(ctrlS)
	d := env.input()
	if d.value() != "ab\nc" || d.sending || !strings.Contains(env.dialogText(), "Error: boom") {
		t.Fatalf("dialog after error: text %q sending %v\n%s", d.value(), d.sending, env.dialogText())
	}
	env.gh.setErr("AddComment", nil)
	env.send(ctrlS)
	wantCalls(t, env.gh.Calls(), "AddComment PR_1 ab\nc", "AddComment PR_1 ab\nc")
	if env.m.Dialogs() != 0 {
		t.Fatal("dialog open after success")
	}
	if got := env.det.callCount(); got != 2 {
		t.Fatalf("detail calls = %d, want 2", got)
	}
}

// TestTextDialogEscWhileSending checks that esc does not close a text
// dialog while its text is sent.
func TestTextDialogEscWhileSending(t *testing.T) {
	env := newActionModel(t, actionPR())
	env.press("c")
	env.typeText("hi")
	_, send := env.m.Update(ctrlS)
	env.press("esc")
	if d := env.input(); d == nil || !d.sending {
		t.Fatalf("top %T after esc while sending", env.m.topDialog())
	}
	drive(env.m, send)
	if env.m.Dialogs() != 0 {
		t.Fatalf("%d dialogs open after the send", env.m.Dialogs())
	}
	wantCalls(t, env.gh.Calls(), "AddComment PR_1 hi")
}

func TestTextDialogPasteAndUnsent(t *testing.T) {
	env := newActionModel(t, actionPR())
	env.press("c")
	drive(env.m, func() tea.Cmd { _, c := env.m.Update(tea.PasteMsg{Content: "line1\r\nline2"}); return c }())
	d := env.input()
	if d.value() != "line1\nline2" || !d.Unsent() {
		t.Fatalf("text %q unsent %v", d.value(), d.Unsent())
	}
	// q types a q and does not quit.
	env.press("q")
	if d.value() != "line1\nline2q" {
		t.Fatalf("text %q", d.value())
	}
}

func TestActionResultAfterDialogClosed(t *testing.T) {
	env := newActionModel(t, actionPR())
	d := &textDialog{}
	drive(env.m, func() tea.Cmd {
		_, c := env.m.Update(actionDoneMsg{origin: d, prID: "PR_1", desc: "comment", err: errors.New("late")})
		return c
	}())
	if msg := env.m.Status().Message(); msg != "comment failed: late" {
		t.Fatalf("message %q", msg)
	}
}

func TestActionNeedsOpenedPRAndDetail(t *testing.T) {
	env := &actionEnv{gh: &fakeGitHub{}, runner: &fakeRunner{}}
	env.m = mustNew(t, Options{GitHub: env.gh, Runner: env.runner, OpenCommand: "open-url", Styles: testStyles(t), Me: "me", Now: fixedNow})
	env.m.list.setSnapshot(detailSnapshot(actionPR()))
	// The cursor is on the section row, so no PR is open.
	for _, k := range []string{"A", "M", "space f", "space F", "c", "r", "+", "x", "o"} {
		env.press(strings.Fields(k)...)
		if msg := env.m.Status().Message(); msg != "move the cursor to a PR" {
			t.Fatalf("%s: message %q", k, msg)
		}
	}
	if env.m.Dialogs() != 0 || len(env.gh.Calls()) != 0 || len(env.runner.calls) != 0 {
		t.Fatal("an action key without an opened PR did something")
	}

	// The cursor on the PR opens it, but the detail is not loaded.
	env.press("j", "j", "M")
	if msg := env.m.Status().Message(); msg != "the PR detail is not loaded yet" {
		t.Fatalf("message %q", msg)
	}
	if env.m.Dialogs() != 0 {
		t.Fatal("merge dialog opened without a detail")
	}
}

func TestActionKeysUsePRUnderCursor(t *testing.T) {
	a := actionPR()
	b := testPR("PR_2", "acme/api", 8, "Other change", "carol")
	b.URL = "https://github.com/acme/api/pull/8"
	env := &actionEnv{
		gh:     &fakeGitHub{},
		det:    &fakeDetailer{prs: map[string]model.PR{a.ID: a, b.ID: b}},
		runner: &fakeRunner{},
	}
	env.m = mustNew(t, Options{
		Detail: env.det, GitHub: env.gh, Runner: env.runner, OpenCommand: "open-url",
		Styles: testStyles(t), Me: "me", Now: fixedNow,
	})
	drive(env.m, env.m.update(tea.WindowSizeMsg{Width: 160, Height: 60}))
	env.m.list.setSnapshot(detailSnapshot(a, b))
	// Rows: section, group, PR_1, PR_2. Load PR_1, then move to PR_2.
	env.press("j", "j", "space", "l", "j")
	if selectedID(t, env.m) != "PR_2" {
		t.Fatal("setup: the cursor is not on PR_2")
	}
	env.press("o")
	if len(env.runner.calls) != 1 || env.runner.calls[0][1] != b.URL {
		t.Fatalf("runner calls %q, want the URL of PR_2", env.runner.calls)
	}
	env.press("A")
	env.typeText("ok")
	env.send(ctrlS)
	wantCalls(t, env.gh.Calls(), "Approve PR_2 ok ")

	// A cursor on the section row keeps PR_2 as the target.
	env.press("g", "g", "o")
	if len(env.runner.calls) != 2 || env.runner.calls[1][1] != b.URL {
		t.Fatalf("runner calls %q, want the URL of PR_2 again", env.runner.calls)
	}
}

func TestRerun(t *testing.T) {
	pr := actionPR()
	pr.Checks = []model.Check{
		{Name: "build", Status: "COMPLETED", Conclusion: "FAILURE", WorkflowRunID: 11, Rerunnable: true},
		{Name: "test", Status: "COMPLETED", Conclusion: "TIMED_OUT", WorkflowRunID: 11, Rerunnable: true},
		{Name: "lint", Status: "COMPLETED", Conclusion: "SUCCESS", WorkflowRunID: 12, Rerunnable: true},
		{Name: "circleci", Status: "COMPLETED", Conclusion: "FAILURE"},
		{Name: "running", Status: "IN_PROGRESS", WorkflowRunID: 13, Rerunnable: true},
	}
	env := newActionModel(t, pr)
	env.press("space", "f")
	wantCalls(t, env.gh.Calls(), "RerunFailedJobs acme/api 11")
	if msg := env.m.Status().Message(); msg != "rerun failed jobs of 1 run(s) of acme/api#7: done; rerun not supported: circleci" {
		t.Fatalf("message %q", msg)
	}
	env.gh.calls = nil
	env.press("space", "F")
	wantCalls(t, env.gh.Calls(), "RerunWorkflow acme/api 11", "RerunWorkflow acme/api 12", "RerunWorkflow acme/api 13")
}

func TestRerunNotSupported(t *testing.T) {
	pr := actionPR()
	pr.Checks = []model.Check{{Name: "circleci", Status: "COMPLETED", Conclusion: "FAILURE"}}
	env := newActionModel(t, pr)
	env.press("space", "f")
	wantCalls(t, env.gh.Calls())
	if msg := env.m.Status().Message(); msg != "rerun not supported: circleci" {
		t.Fatalf("message %q", msg)
	}

	pr.Checks = []model.Check{{Name: "ok", Status: "COMPLETED", Conclusion: "SUCCESS", WorkflowRunID: 1, Rerunnable: true}}
	env = newActionModel(t, pr)
	env.press("space", "f")
	if msg := env.m.Status().Message(); msg != "no failed checks on acme/api#7" {
		t.Fatalf("message %q", msg)
	}
	pr.Checks = nil
	env = newActionModel(t, pr)
	env.press("space", "F")
	if msg := env.m.Status().Message(); msg != "no checks on acme/api#7" {
		t.Fatalf("message %q", msg)
	}
}

func TestRerunError(t *testing.T) {
	pr := actionPR()
	pr.Checks = []model.Check{{Name: "b", Status: "COMPLETED", Conclusion: "FAILURE", WorkflowRunID: 5, Rerunnable: true}}
	env := newActionModel(t, pr)
	env.gh.setErr("RerunFailedJobs", errors.New("403"))
	env.press("space", "f")
	if msg := env.m.Status().Message(); msg != "rerun failed jobs of 1 run(s) of acme/api#7 failed: 403" {
		t.Fatalf("message %q", msg)
	}
}

func TestItemActionsNeedCurrentItem(t *testing.T) {
	env := newActionModel(t, actionPR())
	env.press("l", "l")
	if env.m.detail.tab != tabCI {
		t.Fatalf("tab %v after l l, want CI", env.m.detail.tab)
	}
	for _, k := range []string{"r", "x", "+"} {
		env.press(k)
		if msg := env.m.Status().Message(); msg != "open Discussions with h" {
			t.Fatalf("%s: message %q", k, msg)
		}
	}
}

func TestReplyResolveReactOnThreads(t *testing.T) {
	env := newActionModel(t, actionPR())
	env.press("l", "J", "r")
	if !strings.Contains(env.dialogText(), "Reply to a.go:3") {
		t.Fatalf("reply dialog:\n%s", env.dialogText())
	}
	env.typeText("ok")
	env.send(ctrlS)
	env.press("x")
	env.press("+", "j", "enter")
	env.press("J", "x")
	env.press("+", "1")
	wantCalls(t, env.gh.Calls(),
		"ReplyToThread T1 ok",
		"ResolveThread T1",
		"AddReaction C2 THUMBS_DOWN",
		"UnresolveThread T2",
		"AddReaction C3 THUMBS_UP",
	)
	if env.m.Dialogs() != 0 {
		t.Fatal("dialog open")
	}
}

func TestReactOnCommentAndReview(t *testing.T) {
	env := newActionModel(t, actionPR())
	env.press("l", "J", "J", "J")
	env.press("x")
	if msg := env.m.Status().Message(); !strings.HasPrefix(msg, "x resolves a review thread") {
		t.Fatalf("message %q", msg)
	}
	env.press("+")
	if !strings.Contains(env.dialogText(), "React to the comment") {
		t.Fatalf("picker:\n%s", env.dialogText())
	}
	env.press("8")
	env.press("J", "+")
	if !strings.Contains(env.dialogText(), "React to the review") {
		t.Fatalf("picker:\n%s", env.dialogText())
	}
	env.press("k", "j", "j", "enter")
	wantCalls(t, env.gh.Calls(), "AddReaction IC1 EYES", "AddReaction RV1 LAUGH")
}

func TestReactionErrorKeepsPicker(t *testing.T) {
	env := newActionModel(t, actionPR())
	env.gh.setErr("AddReaction", errors.New("nope"))
	env.press("l", "J", "+", "2")
	if env.m.Dialogs() != 1 || !strings.Contains(env.dialogText(), "Error: nope") {
		t.Fatalf("picker after error:\n%s", env.dialogText())
	}
}

func TestOpenBrowser(t *testing.T) {
	env := newActionModel(t, actionPR())
	env.press("o")
	if len(env.runner.calls) != 1 || !slices.Equal(env.runner.calls[0], []string{"open-url", "https://github.com/acme/api/pull/7"}) {
		t.Fatalf("runner calls %q", env.runner.calls)
	}
	if got := env.det.callCount(); got != 1 {
		t.Fatalf("o refreshed the detail: %d calls", got)
	}
	env.runner.code, env.runner.stderr = 3, "no browser\n"
	env.press("o")
	if msg := env.m.Status().Message(); msg != "open acme/api#7 failed: open-url exited with code 3: no browser" {
		t.Fatalf("message %q", msg)
	}
	env.runner.code, env.runner.err = 0, errors.New("not found")
	env.press("o")
	if msg := env.m.Status().Message(); msg != "open acme/api#7 failed: not found" {
		t.Fatalf("message %q", msg)
	}
	wantCalls(t, env.gh.Calls())
}

func TestActionsWithoutGitHub(t *testing.T) {
	env := &actionEnv{m: mustNew(t, Options{Styles: testStyles(t), Me: "me", Now: fixedNow})}
	env.m.list.setSnapshot(detailSnapshot(actionPR()))
	env.press("j", "j", "enter", "A")
	if msg := env.m.Status().Message(); msg != "GitHub actions are not available" {
		t.Fatalf("message %q", msg)
	}
	env.press("o")
	if msg := env.m.Status().Message(); msg != "cannot open a browser" {
		t.Fatalf("message %q", msg)
	}
}

func TestOpenCommandDefault(t *testing.T) {
	if got := openCommand(); got != "open" && got != "xdg-open" {
		t.Fatalf("open command %q", got)
	}
}

func TestUpdateBranchDialog(t *testing.T) {
	for _, c := range []struct {
		name string
		keys []string
		call string
		desc string
	}{
		{"merge", []string{"enter"}, "UpdateBranch PR_1 MERGE abc123", "update branch of acme/api#7: done"},
		{"rebase", []string{"j", "y"}, "UpdateBranch PR_1 REBASE abc123", "rebase branch of acme/api#7: done"},
	} {
		t.Run(c.name, func(t *testing.T) {
			env := newActionModel(t, actionPR())
			env.press("space", "U")
			text := env.dialogText()
			for _, want := range []string{"Update branch acme/api#7: Add retry", "› merge the base branch", "rebase on the base branch", "[y/enter] update"} {
				if !strings.Contains(text, want) {
					t.Fatalf("dialog has no %q:\n%s", want, text)
				}
			}
			env.press(c.keys...)
			wantCalls(t, env.gh.Calls(), c.call)
			if env.m.Dialogs() != 0 {
				t.Fatal("dialog open after the update")
			}
			if msg := env.m.Status().Message(); msg != c.desc {
				t.Fatalf("message %q, want %q", msg, c.desc)
			}
			if env.det.callCount() != 2 {
				t.Fatalf("detail calls = %d, want a refresh", env.det.callCount())
			}
		})
	}
}

func TestUpdateBranchErrorKeepsDialog(t *testing.T) {
	env := newActionModel(t, actionPR())
	env.gh.setErr("UpdateBranch", errors.New("There are no new commits on the base branch."))
	env.press("space", "U", "y")
	if env.m.Dialogs() != 1 || !strings.Contains(env.dialogText(), "Error: There are no new commits") {
		t.Fatalf("dialog after error:\n%s", env.dialogText())
	}
	env.press("esc")
	if env.m.Dialogs() != 0 {
		t.Fatal("esc did not close the dialog")
	}
}

func TestUpdateBranchBlockedOnClosedPR(t *testing.T) {
	for _, state := range []string{"CLOSED", "MERGED"} {
		t.Run(state, func(t *testing.T) {
			pr := actionPR()
			pr.State = state
			env := newActionModel(t, pr)
			env.press("space", "U")
			if text := env.dialogText(); !strings.Contains(text, "Blocked: the PR is not open") || !strings.Contains(text, "[esc] close") {
				t.Fatalf("dialog:\n%s", text)
			}
			env.press("y", "enter", "esc")
			wantCalls(t, env.gh.Calls())
			if env.m.Dialogs() != 0 {
				t.Fatal("esc did not close the dialog")
			}
		})
	}
}

func TestUpdateBranchNotBlockedWhenBehind(t *testing.T) {
	pr := actionPR()
	pr.MergeStateStatus = "BEHIND"
	env := newActionModel(t, pr)
	env.press("M")
	if text := strings.Join(strings.Fields(env.dialogText()), " "); !strings.Contains(text, "press <Space>U to update it") {
		t.Fatalf("merge dialog:\n%s", text)
	}
	env.press("esc", "space", "U", "y")
	wantCalls(t, env.gh.Calls(), "UpdateBranch PR_1 MERGE abc123")
}

func (f *fakeGitHub) ConvertToDraft(_ context.Context, prID string) error {
	return f.record("ConvertToDraft", prID)
}

func (f *fakeGitHub) MarkReady(_ context.Context, prID string) error {
	return f.record("MarkReady", prID)
}

func (f *fakeGitHub) ClosePR(_ context.Context, prID string) error {
	return f.record("ClosePR", prID)
}

func (f *fakeGitHub) DefaultBranch(_ context.Context, repo model.Repo) (string, error) {
	err := f.record("DefaultBranch", repo.FullName())
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.branch, err
}

func (f *fakeGitHub) BranchRuns(_ context.Context, repo model.Repo, branch string, n int) ([]model.WorkflowRun, error) {
	err := f.record("BranchRuns", repo.FullName(), branch, n)
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.runs), err
}

func TestTextDialogEditInMiddle(t *testing.T) {
	env := newActionModel(t, actionPR())
	env.press("c")
	env.typeText("ac")
	env.send(tea.KeyPressMsg{Code: tea.KeyLeft})
	env.typeText("b")
	d := env.input()
	if d.value() != "abc" {
		t.Fatalf("text %q, want abc", d.value())
	}
	// A paste goes to the cursor too.
	env.send(tea.KeyPressMsg{Code: tea.KeyHome})
	drive(env.m, func() tea.Cmd { _, c := env.m.Update(tea.PasteMsg{Content: "x\r\ny"}); return c }())
	if d.value() != "x\nyabc" {
		t.Fatalf("text after paste %q", d.value())
	}
	env.send(ctrlS)
	wantCalls(t, env.gh.Calls(), "AddComment PR_1 x\nyabc")
}

func TestTextDialogSetText(t *testing.T) {
	d := &textDialog{}
	d.setText("@bob\n\n> hi\n\n")
	d.Update(key("x"))
	if got := d.value(); got != "@bob\n\n> hi\n\nx" {
		t.Fatalf("text %q: the cursor is not at the end", got)
	}
	if !d.Unsent() {
		t.Fatal("text with a quote is not unsent")
	}
}

func TestTextDialogManyLines(t *testing.T) {
	d := &textDialog{}
	for range textLines + 5 {
		d.Update(key("a"))
		d.Update(key("enter"))
	}
	if got := strings.Count(d.value(), "\n"); got != textLines+5 {
		t.Fatalf("new lines = %d, want %d", got, textLines+5)
	}
	// The input shows at most textLines lines.
	if got := strings.Count(ansi.Strip(d.View(40)), "\n"); got > textLines+4 {
		t.Fatalf("view has %d lines", got+1)
	}
}

func TestQuoteReply(t *testing.T) {
	for _, tc := range []struct {
		name  string
		keys  []string
		title string
		text  string
		call  string
	}{
		{"r on a PR comment", []string{"J", "J", "J", "r"}, "Quote reply to carol", "@carol\n\n> PR comment\n\n", "AddComment PR_1 @carol\n\n> PR comment\n\nok"},
		{"r on a review", []string{"J", "J", "J", "J", "r"}, "Quote reply to dave", "@dave\n\n> review body\n\n", "AddComment PR_1 @dave\n\n> review body\n\nok"},
		{"leader r on a PR comment", []string{"J", "J", "J", "space", "r"}, "Quote reply to carol", "@carol\n\n> PR comment\n\n", "AddComment PR_1 @carol\n\n> PR comment\n\nok"},
		{"leader r on a thread", []string{"J", "space", "r"}, "Reply to a.go:3", "@bob\n\n> second\n\n", "ReplyToThread T1 @bob\n\n> second\n\nok"},
		{"r on a thread", []string{"J", "r"}, "Reply to a.go:3", "", "ReplyToThread T1 ok"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newActionModel(t, actionPR())
			env.press("l")
			env.press(tc.keys...)
			d := env.input()
			if d == nil {
				t.Fatalf("top %T, status %q", env.m.topDialog(), env.m.Status().Message())
			}
			if d.title != tc.title || d.value() != tc.text {
				t.Fatalf("dialog %q text %q, want %q %q", d.title, d.value(), tc.title, tc.text)
			}
			env.typeText("ok")
			env.send(ctrlS)
			wantCalls(t, env.gh.Calls(), tc.call)
		})
	}
}

func TestQuote(t *testing.T) {
	for _, tc := range []struct{ author, body, want string }{
		{"bob", "one\r\n\ntwo  \n", "@bob\n\n> one\n>\n> two\n\n"},
		{"", "x", "@ghost\n\n> x\n\n"},
	} {
		if got := quote(tc.author, tc.body); got != tc.want {
			t.Errorf("quote(%q, %q) = %q, want %q", tc.author, tc.body, got, tc.want)
		}
	}
}

func TestThreadRefOutdated(t *testing.T) {
	for _, tc := range []struct {
		th   model.Thread
		want string
	}{
		{model.Thread{Path: "a.go", Line: 3, OriginalLine: 2}, "a.go:3"},
		{model.Thread{Path: "a.go", OriginalLine: 2, Outdated: true}, "a.go:2"},
		{model.Thread{Path: "a.go"}, "a.go"},
	} {
		if got := threadRef(tc.th); got != tc.want {
			t.Errorf("threadRef(%+v) = %q, want %q", tc.th, got, tc.want)
		}
	}
}

func TestScrolledThreadActions(t *testing.T) {
	setup := func(where string) *actionEnv {
		env := newActionModel(t, longThreadPR())
		env.m.Update(tea.WindowSizeMsg{Width: 160, Height: 12})
		env.press("l", "J")
		openAll(env.m)
		env.press("down", "j")
		d := &env.m.detail
		if where != "inside" {
			for i := 0; i < len(d.lines) && d.cur == 0; i++ {
				env.press("down")
			}
			if d.cur != 1 {
				t.Fatal("did not reach thread B")
			}
		}
		if where == "back" {
			env.press("up")
		}
		return env
	}
	for _, tc := range []struct{ where, id, body string }{
		{"inside", "A", "line 9"}, {"next", "B", "short"}, {"back", "A", "line 9"},
	} {
		for _, quote := range []bool{false, true} {
			env := setup(tc.where)
			prefix := ""
			if quote {
				env.press("space")
				prefix = "@bob\n\n> " + tc.body + "\n\n"
			}
			env.press("r")
			if c := env.m.detail.compose; c == nil || c.key != tc.id {
				t.Fatalf("%s: %s", tc.where, env.dialogText())
			}
			env.typeText("ok")
			env.send(ctrlS)
			wantCalls(t, env.gh.Calls(), "ReplyToThread "+tc.id+" "+prefix+"ok")
		}
	}
	env := setup("next")
	m := env.m
	d := &m.detail
	if !strings.HasPrefix(headerLine(t, m, "b.go"), "›▾") {
		t.Fatal(detailText(m))
	}
	env.press("enter")
	if !strings.HasPrefix(headerLine(t, m, "b.go"), "›▸") {
		t.Fatal(detailText(m))
	}
	env.press("space", "r")
	if c := d.compose; c == nil || c.key != "B" || !strings.Contains(c.d.value(), "> short") {
		t.Fatal(env.dialogText())
	}
	env.press("esc", "r")
	env.typeText("ok")
	env.send(ctrlS)
	env.press("+", "1", "x")
	wantCalls(t, env.gh.Calls(), "ReplyToThread B ok", "AddReaction B0 THUMBS_UP", "ResolveThread B")
}

func TestCmdEnter(t *testing.T) {
	cmdEnter := tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModSuper}
	for _, key := range []tea.KeyPressMsg{ctrlS, cmdEnter} {
		t.Run(key.String(), func(t *testing.T) {
			for _, tc := range []struct {
				name       string
				keys       []string
				body, want string
			}{
				{"approval", []string{"A"}, "ok", "Approve PR_1 ok "},
				{"empty approval", []string{"A"}, "", "Approve PR_1  "},
				{"thread", []string{"l", "J", "r"}, "ok", "ReplyToThread T1 ok"},
				{"quote", []string{"l", "J", "J", "J", "r"}, "ok", "AddComment PR_1 @carol\n\n> PR comment\n\nok"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					env := newActionModel(t, actionPR())
					env.press(tc.keys...)
					if tc.keys[0] == "A" {
						checkSubmitHint(t, env.dialogText())
					} else {
						checkSubmitHint(t, detailText(env.m))
					}
					env.typeText(tc.body)
					env.send(key)
					wantCalls(t, env.gh.Calls(), tc.want)
				})
			}
			t.Run("comment", func(t *testing.T) {
				env := newActionModel(t, actionPR())
				env.press("c")
				checkSubmitHint(t, env.dialogText())
				env.send(key)
				if env.input().err != errEmptyText {
					t.Fatal("empty comment accepted")
				}
				env.press("a", "enter", "b", "x", "backspace")
				_, send := env.m.Update(key)
				if _, again := env.m.Update(key); again != nil {
					t.Fatal("duplicate send")
				}
				send()
				wantCalls(t, env.gh.Calls(), "AddComment PR_1 a\nb")
			})
			t.Run("editor", func(t *testing.T) {
				env := newActionModel(t, actionPR())
				env.press("c", "esc")
				if env.m.Dialogs() != 0 {
					t.Fatal("esc left the comment dialog open")
				}
				env.press("c")
				d := env.input()
				d.fromEditor, d.edited = true, "one\n\ttwo\n"
				checkSubmitHint(t, env.dialogText())
				env.send(key)
				wantCalls(t, env.gh.Calls(), "AddComment PR_1 one\n\ttwo")
			})
			t.Run("clean revdiff", func(t *testing.T) {
				env := newReviewEnv(t, reviewPR(), &fakeReviewer{})
				env.press("v")
				env.typeText("ok")
				env.send(key)
				wantCalls(t, env.gh.Calls(), "Approve PR_1 ok abc123")
			})
			t.Run("review", func(t *testing.T) { checkReviewSubmit(t, key) })
		})
	}
}

func checkSubmitHint(t *testing.T, view string) {
	t.Helper()
	if !strings.Contains(view, "[ctrl+s]") || !strings.Contains(view, "[cmd+enter]") {
		t.Fatalf("missing submission shortcuts in %s", view)
	}
}

func TestTextDialogFooterWrap(t *testing.T) {
	check := func(view string, width int) {
		t.Helper()
		view = ansi.Strip(view)
		for _, line := range strings.Split(view, "\n") {
			if ansi.StringWidth(line) > width {
				t.Fatalf("line exceeds %d columns: %q", width, line)
			}
		}
		checkSubmitHint(t, view)
		help := strings.Join(strings.Fields(strings.ReplaceAll(view, "│", "")), " ")
		if !strings.HasSuffix(help, "[esc] cancel") {
			t.Fatalf("missing cancellation hint in %q", view)
		}
	}
	for _, width := range []int{72, 40} {
		for _, d := range []*textDialog{{}, {optional: true}, {fromEditor: true, edited: "reply"}} {
			check(d.View(width), width)
		}
	}

	pr := actionPR()
	pane := detailPane{
		styles:  testStyles(t),
		compose: &composeBox{d: &textDialog{}, prID: pr.ID, key: "T1"},
	}
	b := detailBuilder{d: &pane, width: 40}
	b.composer(pr, "T1")
	check(strings.Join(b.lines, "\n"), b.width)
}
