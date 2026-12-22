Notifications omit unavailable queue status

Follow-up of queue#01 after its review in main (commit 3ffbba7112d8acb52662c9017c4d2a27020c0b4e).

Criteria:
1. Fixed: [medium] internal/notify/notify.go:87 — When a queue read fails or a rate-limit pause interrupts pagination, the poller publishes updated PRs with a nil queue. If those PRs produce events, this branch calls Send without the queue label. Both event and overflow notifications consequently omit the queue status while the status bar shows Queue unavailable. Pass snap.QueueLabel() through the same notification path for unavailable snapshots and cover that case with the fake runner.
2. Fixed: criterion 4 not met: Fake agterm calls include the same count in event and overflow summary bodies. Preserve silence without events, first-run silence, quiet hours and the five-notification cap.