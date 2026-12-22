Show a size-aware PR diff or file stats below Overview details

After r26 lands, extend its load queue and updatedAt cache to fetch GitHub PR changes. Add TestOverviewChanges-prefixed tests in internal/gh and internal/tui using httptest fixtures and fake dependencies.
- Append Changes after Description on Overview only. Render the complete unified diff with file names, hunk headers, context, additions and deletions when its wrapped rows fit within three detail content heights. Exclude the tab bar, Changes heading and preceding content from the measurement. Test exactly three heights and one row over, including long wrapped lines.
- Above the limit show each changed path with added and deleted counts and PR totals for files, additions and deletions. Recalculate from cached data on width-only and height-only resize in both directions and clamp the scroll offset.
- Preserve d-0014. Test <C-d>, <C-u>, <PageDown>, <PageUp>, gg and G scrolling the whole Overview with detail focus, j/k moving the list and unchanged Discussions and CI content.
- Follow file pagination. Test multiple pages and incomplete coverage against PR totals. Label partial lists and never present partial sums as PR totals.
- For known binary files or missing or truncated patches that prevent a full diff, show PR stats with a short explanation. Label confirmed binary files only. Preserve reported counts and mark unknown counts unavailable. Test these cases, loading, empty changes and load failure without losing existing details.
- Verify queue and cache reuse on revisit and resize, refresh on updatedAt change and protection against stale results after switching PRs or refreshing. Use no live GitHub calls.

## Files

- `internal/gh/detail.go`
- `internal/gh/rest.go`
- `internal/gh/rest_test.go`
- `internal/gh/testdata/pr_files.json`
- `internal/model/pr.go`
- `internal/tui/detail.go`
- `internal/tui/detail_test.go`
- `internal/tui/app.go`
- `internal/tui/app_test.go`