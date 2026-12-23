package tui

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/asphodel-labs/argus/internal/config"
	"github.com/asphodel-labs/argus/internal/execx"
	"github.com/asphodel-labs/argus/internal/gh"
	"github.com/asphodel-labs/argus/internal/keymap"
	"github.com/asphodel-labs/argus/internal/model"
	"github.com/asphodel-labs/argus/internal/review"
)

// GitHub is the part of gh.Client that the PR actions use.
type GitHub interface {
	Approve(ctx context.Context, prID, body, commitOID string) error
	Merge(ctx context.Context, prID string, method model.MergeMethod, headSHA string) error
	EnableAutoMerge(ctx context.Context, prID string, method model.MergeMethod, headSHA string) error
	AddComment(ctx context.Context, subjectID, body string) error
	ReplyToThread(ctx context.Context, threadID, body string) error
	AddReaction(ctx context.Context, subjectID, content string) error
	ResolveThread(ctx context.Context, threadID string) error
	UnresolveThread(ctx context.Context, threadID string) error
	RerunFailedJobs(ctx context.Context, repo model.Repo, runID int64) error
	RerunWorkflow(ctx context.Context, repo model.Repo, runID int64) error
	UpdateBranch(ctx context.Context, prID string, method gh.UpdateMethod, headSHA string) error
	AssignableUsers(ctx context.Context, owner, repo, query string) ([]model.Actor, int, error)
	SuggestedReviewers(ctx context.Context, prID string) ([]model.Actor, error)
	RequestReviews(ctx context.Context, prID string, userIDs, teamIDs, botIDs []string) error
	AddAssignees(ctx context.Context, assignableID string, ids []string) error
	RemoveAssignees(ctx context.Context, assignableID string, ids []string) error
	ConvertToDraft(ctx context.Context, prID string) error
	MarkReady(ctx context.Context, prID string) error
	ClosePR(ctx context.Context, prID string) error
	DefaultBranch(ctx context.Context, repo model.Repo) (string, error)
	BranchRuns(ctx context.Context, repo model.Repo, branch string, n int) ([]model.WorkflowRun, error)
}

// MergeMemory keeps the last merge method for each repository.
// state.Store implements it.
type MergeMemory interface {
	MergeMethod(repo string) (model.MergeMethod, bool)
	SetMergeMethod(repo string, method model.MergeMethod) error
}

// openCommand returns the command that opens a URL in the browser.
func openCommand() string {
	if runtime.GOOS == "darwin" {
		return "open"
	}
	return "xdg-open"
}

// actionDoneMsg carries the result of one PR action.
type actionDoneMsg struct {
	// origin is the dialog that started the action, or nil.
	origin actionDialog
	prID   string
	desc   string
	// note is extra text for the success message.
	note string
	err  error
	// refresh asks for a new detail of the PR and a full list refresh
	// after a success.
	refresh bool
	// toastID is set only for a custom command invoked with Shift+P.
	toastID int
}

// action returns a command that runs fn off the update loop and reports
// the result as an actionDoneMsg.
func (m *Model) action(origin actionDialog, prID, desc string, refresh bool, fn func(ctx context.Context) (string, error)) tea.Cmd {
	ctx := m.ctx
	return func() tea.Msg {
		note, err := fn(ctx)
		return actionDoneMsg{origin: origin, prID: prID, desc: desc, note: note, err: err, refresh: refresh}
	}
}

// handleActionDone shows the result of an action. A *review.MissingClone
// error opens the clone prompt. On another error the dialog
// that started the action stays open with its input. On a success the
// dialog closes and the detail of the PR loads again. The dialog can be
// under another dialog, for example the quit confirmation.
func (m *Model) handleActionDone(msg actionDoneMsg) tea.Cmd {
	at := -1
	if msg.origin != nil {
		at = slices.Index(m.dialogs, Dialog(msg.origin))
	}
	var missing *review.MissingClone
	if errors.As(msg.err, &missing) {
		m.toast.clear(msg.toastID)
		return func() tea.Msg { return CloneNeededMsg{Missing: missing} }
	}
	// The inline box of the detail pane is not on the dialog stack. It
	// keeps its text on an error and closes on a success.
	if c := m.detail.compose; c != nil && msg.origin != nil && msg.origin == actionDialog(c.d) {
		if msg.err != nil {
			c.d.failed(msg.err)
			m.detail.showCompose()
			return nil
		}
		m.detail.closeCompose()
	}
	if msg.err != nil {
		if at < 0 {
			status := m.status.SetMessage(msg.desc + " failed: " + errLine(msg.err))
			return tea.Batch(status, m.toast.finish(msg.toastID, msg.err))
		}
		msg.origin.failed(msg.err)
		if at != len(m.dialogs)-1 {
			return m.status.SetMessage(msg.desc + " failed: " + errLine(msg.err))
		}
		return nil
	}
	if at >= 0 {
		m.dialogs = slices.Delete(m.dialogs, at, at+1)
	}
	cmds := []tea.Cmd{m.status.SetMessage(msg.desc + ": done" + msg.note)}
	if msg.toastID != 0 {
		cmds = append(cmds, m.toast.finish(msg.toastID, nil))
	}
	if msg.refresh {
		cmds = append(cmds, m.refreshDetail(msg.prID))
		if m.poller != nil {
			m.poller.RefreshNow()
		}
	}
	return tea.Batch(cmds...)
}

// topDialog returns the top dialog, or nil.
func (m *Model) topDialog() Dialog {
	if n := len(m.dialogs); n > 0 {
		return m.dialogs[n-1]
	}
	return nil
}

// refreshDetail invalidates even a call started before the action succeeded.
func (m *Model) refreshDetail(id string) tea.Cmd {
	d := &m.detail
	delete(d.cache, id)
	delete(d.errs, id)
	pr, ok := m.list.findPR(id)
	if d.hasSel && d.sel.ID == id {
		d.dirty = true
		pr, ok = d.sel, true
	}
	if !ok || m.detailer == nil {
		return nil
	}
	d.enqueue(pr, true)
	return m.startDetails()
}

// prRef returns "owner/name#n".
func prRef(pr model.PR) string {
	return pr.Repo.FullName() + "#" + strconv.Itoa(pr.Number)
}

// handlePRAction runs a PR action or a custom command on the opened PR.
// The detail pane follows the list cursor, so the opened PR is the PR under
// the cursor, or the last PR when the cursor is on a section, group, or
// footer row. The pane header shows the ref of that PR. ci_runs uses the
// repository of the list cursor row instead, so it needs no opened PR. ok
// is false if a is not a PR action.
func (m *Model) handlePRAction(a keymap.Action, singleKey string) (cmd tea.Cmd, ok bool) {
	if a == keymap.ActCommand {
		return PushDialog(m.newCommandLine()), true
	}
	if a == keymap.ActCIRuns {
		repo, found := m.list.cursorRepo()
		if !found {
			return m.status.SetMessage("move the cursor to a PR or a repo"), true
		}
		return m.openCIDialog(repo), true
	}
	if name, found := a.Custom(); found {
		i := slices.IndexFunc(m.commands, func(c config.Command) bool { return c.Name == name })
		if i < 0 {
			return nil, true
		}
		return m.runCustom(m.commands[i], singleKey == "P"), true
	}
	switch a {
	case keymap.ActApprove, keymap.ActMerge, keymap.ActUpdateBranch, keymap.ActRequestReview, keymap.ActAssign,
		keymap.ActRerunFailed, keymap.ActRerunAll, keymap.ActComment, keymap.ActReply, keymap.ActQuoteReply,
		keymap.ActReaction, keymap.ActResolve, keymap.ActOpen, keymap.ActReview, keymap.ActClaude, keymap.ActCopyURL:
	default:
		return nil, false
	}
	if !m.detail.hasSel {
		return m.status.SetMessage("move the cursor to a PR"), true
	}
	pr := m.detail.sel
	switch a {
	case keymap.ActOpen:
		return m.openBrowser(pr), true
	case keymap.ActCopyURL:
		return m.yank(pr), true
	case keymap.ActReview, keymap.ActClaude:
		// The worktree setup needs the head SHA and the base branch of the
		// detail. revdiff also needs the body.
		detail, loaded := m.detail.cache[pr.ID]
		if !loaded {
			return m.status.SetMessage("the PR detail is not loaded yet"), true
		}
		if a == keymap.ActClaude {
			return m.launchClaude(detail.pr, singleKey == "p"), true
		}
		return m.startReview(detail.pr), true
	}
	if m.github == nil {
		return m.status.SetMessage("GitHub actions are not available"), true
	}
	switch a {
	case keymap.ActApprove:
		return m.approve(pr), true
	case keymap.ActComment:
		return m.comment(pr), true
	}
	detail, loaded := m.detail.cache[pr.ID]
	if !loaded {
		return m.status.SetMessage("the PR detail is not loaded yet"), true
	}
	switch a {
	case keymap.ActMerge:
		return m.merge(detail.pr), true
	case keymap.ActUpdateBranch:
		return m.updateBranch(detail.pr), true
	case keymap.ActRequestReview:
		return m.requestReview(detail.pr), true
	case keymap.ActAssign:
		return m.assign(detail.pr), true
	case keymap.ActRerunFailed, keymap.ActRerunAll:
		return m.rerun(detail.pr, a == keymap.ActRerunFailed), true
	default:
		return m.itemAction(detail.pr, a), true
	}
}

func (m *Model) approve(pr model.PR) tea.Cmd {
	if strings.EqualFold(pr.Author.Login, m.detail.me) {
		return m.status.SetMessage("you cannot approve your own PR")
	}
	gh, ref := m.github, prRef(pr)
	d := &textDialog{title: "Approve " + ref + ": " + pr.Title, optional: true}
	d.submit = func(d *textDialog, body string) tea.Cmd {
		return m.action(d, pr.ID, "approve "+ref, true, func(ctx context.Context) (string, error) {
			return "", gh.Approve(ctx, pr.ID, body, "")
		})
	}
	return PushDialog(d)
}

func (m *Model) comment(pr model.PR) tea.Cmd {
	gh, ref := m.github, prRef(pr)
	d := &textDialog{title: "Comment on " + ref + ": " + pr.Title}
	d.submit = func(d *textDialog, body string) tea.Cmd {
		return m.action(d, pr.ID, "comment on "+ref, true, func(ctx context.Context) (string, error) {
			return "", gh.AddComment(ctx, pr.ID, body)
		})
	}
	return m.openCompose(pr, composeConversation, d)
}

// merge opens the merge dialog for the detail of the PR. The merge sends
// the head SHA of the detail as expectedHeadOid, so GitHub refuses the
// merge if the head moved after the detail loaded.
func (m *Model) merge(pr model.PR) tea.Cmd { return m.openMerge(pr, false) }

// openMerge opens the merge dialog. In force mode (":merge force") the
// dialog ignores the branch protection states and never enables auto-merge.
func (m *Model) openMerge(pr model.PR, force bool) tea.Cmd {
	repo := pr.Repo.FullName()
	var last model.MergeMethod
	if m.merges != nil {
		last, _ = m.merges.MergeMethod(repo)
	}
	gh, memory, ref := m.github, m.merges, prRef(pr)
	d := newMergeDialog(pr, last, m.keyText(keymap.ActUpdateBranch), force)
	d.confirm = func(d *mergeDialog, method model.MergeMethod) tea.Cmd {
		auto := d.auto
		desc := "merge " + ref
		if auto {
			desc = "enable auto-merge for " + ref
		}
		if force {
			desc = "force merge " + ref
		}
		return m.action(d, pr.ID, desc, true, func(ctx context.Context) (string, error) {
			var err error
			if auto {
				err = gh.EnableAutoMerge(ctx, pr.ID, method, pr.HeadSHA)
			} else {
				err = gh.Merge(ctx, pr.ID, method, pr.HeadSHA)
			}
			if err != nil {
				return "", err
			}
			if memory != nil {
				if err := memory.SetMergeMethod(repo, method); err != nil {
					return "; save merge method: " + firstLine(err.Error()), nil
				}
			}
			return "", nil
		})
	}
	return PushDialog(d)
}

// updateBranch opens the update dialog for the detail of the PR. The
// update sends the head SHA of the detail as expectedHeadOid, so GitHub
// refuses the update if the head moved after the detail loaded.
func (m *Model) updateBranch(pr model.PR) tea.Cmd {
	client, ref := m.github, prRef(pr)
	d := newUpdateDialog(pr)
	d.confirm = func(d *updateDialog, method gh.UpdateMethod) tea.Cmd {
		desc := "update branch of " + ref
		if method == gh.UpdateRebase {
			desc = "rebase branch of " + ref
		}
		return m.action(d, pr.ID, desc, true, func(ctx context.Context) (string, error) {
			return "", client.UpdateBranch(ctx, pr.ID, method, pr.HeadSHA)
		})
	}
	return PushDialog(d)
}

// checkFailed reports whether a check completed with a failure. It uses
// the same rule as checkIcon.
func checkFailed(c model.Check) bool {
	if c.Status != "COMPLETED" {
		return false
	}
	switch c.Conclusion {
	case "SUCCESS", "NEUTRAL", "SKIPPED", "STALE":
		return false
	}
	return true
}

// rerunTargets returns the GitHub Actions run ids of the checks to rerun,
// in check order without duplicates, and the names of the other checks.
// failedOnly selects only the failed checks.
func rerunTargets(checks []model.Check, failedOnly bool) (runIDs []int64, unsupported []string) {
	for _, c := range checks {
		if failedOnly && !checkFailed(c) {
			continue
		}
		if !c.Rerunnable || c.WorkflowRunID == 0 {
			unsupported = append(unsupported, c.Name)
			continue
		}
		if !slices.Contains(runIDs, c.WorkflowRunID) {
			runIDs = append(runIDs, c.WorkflowRunID)
		}
	}
	return runIDs, unsupported
}

// rerun reruns the failed jobs (failedOnly) or all jobs of the GitHub
// Actions runs of the PR checks. Other checks get "rerun not supported".
func (m *Model) rerun(pr model.PR, failedOnly bool) tea.Cmd {
	runIDs, unsupported := rerunTargets(pr.Checks, failedOnly)
	note := ""
	if len(unsupported) > 0 {
		note = "; rerun not supported: " + strings.Join(unsupported, ", ")
	}
	if len(runIDs) == 0 {
		switch {
		case len(unsupported) > 0:
			return m.status.SetMessage(strings.TrimPrefix(note, "; "))
		case failedOnly:
			return m.status.SetMessage("no failed checks on " + prRef(pr))
		default:
			return m.status.SetMessage("no checks on " + prRef(pr))
		}
	}
	gh := m.github
	desc := fmt.Sprintf("rerun all jobs of %d run(s) of %s", len(runIDs), prRef(pr))
	if failedOnly {
		desc = fmt.Sprintf("rerun failed jobs of %d run(s) of %s", len(runIDs), prRef(pr))
	}
	return m.action(nil, pr.ID, desc, true, func(ctx context.Context) (string, error) {
		var errs []error
		for _, id := range runIDs {
			var err error
			if failedOnly {
				err = gh.RerunFailedJobs(ctx, pr.Repo, id)
			} else {
				err = gh.RerunWorkflow(ctx, pr.Repo, id)
			}
			errs = append(errs, err)
		}
		return note, errors.Join(errs...)
	})
}

// currentItem returns the current detail item of the PR, or false.
func (m *Model) currentItem() (detailItem, bool) {
	d := &m.detail
	d.layout()
	if d.tab != tabDiscussions || d.cur < 0 || d.cur >= len(d.items) {
		return detailItem{}, false
	}
	return d.items[d.cur], true
}

func (m *Model) discussionHint() string {
	// Each step needs a real binding before we can suggest the sequence.
	boundKey := func(actions ...keymap.Action) string {
		for _, action := range actions {
			if keys := m.keys.Keymap().KeysFor(action); len(keys) > 0 {
				return keys[0]
			}
		}
		return ""
	}
	var keys []string
	if m.focus == FocusList {
		keys = append(keys, boundKey(keymap.ActNextTab, keymap.ActFocusRight, keymap.ActFocusNext, keymap.ActFocusPrev))
	}
	hint := "open Discussions"
	switch m.detail.tab {
	case tabOverview:
		keys = append(keys, boundKey(keymap.ActNextTab))
	case tabCI:
		keys = append(keys, boundKey(keymap.ActPrevTab))
	case tabDiscussions:
		if len(m.detail.items) == 0 {
			return "No discussion items"
		}
		hint = "select a discussion item"
		keys = append(keys, boundKey(keymap.ActNextItem, keymap.ActPrevItem))
	}
	if slices.Contains(keys, "") {
		return hint
	}
	return hint + " with " + strings.Join(keys, " then ")
}

// itemAction runs reply, quote reply, reaction, or resolve on the current
// detail item.
func (m *Model) itemAction(pr model.PR, a keymap.Action) tea.Cmd {
	it, ok := m.currentItem()
	if !ok {
		return m.status.SetMessage(m.discussionHint())
	}
	var thread *model.Thread
	if it.kind == itemThread {
		if i := slices.IndexFunc(pr.Threads, func(t model.Thread) bool { return t.ID == it.key }); i >= 0 {
			thread = &pr.Threads[i]
		}
	}
	switch a {
	case keymap.ActReply, keymap.ActQuoteReply:
		if thread == nil {
			// A PR comment or a review has no thread: start a PR comment
			// that quotes it.
			author, body := conversationEntry(pr, it.key)
			return m.quoteComment(pr, author, body)
		}
		start := ""
		if last := thread.LastComment(); a == keymap.ActQuoteReply && last != nil {
			start = quote(last.Author.Login, last.Body)
		}
		return m.reply(pr, *thread, start)
	case keymap.ActResolve:
		if thread == nil {
			return m.status.SetMessage(m.keyText(keymap.ActResolve) + " resolves a review thread; select a thread")
		}
		return m.resolve(pr, *thread)
	default:
		subject, target := it.key, "the comment"
		if it.kind == itemReview {
			target = "the review"
		}
		if thread != nil {
			last := thread.LastComment()
			if last == nil {
				return m.status.SetMessage("the thread has no comments")
			}
			subject, target = last.ID, "the last comment of "+threadRef(*thread)
		}
		return m.react(pr, subject, target)
	}
}

// threadRef returns "path:line" of a thread, "path:originalLine" of an
// outdated thread, or the path of a file thread.
func threadRef(t model.Thread) string {
	switch {
	case t.Outdated && t.OriginalLine > 0:
		return t.Path + ":" + strconv.Itoa(t.OriginalLine)
	case t.Line > 0:
		return t.Path + ":" + strconv.Itoa(t.Line)
	}
	return t.Path
}

// conversationEntry returns the author and the body of the PR comment or
// the review with the id.
func conversationEntry(pr model.PR, id string) (author, body string) {
	for _, c := range pr.Comments {
		if c.ID == id {
			return c.Author.Login, c.Body
		}
	}
	for _, r := range pr.Reviews {
		if r.ID == id {
			return r.Author.Login, r.Body
		}
	}
	return "", ""
}

// quote returns the start text of a quote reply: a mention of the author,
// and each body line after "> ".
func quote(author, body string) string {
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(body, "\r", "")), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight("> "+l, " ")
	}
	return "@" + authorName(author) + "\n\n" + strings.Join(lines, "\n") + "\n\n"
}

// quoteComment opens the PR comment dialog with a quote of a PR comment or
// a review.
func (m *Model) quoteComment(pr model.PR, author, body string) tea.Cmd {
	gh, ref := m.github, prRef(pr)
	d := &textDialog{title: "Quote reply to " + authorName(author)}
	d.setText(quote(author, body))
	d.submit = func(d *textDialog, body string) tea.Cmd {
		return m.action(d, pr.ID, "comment on "+ref, true, func(ctx context.Context) (string, error) {
			return "", gh.AddComment(ctx, pr.ID, body)
		})
	}
	return m.openCompose(pr, composeConversation, d)
}

// reply opens the inline reply box under the thread. start is the start
// text, or "".
func (m *Model) reply(pr model.PR, t model.Thread, start string) tea.Cmd {
	gh, ref := m.github, threadRef(t)
	d := &textDialog{title: "Reply to " + ref}
	if start != "" {
		d.setText(start)
	}
	d.submit = func(d *textDialog, body string) tea.Cmd {
		return m.action(d, pr.ID, "reply to "+ref, true, func(ctx context.Context) (string, error) {
			return "", gh.ReplyToThread(ctx, t.ID, body)
		})
	}
	return m.openCompose(pr, t.ID, d)
}

func (m *Model) resolve(pr model.PR, t model.Thread) tea.Cmd {
	gh, ref := m.github, threadRef(t)
	if t.IsResolved {
		return m.action(nil, pr.ID, "unresolve "+ref, true, func(ctx context.Context) (string, error) {
			return "", gh.UnresolveThread(ctx, t.ID)
		})
	}
	return m.action(nil, pr.ID, "resolve "+ref, true, func(ctx context.Context) (string, error) {
		return "", gh.ResolveThread(ctx, t.ID)
	})
}

func (m *Model) react(pr model.PR, subject, target string) tea.Cmd {
	gh := m.github
	d := &reactionPicker{target: target}
	d.pick = func(d *reactionPicker, content string) tea.Cmd {
		desc := "react " + reactionEmoji(content) + " to " + target
		return m.action(d, pr.ID, desc, true, func(ctx context.Context) (string, error) {
			return "", gh.AddReaction(ctx, subject, content)
		})
	}
	return PushDialog(d)
}

// openBrowser opens the PR URL with the open command through the runner.
func (m *Model) openBrowser(pr model.PR) tea.Cmd {
	if pr.URL == "" {
		return m.status.SetMessage("the PR has no URL")
	}
	if m.runner == nil {
		return m.status.SetMessage("cannot open a browser")
	}
	r, name, url := m.runner, m.openCmd, pr.URL
	return m.action(nil, pr.ID, "open "+prRef(pr), false, func(ctx context.Context) (string, error) {
		return "", runOpen(ctx, r, name, url)
	})
}

func runOpen(ctx context.Context, r execx.Runner, name, url string) error {
	_, stderr, code, err := r.Run(ctx, name, url)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("%s exited with code %d: %s", name, code, strings.TrimSpace(stderr))
	}
	return nil
}

// yankDoneMsg carries the result of the pbcopy run of the y key.
type yankDoneMsg struct {
	url string
	err error
}

// yank copies the PR URL to the clipboard. tea.SetClipboard writes OSC 52.
// Some terminals block OSC 52, so on macOS yank also runs pbcopy through
// the runner, off the update loop.
func (m *Model) yank(pr model.PR) tea.Cmd {
	url := pr.URL
	if !m.pbcopy || m.runner == nil {
		return tea.Batch(tea.SetClipboard(url), m.status.SetMessage("copied "+url))
	}
	ctx, r := m.ctx, m.runner
	return tea.Batch(tea.SetClipboard(url), func() tea.Msg {
		return yankDoneMsg{url: url, err: runPbcopy(ctx, r, url)}
	})
}

// runPbcopy gives url to pbcopy. The URL is an argument of sh, so the
// runner needs no stdin.
func runPbcopy(ctx context.Context, r execx.Runner, url string) error {
	_, stderr, code, err := r.Run(ctx, "sh", "-c", `printf %s "$1" | pbcopy`, "sh", url)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("pbcopy exited with code %d: %s", code, strings.TrimSpace(stderr))
	}
	return nil
}

// handleYankDone shows the result of the pbcopy run.
func (m *Model) handleYankDone(msg yankDoneMsg) tea.Cmd {
	if msg.err != nil {
		return m.status.SetMessage("copy URL failed: " + firstLine(msg.err.Error()))
	}
	return m.status.SetMessage("copied " + msg.url)
}
