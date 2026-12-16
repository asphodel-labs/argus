# Comment threads in the detail pane

## Overview
- The detail pane shows review threads and PR comments, but they are hard to read and to answer:
  - Navigation is hard. `j` and `k` scroll lines, and the `›` cursor does not follow the scroll.
  - An outdated thread shows only its path, because the query reads only `line`, and `line` is null for an outdated thread. No thread shows the code it is about.
  - Each open thread shows all of its comments, so a PR with many threads is long and hard to follow.
  - Reply works only on a thread. A top-level comment or a review body has no reply or quote. The text dialog adds text only at the end and has no `$EDITOR`.
- This change folds every thread and comment to one summary line, adds the code context and the outdated location, makes the cursor follow the scroll, replaces the text input with a textarea and `$EDITOR`, and adds a quote reply.

## Context (from discovery)
- `internal/tui/detail.go`: `item()` renders a foldable block. `defaultFold` folds only resolved threads. `jumpItem` moves between items with `]` and `[`. `build()` renders the threads. `conversation()` merges the PR comments and the review bodies in time order.
- `internal/gh/detail.go`: the `reviewThreads` query reads `id path line isResolved` and `comments(first: 50)`. The limits are `detailThreads = 100` and `detailThreadComments = 50`. `pr.ThreadCount` holds `totalCount`.
- `internal/model/pr.go`: `Thread{ID, Path, Line, IsResolved, Comments}`.
- `internal/tui/dialogs.go`: `textDialog` keeps a `[]rune` buffer and adds text at the end only. `enter` adds a new line, `ctrl+s` sends, `esc` cancels. Approve, comment, and reply use it (`internal/tui/actions.go`).
- `internal/tui/actions.go`: `itemAction` runs reply, reaction, and resolve. Reply works only on a thread.
- `internal/keymap`: `enter` maps to `select`, and only the list handles it (`internal/tui/list.go:667`). In the detail pane `enter` does nothing now. Plain `R` stays unbound: the README says so, and `internal/keymap/config_test.go:26` checks it.
- `internal/tui/styles.go`: the `reply` color (default "3") marks "needs reply" in the list.
- `go.mod`: `bubbletea/v2`, `lipgloss/v2`, and `glamour/v2`. Bubbles is not a dependency.

## Development Approach
- **testing approach**: Regular (code first, then tests in the same task)
- complete each task fully before moving to the next
- make small, focused changes
- **CRITICAL: every task MUST include new/updated tests** for code changes in that task
- **CRITICAL: all tests must pass before starting next task** - no exceptions
- **CRITICAL: update this plan file when scope changes during implementation**
- run `make test` and `make lint` after each task

## Testing Strategy
- **unit tests**: required for every task.
- `internal/gh` tests use the `httptest` server and recorded JSON in `internal/gh/testdata/`.
- TUI tests use `teatest` and fake dependencies. No test runs a real editor.
- The project has no e2e tests.

## Progress Tracking
- mark completed items with `[x]` immediately when done
- add newly discovered tasks with ➕ prefix
- document issues/blockers with ⚠️ prefix
- keep the plan in sync with the work

## Solution Overview
- **Detail pane.** All threads and conversation items start folded to one summary line. Unresolved threads come first. An open thread shows the last 4 lines of its diff hunk, then its comments. The cursor follows the scroll. `enter` toggles the fold of the current item.
- **Input.** `textDialog` uses the `textarea` of `charm.land/bubbles/v2`. `ctrl+e` opens the text in `$VISUAL`, `$EDITOR`, or `vi`, and puts the saved text back in the dialog. The user checks the text and sends it with `ctrl+s`.
- **Quote reply.** `r` on a top-level comment or a review body opens the PR comment dialog with an `@author` line and the quoted body. `<leader>r` on a thread quotes the last comment into the thread reply.

## Technical Details

### Data
- Query: add `isOutdated` and `originalLine` to each thread node. Read the hunk with a separate alias, `hunk: comments(first: 1) { nodes { diffHunk } }`. Do not add `diffHunk` to `CommentFields`: PR comments have no `diffHunk`, and the hunk would come again for each of up to 50 comments.
- `model.Thread` gets `Outdated bool`, `OriginalLine int`, and `Hunk string`. `Hunk` comes from the first comment.

### Summary lines
- Thread, folded:
  ```
  ›▸ internal/gh/detail.go:93  ● 3 · alice 2h: Use originalLine here, the line is null…
   ▸ cmd/argus/main.go:40 · outdated  ✓ resolved · 1 · bob 3d: Done.
  ```
  - The location is `path:line`. For an outdated thread it is `path:originalLine · outdated`. For a file thread it is `path`.
  - The state is `●` for open and `✓ resolved` for resolved. Then the comment count, the last author, the age, and the first line of the last comment.
  - An unresolved thread whose last comment is not by the user gets the `reply` color. This is the same rule as the `StatusNeedsReply` status.
- Conversation item, folded: `author verb · age: first line of the body`.
- The first line of a body is the first non-empty line, with the space and `\r` removed. The terminal width truncates it.
- The Threads title is `Threads (N)`, or `Threads (N of T)` when `pr.ThreadCount` is more than the loaded threads.

### Thread order and folds
- Unresolved threads first, then resolved threads. Inside each group, the GitHub order stays. Use `slices.SortStableFunc`.
- `defaultFold` returns true for every item. A fold that the user set stays in `folds`, as now.

### Hunk lines
- Take the last 4 lines of `Hunk`. Lines that start with `+` get the green style, lines with `-` get the red style, other lines get the muted style. Skip a line that starts with `@@` if it is in the last 4.
- No `Hunk`: no code lines.

### Cursor follows the scroll
- The rule runs in `handleDetailAction` after a scroll key (`down`, `up`, `top`, `bottom`, the half-page and page keys). It does not run in `syncDetail`: `syncDetail` returns early for a PR that is not in the list (a finder result), and the rule must change `cur` only when the user scrolls the detail pane.
- Rule: if the header of the current item is inside `[offset, offset+height)`, `cur` does not change. Otherwise `cur` becomes the last item whose header is at or above `offset` (the item at the top of the screen). If no such item exists, `cur` becomes the first item whose header is on the screen. If no header is on the screen or above it, `cur` does not change.
- The rule keeps the item that the user reads. A rule that picks the first visible header can make the next thread current while the current thread fills the screen, and `x` resolves a thread with no dialog.
- `cur == -1` (the state after `selectPR`) changes only through this rule after a scroll key, or through `]` and `[`.
- `item()` draws the `›` marker in `layout()`. When the rule changes `cur`, set `d.dirty = true` and run `layout()` again.
- `jumpItem` sets the offset to the header of the item, so the rule does not change it.

### Keys
- `enter` (`select`) in the detail pane toggles the fold of the current item, the same as `za`. `runAction` already passes `select` to `handleDetailAction` when the detail pane has focus (`internal/tui/app.go:457-463`). Add `ActSelect` to `detailActions` and change its text and the `select` comment in `internal/keymap/default.toml`, so the help shows both uses.
- New action `ActQuoteReply` (`quote_reply`), default `<leader>r`.
- `r` (`reply`): on a thread, a thread reply. On a PR comment or a review body, the PR comment dialog with the quote.
- `<leader>r`: on a thread, a thread reply with the last comment quoted. On a conversation item, the same as `r`.
- Quote text: `@author\n\n> line 1\n> line 2\n\n`. An empty body line becomes `>`. The cursor goes to the end.
- Dialog titles: `Reply to path:line`, `Quote reply to alice`.
- `threadRef` uses `path:originalLine` for an outdated thread, so the reply title and the resolve messages match the summary line.
- Default bindings live in `internal/keymap/default.toml`. `TestActionText`, `TestREADMEKeysMatchDefaults`, and `TestWhichKeyGolden` check the action text, the README row, and the leader popup.

### Textarea
- Call `Focus()` on the textarea. `textarea.Update` does nothing without focus.
- Handle `ctrl+s`, `ctrl+e`, and `esc` before the key goes to the textarea. The default textarea keymap binds `ctrl+e` to the line end.
- Set `ShowLineNumbers = false` and an empty `Prompt`, to keep the current look.
- The textarea changes each tab to 4 spaces, and the code cannot turn this off (`runeutil.NewSanitizer` in bubbles v2). Text from the editor keeps its tabs: see the next section.

### Editor
- `ctrl+e` in `textDialog`:
  1. Write the text to a temp file `argus-*.md` in `os.TempDir()`.
  2. Run the command through `tea.ExecProcess`. The command comes from `$VISUAL`, then `$EDITOR`, then `vi`. Split the variable on spaces, so `code -w` works.
  3. The callback reads the file, deletes it, and sends `editorDoneMsg{dialog, text, err}`.
  4. On success, the dialog keeps the saved text exactly as the editor wrote it, with tabs, in a field `edited string`. It shows that text read-only with the help line `[ctrl+s] send  [ctrl+e] edit again  [esc] cancel`. Other keys do nothing. `ctrl+e` opens the editor again with `edited`. `ctrl+s` sends `edited`, trimmed as now. `Unsent` checks `edited`.
  5. On an error, the old text and mode stay, and the dialog shows `Error: editor: …`. The temp file is deleted also on an error and when the editor does not start.
- `ctrl+e` does nothing while the dialog sends.
- A `editorDoneMsg` for a dialog that is not on the stack is dropped. This follows the rule of `handleCIRuns`.
- The editor is not in the `execx.Runner` list of CLAUDE.md (`git`, `gh`, `agtermctl`, `revdiff`, `claude`). `tea.ExecProcess` needs an `*exec.Cmd` and gives the terminal to it. Tests set a package variable `editorCmd func(path string) *exec.Cmd` to a fake command that writes a set text to the file.

## What Goes Where
- **Implementation Steps**: code, tests, and docs in this repo.
- **Post-Completion**: manual checks in a real terminal.

## Implementation Steps

### Task 1: Read the outdated location and the diff hunk

**Files:**
- Modify: `internal/gh/detail.go`
- Modify: `internal/model/pr.go`
- Modify: `internal/gh/testdata/detail_full.json`
- Modify: `internal/gh/detail_test.go`

- [x] add `isOutdated` and `originalLine` to the `reviewThreads` nodes, and the alias `hunk: comments(first: 1) { nodes { diffHunk } }`, in the query of `internal/gh/detail.go`
- [x] add the JSON fields and map them to new `model.Thread` fields `Outdated`, `OriginalLine`, and `Hunk` (from the first comment)
- [x] add an outdated thread with `line: null` and a thread with a `diffHunk` to `detail_full.json`
- [x] write tests for the mapping: outdated thread, `OriginalLine`, `Hunk`, and a thread with no comments
- [x] run `make test` - must pass before task 2

### Task 2: Fold every item to a summary line

**Files:**
- Modify: `internal/tui/detail.go`
- Modify: `internal/tui/detail_test.go`

- [x] change `defaultFold` to return true for every item
- [x] sort threads with unresolved threads first (stable)
- [x] render the thread summary line: location with the outdated form, state, count, last author, age, first body line; `reply` color when the thread waits for the user
- [x] render the conversation summary line with the first body line
- [x] show `Threads (N of T)` when `ThreadCount` is more than the loaded threads
- [x] update the existing detail tests for the new default fold
- [x] write tests: thread summary (open, resolved, outdated, file thread), the `reply` color rule, thread order, conversation summary, the `N of T` title
- [x] run `make test` - must pass before task 3
- [x] ➕ moved the `threadRef` change for outdated threads here from Task 7: the summary line uses it
- [x] ➕ added `model.Thread.WaitsFor` and used it in `needsReply`, so the list and the detail pane share one rule

### Task 3: Show the hunk lines in an open thread

**Files:**
- Modify: `internal/tui/detail.go`
- Modify: `internal/tui/styles.go` (only if no style for added and removed lines exists)
- Modify: `internal/tui/detail_test.go`

- [x] render the last 4 hunk lines with the `+`, `-`, and muted styles before the comments; skip a `@@` line
- [x] write tests: a long hunk shows 4 lines, a short hunk shows all lines, no hunk shows no lines, a `@@` line is skipped
- [x] run `make test` - must pass before task 4

### Task 4: Cursor follows the scroll, enter toggles the fold

**Files:**
- Modify: `internal/tui/detail.go`
- Modify: `internal/tui/keys.go`
- Modify: `internal/keymap/keymap.go`
- Modify: `internal/keymap/default.toml`
- Modify: `internal/tui/detail_test.go`

- [x] in `handleDetailAction`, after a scroll key, apply the cursor rule (top item, then first visible header); set `dirty` and run `layout()` when `cur` changes
- [x] handle `keymap.ActSelect` in `handleDetailAction` as `toggleFold`; add `ActSelect` to `detailActions`; update its text and the `default.toml` comment
- [x] write tests that check the `›` marker in the view: `j` inside a long open thread keeps the cursor on it, scrolling past the thread moves the cursor, `k` back moves it back
- [x] write tests: `cur == -1` stays after a poll message and a list move; the first scroll key sets it; a PR from the finder that is not in the list also follows; `]` still sets the offset to the header
- [x] write tests: `enter` folds and opens the current item; `enter` with no item does nothing
- [x] run `make test` - must pass before task 5
- [x] ➕ the `select` text is "Open the PR, or fold the item". A longer text made the help overlay switch to one column (`TestHelpOverlay`)

### Task 5: textarea in textDialog

**Files:**
- Modify: `go.mod`, `go.sum`
- Modify: `internal/tui/dialogs.go`
- Modify: `internal/tui/dialogs_test.go`

- [x] add `charm.land/bubbles/v2` and replace the `[]rune` buffer with `textarea.Model`; keep `enter`, `ctrl+s`, `esc`, `sending`, `err`, `Unsent`, and `paste`
- [x] call `Focus()`, set `ShowLineNumbers = false` and an empty `Prompt`, keep the height at `textLines`, and set the width from `View(width)`
- [x] handle `ctrl+s` and `esc` before the key reaches the textarea
- [x] add a way to set the start text with the cursor at the end (for the quote reply)
- [x] update the existing dialog tests for the textarea
- [x] write tests: edit in the middle of the text, paste, the start text, send with `ctrl+s`, the empty-text error
- [x] run `make test` - must pass before task 6
- [x] ➕ `go get` raised `go-runewidth` to v0.0.31 and `uniseg` to a newer pseudo-version, and added `atotto/clipboard`: bubbles v2.2.2 needs them

### Task 6: ctrl+e opens the text in $EDITOR

**Files:**
- Create: `internal/tui/editor.go`
- Create: `internal/tui/editor_test.go`
- Modify: `internal/tui/dialogs.go`
- Modify: `internal/tui/app.go`

- [x] add `editorCmd` (from `$VISUAL`, `$EDITOR`, `vi`), the temp file, `tea.ExecProcess`, and `editorDoneMsg`
- [x] handle `ctrl+e` in `textDialog` before the textarea (no-op while sending) and `editorDoneMsg` in `Model.Update` (drop it if the dialog is not on the stack)
- [x] add the read-only `edited` mode: show the saved text, `ctrl+s` sends it, `ctrl+e` edits it again, other keys do nothing, `Unsent` checks it
- [x] show `[ctrl+e] editor` in the dialog help line
- [x] write tests with a fake `editorCmd`: the saved text with tabs is sent exactly, `ctrl+e` again starts from the saved text, a failed exit keeps the old text and shows the error, `ctrl+e` while sending does nothing, a result for a closed dialog is dropped
- [x] write tests that the temp file is deleted after success, after a failed exit, and when the editor does not start
- [x] write tests for the command choice: `$VISUAL` first, then `$EDITOR`, then `vi`, and a variable with arguments
- [x] run `make test` - must pass before task 7
- [x] ➕ `execProcess` is a package variable next to `editorCmd`, because `tea.ExecProcess` needs a running program in tests

### Task 7: Quote reply

**Files:**
- Modify: `internal/keymap/keymap.go`
- Modify: `internal/keymap/default.toml`
- Modify: `internal/keymap/keymap_test.go`
- Modify: `internal/keymap/testdata/TestWhichKeyGolden.golden`
- Modify: `README.md`
- Modify: `internal/tui/actions.go`
- Modify: `internal/tui/keys.go`
- Modify: the action tests in `internal/tui/` (the file that tests `itemAction`)

- [x] add `ActQuoteReply` (`quote_reply`, "Quote reply") in `keymap.go`, and the binding `<leader>r` with its comment block in `default.toml`
- [x] add the `<leader>r` row to the README key table, and update the which-key golden file
- [x] make `threadRef` use `OriginalLine` for an outdated thread (done in Task 2)
- [x] add a `quote(author, body string) string` helper
- [x] `r` on a PR comment or a review body: open the PR comment dialog with the quote, title `Quote reply to <author>`
- [x] `<leader>r` on a thread: thread reply with the last comment quoted; on a conversation item, the same as `r`
- [x] write tests for `quote`: several lines, an empty line, `\r`, an empty author
- [x] write tests: `r` on a comment, `r` on a review, `<leader>r` on a thread, `r` on a thread stays a plain reply, plain `R` stays unbound, `threadRef` of an outdated thread
- [x] run `make test` - must pass before task 8
- [x] ➕ `TestHints` in `whichkey_test.go` counts 8 leader hints now

### Task 8: Verify acceptance criteria
- [x] verify all requirements of the Overview
- [x] verify the edge cases: no threads, a thread with no hunk, an outdated thread, an empty body, an editor that fails
- [x] run `make test`, `go test -race ./...`, and `make lint`

### Task 9: [Final] Update documentation
- [x] README: the detail pane key table (`enter` toggles the fold, `za`), the `r` row text, `ctrl+e` and the read-only editor text in the dialogs, the folded summary line, tabs become spaces when typed or pasted in the dialog
- [x] update CLAUDE.md if a new pattern appears (for example the editor outside `execx.Runner`)
- [x] move this plan to `docs/plans/completed/`

## Post-Completion

**Manual verification:**
- Open a PR with outdated threads, resolved threads, and long hunks. Check the summary lines and the hunk colors.
- Scroll with `j` and `k` through the threads. Check that `›` follows.
- Press `ctrl+e` with `$EDITOR` set to `vim`, `nvim`, and `code -w`. Check that the TUI comes back and the text is in the dialog.
- Send a quote reply and check the text on GitHub.

**Follow-ups (out of scope):**
- Fold all and open all.
- A "new since the last view" marker on comments.
- Load more than 100 threads.
