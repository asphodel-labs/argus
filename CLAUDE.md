# argus

argus is a Go terminal UI for GitHub pull requests. The module path is `github.com/asphodel-labs/argus`.
See `README.md` for the features and `docs/plans/` for the design.

## Commands

- `make build`: build `bin/argus` from `./cmd/argus`.
- `make test`: run `go test ./...`.
- `make lint`: check `gofmt -l .`, run `go vet ./...`, then run `golangci-lint run ./...`.
- `go test -race ./...`: run the tests with the race detector.

`make lint` runs golangci-lint only if it is installed. Without it, `make lint` prints "golangci-lint not installed, skipped".

## Package layout

- `cmd/argus/`: parse the `-config` flag, load the config, connect the packages, start the TUI. `argus pr <url>` runs the `p` launch without the TUI.
- `internal/config`: load `~/.config/argus/config.toml` and resolve the login with `gh api user`.
- `internal/execx`: the `Runner` interface for external commands, and `ShellQuote`.
- `internal/gh`: GraphQL search, PR detail, mutations, and REST calls through go-gh.
- `internal/model`: PR, Check, Thread, Review, and the status rules.
- `internal/poller`: the poll loop, the full refresh, and the snapshot diff to events. It has no TUI imports.
- `internal/notify`: send events with `agtermctl notify`, and keep `seen.json`.
- `internal/stats`: count the review, waiting, and ready PRs of a snapshot, and run the `[stats_hook]` command when a count changes.
- `internal/state`: the last merge method for each repo, the automatic label colors, and the PR cache.
- `internal/review`: worktree setup and cleanup, the revdiff overlay, the annotation parser, and the hunk check.
- `internal/commands`: run the custom commands of the config in the clone, in background or overlay mode.
- `internal/launch`: the Claude session through `agtermctl session new`, the open-session check, and the PR link parser of `argus pr`.
- `internal/tui`: the Bubble Tea model, the list and detail panes, the dialogs, and the status bar.
  After each message, `Model.Update` runs `followCursor` and then `syncDetail`. Put a cursor-driven change of the detail pane or the marks there, not in each key handler.
  `m.action` closes its origin dialog on success. A dialog that stays open after an action (for example `ciDialog`) sends its own result message with the dialog pointer. `handleCIRuns` drops a load result for a dialog that is not on the stack. `handleCIAction` keeps an action result for a closed dialog: it shows the result in the status bar and skips the reload.
  The reply and comment `textDialog` is the inline box of the detail pane (`m.detail.compose`), not a dialog on the stack. `handleActionDone`, `handleEditorDone`, `requestQuit`, and the paste check it separately.

## Runner pattern

Every call to `git`, `gh`, `agtermctl`, `revdiff`, or `claude` goes through `execx.Runner`.
`execx.Exec` is the real runner. Tests give a fake runner that records the arguments and returns set output.
`Runner.Run` returns an error only when the command cannot start or the context stops it. A non-zero exit gives the exit code and a nil error.
The `ctrl+e` editor of the text dialogs is the exception: it runs through `tea.ExecProcess`, because it needs the terminal. Tests replace `editorCmd` and `execProcess` in `internal/tui/editor.go`.

## Test rules

- Tests never call real GitHub, real `agtermctl`, or `git` on a real clone.
- `internal/gh` tests use an `httptest` server with recorded JSON from `internal/gh/testdata/`.
- `internal/review` tests use golden files in `internal/review/testdata/`. Git tests use temporary repositories.
- TUI tests use `teatest` and fake dependencies.
- Every change needs new or updated tests. Run `make test` and `make lint` before a commit.
