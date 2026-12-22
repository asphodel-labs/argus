Show GitHub merge queues with :queue and report their size on refresh

Read GitHub merge queues for distinct repository/base-branch pairs in the loaded poller sections. Carry complete ordered queue data and its total in the snapshot. Add the built-in :queue command, status count and matching agterm notification count. Keep the existing PR indicators and stats hook unchanged.

Done criteria, covered by new TestQueue-prefixed tests using fake dependencies:
- GitHub fixtures cover two branches, duplicate section membership, pagination, PRs outside the loaded sections, ascending queue position and empty queues.
- Full and successful single-PR refresh batches update the total. Respect rate-limit pauses. A queue failure preserves PR updates, marks queue data unavailable or stale, and recovers on success without a false zero or partial total.
- :queue completes and is reserved against custom commands. Its scrollable read-only dialog groups by repository and branch, shows position, PR number and title, updates on refresh, handles empty and unavailable states and restores the previous selection on Esc. The status bar shows Queue N including zero.
- Fake agterm calls include the same count in event and overflow summary bodies. Preserve silence without events, first-run silence, quiet hours and the five-notification cap.
- Document :queue, coverage and refresh behavior in README.md.

## Files

- `internal/gh/queue.go`
- `internal/gh/queue_test.go`
- `internal/gh/testdata/queue.json`
- `internal/poller/poller.go`
- `internal/poller/poller_test.go`
- `internal/tui/cmdline.go`
- `internal/tui/queue.go`
- `internal/tui/queue_test.go`
- `internal/tui/app.go`
- `internal/tui/statusbar.go`
- `internal/tui/statusbar_test.go`
- `internal/config/config.go`
- `internal/config/config_test.go`
- `internal/notify/notify.go`
- `internal/notify/notify_test.go`
- `README.md`