Show current PR detail preload progress in the status bar

Track finished calls in the existing detail scheduler. Derive the batch total from finished calls plus pending and running entries. Count each returning call once, including failures and superseded calls. Reset at idle. Append a muted `preloading n/m` segment after existing status messages. Keep scheduling, cache rules and retries unchanged.
- Add TestDetailPreload cases covering 0/3 → 1/3 → 2/3 → hidden, a new batch starting at zero, a failure advancing progress and a final failure clearing it.
- Verify added work raises m without resetting n, an unchanged queue rebuild preserves counts, dropped pending work reduces m, and repeated or superseded loads never produce n > m. Count a queued replacement separately from its running predecessor.
- Verify a fresh-cache refresh from idle shows no progress.
- Add TestStatusBar cases for the rendered progress text, idle output and narrow widths. Preserve filters, sort, refresh time, errors, pause notices, messages, help and truncation. Verify scheduler progress reaches the rendered model view.
- Keep existing preload and status bar tests passing. Explain `preloading n/m` and when it disappears in README.md.

## Files

- `internal/tui/detail.go`
- `internal/tui/app.go`
- `internal/tui/statusbar.go`
- `internal/tui/detail_test.go`
- `internal/tui/statusbar_test.go`
- `README.md`