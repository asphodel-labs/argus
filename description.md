Add session command history to the Argus : line

Keep history on the TUI Model and browsing state in each commandLine. Record trimmed submissions in handleCommandLine after rejecting stale and empty messages, before dispatch. Add TestCommandLineHistory with focused subtests.
- Reopening : recalls submitted commands with arguments and unknown names. Empty or whitespace-only submissions, cancelled input and stale Enter messages add nothing.
- Collapse consecutive duplicates only. Retain repeated commands separated by another command.
- Up recalls newest first and stops at the oldest. Down moves newer and restores the exact input saved before the first Up. Empty history and Down at the current input leave text unchanged.
- Recall runs nothing. Editing and submitting a recalled command runs the edited text once without changing the original stored entry.
- Preserve typing, Backspace, Tab completion, Esc cancellation and navigation outside the dialog. A fresh Model starts empty. Do not persist history.
- Update README.md under Command line to explain Up, Down, input restoration, Enter and session-only history.

## Files

- `internal/tui/app.go`
- `internal/tui/cmdline.go`
- `internal/tui/cmdline_test.go`
- `README.md`