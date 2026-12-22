Preload PR details with focused priority and per-PR cache freshness

Replace the TUI's delayed cursor loading and full-refresh cache wipe with a shared background scheduler using the existing Detailer.PRDetail call and in-memory cache. Cover the following with deterministic fake Detailer tests.
- Reconcile initial, full, single-PR and load-more snapshots against poller.Snapshot.Sections[].PRs. Preload missing or stale entries, including collapsed sections and newly loaded pages. Deduplicate by PR ID and remove obsolete pending work.
- Run at most two calls concurrently. Promote the latest focused PR immediately to the next free slot without the one-second timer. Let running calls finish and process remaining work in snapshot order. Explicit loads, cursor changes and refreshes share pending and running work.
- Show cached details immediately. An unchanged full refresh makes no new calls for fresh entries. Compare UpdatedAt with the summary of the last successful load and reload only affected PRs. Preserve merge queue changes, Snapshot.Changed invalidation for targeted updates including CI, and successful local action invalidation.
- Discard obsolete results when a PR changes during a call and schedule one follow-up for its latest version. Background completions never switch the pane. Failures release capacity without a retry loop and allow retry on explicit load or the next refresh.
- Preserve explicit load keys, pane focus and the last shown PR on non-PR rows. Update existing tests that expect cache clearing or delayed loading. Add scheduler tests under TestDetailPreload. Update README.md to describe preloading and cache reuse.

## Files

- `internal/tui/app.go`
- `internal/tui/detail.go`
- `internal/tui/actions.go`
- `internal/tui/detail_test.go`
- `internal/tui/app_test.go`
- `cmd/argus/main.go`
- `README.md`