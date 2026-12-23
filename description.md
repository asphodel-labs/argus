Distinguish resolved review threads in Discussions

Update the existing threadHead and thread rendering in internal/tui/detail.go using Thread.IsResolved and the existing Muted style. Update the README example and rendering assertions. Keep folding, navigation and thread order unchanged.
- Add TestDetailResolvedThreadStyle to verify folded and expanded resolved threads show exactly one ✓ Resolved label and muted headers, including the location and folded preview. Inspect styled output as well as stripped text.
- Expanded resolved authors are muted. Comment bodies retain normal contrast and diff colors remain intact.
- Mixed-thread tests preserve active styling, reply indicators, selection, unresolved-first order and ordinary conversation styling.
- «you check» [open: app] [needs: data PR with active and resolved review threads] [check: person, visual balance depends on the terminal theme] In Discussions, active threads stand out at a glance and resolved threads remain comfortable to read folded and expanded.

## Files

- `internal/tui/detail.go`
- `internal/tui/detail_test.go`
- `README.md`