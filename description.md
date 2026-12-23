Restore the private PR cache at startup and refresh it asynchronously

After filediff#01 lands, persist the poller snapshot, loaded page counts, detail entries and loaded diffs in a versioned cache under the existing Argus state directory. Use the landed diff representation and revision keys. Add focused TestPRCache tests with temporary directories and fake GitHub responses.
- Restore matching data before any GitHub reply, including with an omitted configured user and a locally identified account. Show Saved and the refresh time. Navigation, tabs, scrolling and cached diffs work with GitHub blocked.
- Bind restoration to the authenticated host and account and configured scopes. Respect credential overrides. Skip uncertain identities. Never persist credentials. Missing, truncated, corrupt, incompatible and mismatched caches start empty.
- Run the normal full refresh at the restored page depth in the background. Failure or partial results preserve the saved list, details, diffs and disk cache, show the error and retain Saved until a successful retry.
- Reconcile by PR ID, updatedAt, queue membership and head SHA. Assert zero PRDetail and cached diff requests for unchanged entries. Fetch missing, new and changed details, invalidate obsolete diffs, prune removed entries from memory and disk and reject late results for superseded or removed entries.
- Refresh individual checks for reused details independently of the full detail query with bounded concurrency. Test CI-only changes with changed and unchanged rollups, empty checks and failed verification. Show stale checks until verified and retry failed verification on the next full refresh. Preserve existing regular CI polling.
- Restore without notification, stats hook, change marks or seen.json writes. The first live snapshot uses the existing seen state, reports new eligible events once and never repeats old events. Preserve first-run silence and quiet hours.
- Coalesce writes off the UI loop and finish pending writes on normal exit. Verify successful list, detail and diff loads survive restart, directory creation mode 0700, temporary and final file modes 0600, atomic replacement and the previous complete cache surviving an interrupted or failed write. Keep write errors nonfatal.

## Files

- `cmd/argus/main.go`
- `cmd/argus/main_test.go`
- `internal/config/config.go`
- `internal/config/config_test.go`
- `internal/state/cache.go`
- `internal/state/cache_test.go`
- `internal/gh/detail.go`
- `internal/gh/detail_test.go`
- `internal/poller/poller.go`
- `internal/poller/poller_test.go`
- `internal/tui/app.go`
- `internal/tui/detail.go`
- `internal/tui/statusbar.go`
- `internal/tui/cache.go`
- `internal/tui/cache_test.go`