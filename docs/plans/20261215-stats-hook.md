# Stats hook

## Overview
- Add a configurable stats hook. After a snapshot, argus counts three stats and runs a shell command from the config with these counts.
- The three stats:
  - `Review`: the PRs that wait for my review.
  - `Waiting`: my PRs that wait for a reviewer.
  - `Ready`: my PRs that are ready to merge.
- The main use is the agterm sidebar info line (`agtermctl session info`). argus does not hardcode agterm: the user writes the command in the config.
- Without the config table, argus does not run a hook.

## Context (from discovery)
- `internal/poller`: `Snapshot.Sections` holds one `Section` for each scope. `ScopeNeedsReview` and `ScopeMine` load all pages, so `len(PRs)` is the full count.
- `internal/model/status.go`: `DeriveStatus(pr, me)` gives the list status. The first matching rule wins.
- `internal/tui/app.go`: `handlePoller` calls `startNotify`, which runs `Notifier.Process(ctx, snap)` off the update loop. The `notifying` flag lets only one call run at a time. `handleNotifyDone` shows an error in the status bar.
- `internal/config/config.go`: `[[commands]]` use a `text/template` that `sh -c` runs. Config load validates the template fields.
- `agtermctl session info [<text>] [--markdown] [--hide-after N] [--target ID]` sets one line under the session row in the sidebar.

## Development Approach
- **testing approach**: Regular (code first, then tests)
- complete each task fully before moving to the next
- make small, focused changes
- **CRITICAL: every task MUST include new/updated tests** for code changes in that task
- **CRITICAL: all tests must pass before starting next task** - no exceptions
- **CRITICAL: update this plan file when scope changes during implementation**
- run `make test` and `make lint` after each change

## Testing Strategy
- **unit tests**: required for every task.
- The hook tests use a fake `execx.Runner`. No test runs `agtermctl` or a real shell command.
- TUI tests use `teatest` and fake dependencies.

## Progress Tracking
- mark completed items with `[x]` immediately when done
- add newly discovered tasks with ➕ prefix
- document issues/blockers with ⚠️ prefix
- update plan if implementation deviates from original scope

## Solution Overview
- A new package `internal/stats` counts the stats from a snapshot and runs the hook command.
- `stats.Hook` has the method `Process(ctx, snap) error`. This is the same signature as `tui.Notifier`.
- A small `tui.Notifiers` type runs a list of notifiers in order and joins their errors. `cmd/argus` passes `Notifiers{notifier, hook}` as `Options.Notifier`. The TUI loop does not change: one call at a time, and the status bar shows the errors.
- The hook runs the command only when the counts change. It keeps the counts of the last run if that run succeeded. The first snapshot always runs the command.

## Technical Details

### Config
```toml
[stats_hook]
run = 'agtermctl session info --markdown "**{{.Review}}** review · {{.Waiting}} waiting · ^[{{.Ready}} ready](color: \"green\")" --target "$AGTERM_SESSION_ID"'
```
- `run` is a `text/template` with the fields `{{.Review}}`, `{{.Waiting}}` and `{{.Ready}}`. The fields are integers, so they need no shell quotes.
- Config load parses the template and rejects an unknown field, the same as `[[commands]]`. The field check (`checkFields`, `checkBranch`, `checkField`) and `execute` now accept only `CommandData`. Task 1 gives them the data type as a parameter.
- An empty or missing `run` disables the hook.
- The command inherits the environment of argus. Thus `$AGTERM_SESSION_ID` is available.

### Count rules (`stats.Count(snap, me)`)
- `Review` = `len(PRs)` of the `ScopeNeedsReview` section.
- `Waiting` = the PRs of the `ScopeMine` section where `DeriveStatus` gives `StatusPendingReview`. `DeriveStatus` gives `StatusDraft` before `StatusPendingReview`, so a draft is never `Waiting`.
- `Ready` = the PRs of the `ScopeMine` section where `DeriveStatus` gives `StatusApproved`.
- A PR with CI failed, changes requested, needs reply, conflict, draft, or in merge queue goes into no count.
- `DeriveStatus` gives `StatusPendingReview` to a PR that matches no rule, for example an approved PR with pending CI. Such a PR counts as `Waiting`.

### Hook flow (`stats.Hook.Process`)
1. Count the stats from the snapshot.
2. If the last run succeeded with the same counts, return nil.
3. Render the template, then run `sh -c <line>` through `execx.Runner` with a 30-second timeout. Without the timeout, a hung command keeps `notifying` true, and argus stops all desktop notifications.
   - The timeout kills only `sh`. For a compound line (`a && b`, a pipe), a child process can keep the stdout pipe open, and `cmd.Wait` blocks. Thus `execx.Exec.Run` reads the output through its own pipes. When the context is done, it reads for 1 second more, then closes the pipes and returns. The child keeps running after the timeout. The README documents this (revmux round 2). A normal exit with a background child that keeps the pipes open still returns the exit code and a nil error. (Revmux round 1: a global `cmd.WaitDelay` also fired after a normal exit, so it was replaced.)
4. On exit code 0, keep the counts. On a non-zero exit, return an error with the exit code and stderr. The next snapshot tries again.

## What Goes Where
- **Implementation Steps**: code, tests, and docs in this repo.
- **Post-Completion**: a manual check in a real agterm session.

## Implementation Steps

### Task 1: Parse the `[stats_hook]` config table

**Files:**
- Modify: `internal/config/config.go`
- Modify: `internal/config/config_test.go`

- [x] add `StatsHook *template.Template` to `Config`. Nil means no hook.
- [x] add a `StatsData` struct with the fields `Review`, `Waiting` and `Ready` (type `int`)
- [x] add a `reflect.Type` parameter to `checkFields`, `checkBranch` and `checkField`, and change the `data` parameter of `execute` to `any`. `[[commands]]` pass `CommandData`
- [x] add `stats_hook.run` to `fileConfig`, then parse it, validate its fields against `StatsData`, and render it once with `StatsData{}`, the same as `[[commands]]`
- [x] write tests: a valid template, a missing table, an empty `run`
- [x] write tests: a template parse error, an unknown field such as `{{.Owner}}`
- [x] run `make test` - must pass before task 2

### Task 2: Count the stats from a snapshot

**Files:**
- Create: `internal/stats/stats.go`
- Create: `internal/stats/stats_test.go`

- [x] add `Counts` (equal to `config.StatsData`, or a type alias of it) and `Count(snap *poller.Snapshot, me string) Counts` with the count rules above
- [x] write table-driven tests: a review section, a pending PR, an approved PR, a draft, a CI failed PR, a conflict, a merge queue PR
- [x] write tests: a snapshot without the needs-review or my-PRs section gives zero counts
- [x] run `make test` - must pass before task 3

### Task 3: Run the hook command on a change of the counts

**Files:**
- Modify: `internal/stats/stats.go`
- Modify: `internal/stats/stats_test.go`
- Modify: `internal/execx/runner.go`
- Modify: `internal/execx/runner_test.go`

- [x] add `Hook{Runner execx.Runner; Template *template.Template; User string}` and its `Process(ctx, snap) error` method with the hook flow above
- [x] write tests with a fake runner: the first snapshot runs `sh -c` with the rendered line
- [x] write tests: the same counts again run nothing; changed counts run the command again
- [x] write tests: a non-zero exit returns an error with stderr, and the next snapshot with the same counts runs again
- [x] write tests: a runner error returns an error, and the context of the run has a deadline
- [x] in `internal/execx/runner.go`, make `Exec.Run` close the output pipes 1 second after the context is done
- [x] write a test in `internal/execx/runner_test.go`: `sh -c 'sleep 10 & wait'` with a short context deadline returns in less than 5 seconds
- [x] run `make test` - must pass before task 4

### Task 4: Run the notifier and the hook from the TUI

**Files:**
- Modify: `internal/tui/app.go`
- Modify: `internal/tui/app_test.go`
- Modify: `cmd/argus/main.go`
- Create: `cmd/argus/main_test.go`

- [x] add `Notifiers []Notifier` with a `Process` method that calls each item in order and returns `errors.Join` of the errors
- [x] in `cmd/argus/main.go`, add a function `newNotifier(cfg, n) tui.Notifier`. It returns `n` when `cfg.StatsHook` is nil. Otherwise it returns `tui.Notifiers{n, &stats.Hook{...}}`. A nil `*stats.Hook` must never go into the list: a nil pointer in an interface panics on the first snapshot
- [x] write tests for `newNotifier` in `cmd/argus/main_test.go`: without `[stats_hook]` it returns the notifier only; with it, the list has the notifier and the hook
- [x] write tests for `Notifiers`: each item gets the snapshot; an error of the first item does not stop the second; the errors are joined
- [x] run `make test` - must pass before task 5

### Task 5: Verify acceptance criteria
- [x] verify the three counts and the change rule against the Overview
- [x] verify that argus without `[stats_hook]` runs no hook command
- [x] run the full test suite: `make test` and `go test -race ./...`
- [x] run `make lint`

### Task 6: [Final] Update documentation
- [x] add `[stats_hook]` to `README.md` with the agterm example and the count rules
- [x] add `internal/stats` to the package layout in `CLAUDE.md`
- [x] move this plan to `docs/plans/completed/` (skipped - the exec harness moves the plan)

## Post-Completion
*Items requiring manual intervention or external systems - no checkboxes, informational only*

**Manual verification**:
- Run argus in an agterm session with the example config. Check that the sidebar row shows the info line.
- Approve one of your PRs on GitHub. After the next refresh, check that `ready` goes up by one and `waiting` goes down by one.
- The info line stays after argus quits. agterm drops it on a relaunch. A clear on quit is a possible follow-up.
