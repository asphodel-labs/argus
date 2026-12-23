Show immediate running feedback and timed results for p and Shift+P

Extend the existing reviewToast in internal/tui. Start it synchronously after launchClaude or runCustom passes its guards, only for the existing p and Shift+P confirmation paths. Allocate an ID at start and carry it through completion. Keep the asynchronous launch and existing status, warning, refresh and clone behavior.

Extend TestReviewToast using fake launchers and commands to prove these criteria.
- Before executing the returned asynchronous command, p shows `running Claude review · #7` and Shift+P shows `running inspect · #7` for a configured command named inspect. Running has no expiry or focus change and keeps the original target through navigation.
- On success replace running with done. On failure replace it with failed. Keep the command name and PR number in both cases. Expire either result after MessageTimeout (four seconds). Preserve existing status errors, including unavailable agterm and an already-open session, and worktree warnings.
- A missing clone opens the clone prompt and clears the matching running banner without showing failed.
- Missing selection, unloaded detail and unavailable launcher or commander retain their existing messages without starting a banner. Unbound Shift+P, command-line invocations and unrelated bindings remain unaffected.
- Older success, failure, missing-clone and expiry messages cannot overwrite or clear a newer banner. Cover overlapping launches, including the same command and PR twice.
- Preserve finder visibility, navigation, narrow-screen truncation and resizing. Update the existing assertions for the new banner wording.

## Files

- `internal/tui/reviewtoast.go`
- `internal/tui/reviewtoast_test.go`
- `internal/tui/launch.go`
- `internal/tui/cmdline.go`
- `internal/tui/actions.go`
- `internal/tui/app.go`