Truncate Overview diff rows and add a session-wide wrap toggle

Extend the Overview diff after filediff#01 lands. Replace the three-row retry with one row per logical line by default and unlimited wrapping when enabled.
- Test exact-width and overflowing context, added, removed and hunk lines and both file headers. Count display cells including selection and fold markers. End only overflowing rows with …, preserve wide characters and syntax highlighting from complete source text, and test narrower and wider resizes.
- Add toggle_diff_wrap to the normal keymap with default w. Test both directions, remapping, focused Overview help, reuse across PRs and wrap off in a fresh session. Leave other panes, PR body and comment wrapping and Discussions hunks unchanged.
- Preserve the selected file, every file's fold state and the top logical source line across reflow, including a wrapped continuation. Test clamping at the end of content.
- Count fully expanded one-row lines including headers against 20 content heights regardless of wrap or folds. Test a diff that fits only when truncated, the exact boundary, an over-limit diff and height changes. Wrapping an open diff shows complete text without switching to stats or collapsing files. Apply both modes to files loaded on unfold by filediff#01. Test with fake data and verify toggling does not refetch.
- Update existing Overview size, long-line, highlighting and wrapped-header tests for the new behavior. Put new TUI coverage under TestOverviewChanges and extend TestDefaultLoads for the default key.
- Update README.md's key table and diff description with the action, session default, full wrapping and revised limit. Remove the obsolete three-row retry.

## Files

- `internal/tui/detail.go`
- `internal/tui/highlight.go`
- `internal/tui/keys.go`
- `internal/tui/detail_test.go`
- `internal/tui/highlight_test.go`
- `internal/tui/app_test.go`
- `internal/tui/mouse_test.go`
- `internal/keymap/keymap.go`
- `internal/keymap/default.toml`
- `internal/keymap/config_test.go`
- `README.md`