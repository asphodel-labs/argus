Add Cmd+Enter to Argus submission dialogs and shortcut hints

Handle tea.KeyEnter with tea.ModSuper alongside Ctrl+S in textDialog and reviewDialog using the existing submission paths. Cover approvals including clean revdiff, comments, quote replies, thread replies, external-editor previews and annotated reviews. Leave unrelated confirmations and global bindings unchanged.
- Add TestCmdEnter subtests using synthetic Bubble Tea key events and fake submission callbacks or the existing fake GitHub client. Verify both shortcuts produce identical submissions, including optional approval text, inline replies, editor text, selected review event and annotations.
- Verify required empty text is rejected, repeated submission while sending is blocked and Cmd+Enter cannot confirm discard.
- Verify plain Enter inserts a newline and existing editing, cancellation and review event controls work.
- Assert both shortcuts appear in rendered optional, required, editor-preview, inline compose and review hints. Update the existing inline hint assertion. Update README submission instructions to show both shortcuts and explain terminal forwarding.

## Files

- `internal/tui/dialogs.go`
- `internal/tui/reviewdialog.go`
- `internal/tui/dialogs_test.go`
- `internal/tui/reviewdialog_test.go`
- `internal/tui/compose_test.go`
- `README.md`