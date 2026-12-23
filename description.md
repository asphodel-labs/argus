Add independent file folds and a 20-screen limit to PR Overview

Extend the existing Overview Changes renderer and detail navigation. Add automated fixture-based tests under TestOverviewChanges for the new behavior.
- Start files expanded. Fold and reopen individual files independently, retaining both --- and +++ header lines, current-file and fold markers, and restoring highlighted hunks. Cover added, removed and renamed files.
- In focused Overview, reuse next_item/prev_item (J/K), toggle_fold (za) and select (Enter). J initially selects the first file. Selection follows scrolling. Clicking either header line toggles its file. Keep the toggled header visible. Test remapped controls and contextual help. Document them in README.md.
- Keep session folds keyed by PR and file path through resize and tab changes. Test isolation between PRs and from discussion selection, folding and actions. Stats and CI have no file folding.
- Measure the fully expanded wrapped diff including headers against 20 detail content heights, excluding the tab bar. Preserve the three-row long-line retry. Test above three screens, exactly 20 screens and one row over after retry. The last case shows stats and “Diff exceeds 20 screens.” Folding cannot change eligibility.
- Test cached resize transitions, clamped scrolling, no additional file requests and existing binary, missing, incomplete, inconsistent and partial-data fallbacks. Update existing size and highlighting fixtures for the new threshold.

## Files

- `internal/tui/detail.go`
- `internal/tui/detail_test.go`
- `internal/tui/highlight.go`
- `internal/tui/highlight_test.go`
- `internal/tui/mouse.go`
- `internal/tui/mouse_test.go`
- `internal/tui/keys.go`
- `internal/tui/actions.go`
- `internal/tui/app_test.go`
- `README.md`