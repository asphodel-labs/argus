Show a four-second confirmation after successful review launches

Add a compact, highlighted banner centered near the top of the Argus PR panes.
- On the first render after a successful p launch, show “✓ Review started · #123”. For a successful custom command invoked through Shift+P, show “✓ <command name> done · #123”. Capture the invocation source and PR number before asynchronous work begins so navigation cannot change the confirmation. Show nothing while pending.
- Use the existing Claude and custom action completion paths. Preserve status messages, worktree warnings, refresh behavior, clone prompts and errors. Failed launches and already-open sessions produce no success confirmation.
- Draw over the panes without shifting content, taking focus, changing selection or intercepting keys. Keep the banner visible when the status line is crowded.
- Reuse MessageTimeout (four seconds) with independent banner state and a generation identifier. A newer confirmation replaces the previous one and receives a full timeout. Stale timers cannot dismiss it.
- Keep existing bindings and launch behavior. Leave Shift+P unbound by default. Keep v, unrelated bindings, command-line invocations of the same custom command and the standalone CLI unchanged.
- Add TestReviewToast in internal/tui/reviewtoast_test.go with subtests using fakeLauncher and fakeCommander. Exercise actual key dispatch, asynchronous completion after navigation, rendered text, highlighting and placement, crowded status, unchanged pane geometry and focus, navigation, timeout scheduling and stale expiry, warnings, failures, open sessions, missing clones, unbound Shift+P and unrelated invocation paths. Use simulated expiry messages without waiting four seconds.
- «you check» [open: app] [check: person, access risk from assigning a shortcut] Confirm that Shift+P grants no new access or default command and still runs only the command you configured.

## Files

- `internal/tui/app.go`
- `internal/tui/actions.go`
- `internal/tui/launch.go`
- `internal/tui/cmdline.go`
- `internal/tui/styles.go`
- `internal/tui/reviewtoast.go`
- `internal/tui/reviewtoast_test.go`