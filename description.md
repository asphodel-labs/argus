Add :merge force: merge a PR with the override of branch protection

Add the built-in command line entry `merge force` in `lineCommands` (internal/tui/cmdline.go). It uses `loadedDetail` and opens `mergeDialog` (internal/tui/dialogs.go) with a force flag.

Force mode:
- `mergePlan` ignores the BLOCKED state (with or without pending checks) and the BEHIND state, and never sets auto. The other reasons stay: closed or merged, draft, conflicts (CONFLICTING or DIRTY), no merge method, unknown merge state.
- The dialog title starts with 'Force merge'. A warning line reads 'Override: argus merges without the branch protection requirements. GitHub allows it only if you can bypass them.' The hint reads '[y/enter] force merge'.
- Confirm calls `gh.Merge` (never `EnableAutoMerge`) with the method and the head SHA. The action text is 'force merge <repo>#<n>'. On success, save the merge method as `Model.merge` does now. On error, the dialog stays open with the error.
- Do not change the plain M merge or `gh.Client.Merge`. No admin pre-check.
- Add a `:merge force` row to the README command line table.
- Confirm in the gh CLI source that `gh pr merge --admin` sends a plain `mergePullRequest`, and say it in the Report.

Criteria:
- A `mergePlan` test covers force mode: BLOCKED, BLOCKED with pending checks, and BEHIND give no reason and auto false; CLOSED, draft, DIRTY, no methods, and UNKNOWN keep their reasons.
- A TUI test: `:merge force` on a BLOCKED PR shows the warning, and y calls the fake `Merge` with the method and the head SHA, and does not call `EnableAutoMerge`.
- A TUI test: without a loaded detail it shows 'the PR detail is not loaded yet'; a GitHub error keeps the dialog open with the error.
- A test: tab after `:mer` completes to `merge force`.
- `make lint` passes.
- «you check» [open: app] [check: person, it merges a real PR, a write to a real GitHub account] On a test repository where you are admin, `:merge force` merges a PR that branch protection blocks.

## Files

- `internal/tui/cmdline.go`
- `internal/tui/dialogs.go`
- `internal/tui/actions.go`
- `internal/tui/dialogs_test.go`
- `internal/tui/cmdline_test.go`
- `README.md`

## Plan check notes

A check of the plan found these problems before it was applied. Fix each one in your work: add the test a check filter points to, fix a check line, close the gap it names. In your Report add `## Plan check notes`: one line per note, what you did with it.

- Ticket 0 (Add :merge force: merge a PR with the override of branch protection): the «you check» line «On a test repository where you are admin, `:merge force` merges a PR that branch protection blocks.» is left to the person, but a command, its output or reading a text decides it: mark it `[check: agent]`, or `[check: agent_account]` when it needs a real account read-only.