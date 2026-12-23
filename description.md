Revision changes erase remembered file folds

Follow-up of filediff#01 after its review in main (commit 3c09b75cd35be03a3fe062e93e9721bcdbc8fbf3).

Criteria:
1. Fixed: [medium] internal/tui/detail.go:384 — When either commit SHA changes, detailLoaded deletes every fold choice for the PR alongside the recovered diff cache. For example, fold a file in a fitting diff, then refresh after another commit lands on the PR. The same file opens again automatically. The previous behavior remembered explicit folds by PR and path for the session, which the spec requires preserving. Invalidate recovered content independently of explicit fold choices. Add a regression test covering a manually folded file that remains present after a revision change.
2. Fixed: criterion 5 not met: `internal/tui/mouse_test.go`