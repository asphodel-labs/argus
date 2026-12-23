Unify scroll-first navigation in Discussions and Overview diff files

Update handleDetailAction and the existing detailPane item navigation in internal/tui/detail.go. Use rendered item bounds for down/up actions instead of relying solely on followScroll to change selection after a header leaves the viewport. Retain the existing next_item and prev_item actions. Add TestDetailItemNavigation with table-driven cases and update existing tests whose old scrolling expectations change.

Done criteria:
- In Discussions (threads, PR comments and reviews) and Overview diff files, j/Down scrolls one rendered line while the focused item's end is below the viewport. Once the end is visible, the next press selects the next item and reveals its start. k/Up reverses this, entering the previous item at its end. Test long, short and folded items in both directions.
- When several items fit, focus advances one item per press without unnecessary viewport movement. Both folded file header rows belong to one target. No wrapping or automatic folding. Keep the focused item visible and › on its header when shown.
- Shift+J/K immediately select the adjacent item and reveal its header even from inside a long body. Preserve independent tab selections.
- Extend TestScrolledThreadActions to verify reply and quote-reply targets using fake GitHub after scrolling inside a long thread and crossing item boundaries in both directions. Files cannot become reply targets.
- Preserve PR list navigation, access to content before and after the item list, ordinary line scrolling without items, page scrolling, mouse controls and configurable action bindings. Cover these boundaries in the navigation tests and update README key descriptions.
- Record the revised vertical navigation behavior as a replacement for d-0026.

## Files

- `internal/tui/detail.go`
- `internal/tui/detail_test.go`
- `internal/tui/dialogs_test.go`
- `internal/tui/app_test.go`
- `README.md`