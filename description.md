Make Overview fallback files selectable and load their diffs on unfold

Replace the plain stats fallback in internal/tui/detail.go with collapsed itemFile entries for each returned PRFiles row. Keep GitHub counts, unavailable counts, binary labels, explanations, partial-list notice and PR totals. Preserve the existing 20-screen calculation, long-line retry, fitting diff view and empty/error states. Reuse j/k, J/K, za, Enter, header clicks and fold state across resize.

Use a complete per-file patch immediately, without a size gate on manual expansion. For missing, truncated or invalid patches, show an inline loading line and asynchronously fetch the selected file's versions at the PR merge base and head through the authenticated GitHub client. Compute the unified text diff locally, using the previous name for renames and an empty side for additions/deletions. No clone required. No file-content fetch during preload, selection or resize.

Deduplicate pending loads, cache successes by PR revision and path, invalidate on revision change and prevent stale results from affecting another PR or revision. Show binary and failure reasons inline. Do not infer binary from an absent patch. Skip known binary loads and retry failed loads on fold and reopen. Keep other files usable.

Update existing fallback and folded-limit assertions. Add TestOverviewChangesOnDemand with fake dependencies covering an oversized file, navigation and clicks, missing/incomplete patches, loading, caching, failed retry, binary handling, partial lists, resize and a PR switch during a load with the same path. Add TestPRFileDiff with an httptest GitHub server covering revision selection, file versions, renames, additions, deletions, binary content and errors. Keep fitting diff regressions passing. Update README.md with expansion, GitHub recovery and retry behavior.

## Files

- `internal/tui/detail.go`
- `internal/tui/app.go`
- `internal/tui/mouse.go`
- `internal/tui/detail_test.go`
- `internal/tui/mouse_test.go`
- `internal/gh/filediff.go`
- `internal/gh/filediff_test.go`
- `internal/gh/detail.go`
- `internal/model/pr.go`
- `go.mod`
- `go.sum`
- `README.md`