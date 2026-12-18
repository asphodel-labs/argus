ETag poll of open PRs, single-PR refresh, faster CI updates

Make argus show PR and CI changes in about 15 s. Today a change waits for a notification and a full refresh (internal/poller/poller.go, checkNotifications and refresh), and CI waits up to refresh_interval (10 min).

Config:
- New key pr_poll_interval in internal/config/config.go: Go duration, default 15s, a zero or negative value is an error. Add Config.PRPollInterval and pass it in poller.Options (cmd/argus/main.go).

gh client (internal/gh):
- In rest.go, next to Notifications, add a call that sends GET repos/{owner}/{repo}/pulls/{number} with If-None-Match (through withHeaders). Add the same kind of call for GET repos/{o}/{r}/commits/{sha}/check-runs and GET repos/{o}/{r}/commits/{sha}/status. Each call returns changed (bool), the ETag, and an error. Read a 304 as Notifications does: an api.HTTPError with StatusCode 304 gives changed=false, the same ETag, and a nil error. A 403 or 429 returns an error that the poller can tell apart as a secondary limit error.
- Add a call that reads one PR by owner, repo, and number through repository { pullRequest(number:) }. It reads the same fields and the same rateLimit as searchQuery in search.go and decodes through prSummaryJSON.pr(). Share the field list between the two queries (one constant or fragment, not a copy).
- Add the new methods to the poller.GH interface.

Poller (internal/poller):
- A separate tick every PRPollInterval polls each PR of the ScopeNeedsReview and ScopeMine sections of the last snapshot. Keep the ETag for each PR ID in memory only. The first 200 for a PR with no stored ETag only stores the ETag. A later 200 marks the PR as changed. Remove the stored ETags of PRs that leave these sections.
- While the Rollup of a polled PR is PENDING or EXPECTED, also poll check-runs and status of its headRefOid with an ETag. A 200 on either one (after the first) marks the PR as changed. No CI calls for other rollup states.
- After the poll calls of a tick, run the single-PR refresh for each changed PR. Replace the PR in every section that holds its ID, then send one snapshot with Snapshot.Changed []string = the replaced IDs. A PR whose state is not OPEN leaves every section, and the Total of each such section goes down by one. The call obeys the rate limit pause (notePause, RateLimitFloor) and stores the new RateLimit. A failed call sends Update{Err} and keeps the old summary. A single-PR refresh keeps RefreshedAt and is not a full refresh. A full refresh and a load more send an empty Changed.
- A failed poll call skips that PR for the tick, sends Update{Err}, and does not change the full refresh backoff. A secondary limit error (403 or 429) doubles the poll interval, up to RefreshInterval, until a tick succeeds.
- A tick with only 304 answers sends no snapshot and makes no GraphQL call.

Notifications (checkNotifications):
- A new thread is a thread of a 200 reply whose UpdatedAt is after the previous LastModified (p.lastModified, parsed as an HTTP date with http.ParseTime). A thread with an UpdatedAt at or before that time is old: it starts no refresh, even if it is unread. The first check only stores LastModified, as today. If the previous LastModified does not parse, every thread counts as new (the rule today). Reason: GitHub sets UpdatedAt on each new event of a thread. A thread ID test misses a new event on a thread that is already on the page.
- The repo of a thread comes from Repository.FullName (Notification.Repo). The PR number comes from the last path segment of Subject.URL (form .../repos/{o}/{r}/pulls/{n}). A URL that does not parse counts as an unknown PR.
- A new thread of type PullRequest whose repo and number match a PR in the snapshot, and whose reason is not review_requested or assign, runs a single-PR refresh of that PR at once (one refresh per PR, also if several threads match it). Any other new thread makes a full refresh due after min_refresh_gap, as today. A 200 reply with no new thread makes nothing due.

TUI (internal/tui/app.go, handlePoller):
- A snapshot with Changed also runs diffMarks, so the changed PR gets its marks. For each changed ID, drop that entry from the detail cache. Reload the shown PR only if its ID is in Changed. Keep the other loaded details. The notifier and the stats hook get the snapshot as they do today.

Docs: update the 'Refresh and rate limit' section and the config table in README.md with pr_poll_interval, the ETag poll, the CI poll, and the secondary limit backoff.

Criteria (all automatic):
- internal/gh tests with httptest and recorded JSON in internal/gh/testdata/: the PR, check-runs, and status calls send If-None-Match when an ETag is given. A 304 gives not changed, the same ETag, and a nil error. A 200 gives the new ETag. The single-PR query decodes recorded JSON into the same model.PR as the matching search node.
- internal/poller tests with a fake GH and a fake clock: a 304 tick sends no snapshot and no GraphQL call. A 200 tick runs one single-PR refresh and sends a snapshot whose Changed holds the PR ID, with the PR replaced in every section that holds it. A merged PR leaves its sections and the Totals go down. CI calls go out only while the rollup is PENDING or EXPECTED. The first poll of a PR only stores the ETag. A poll error does not change the full refresh backoff. A 429 doubles the poll interval up to RefreshInterval and a successful tick resets it. A new known-PR notification (PR number from Subject.URL) runs a single-PR refresh. A new review_requested notification makes a full refresh due. An old unread thread (UpdatedAt before the previous LastModified) in a 200 reply starts no single-PR refresh and makes no full refresh due.
- internal/tui teatest: a snapshot with Changed gives the changed PR its marks, and reloads the detail only when the changed PR is the shown one.
- internal/config test: pr_poll_interval parses, defaults to 15s, and rejects 0 and a negative value.
- Tests never call real GitHub. make test and make lint pass.

## Files

- `internal/config/config.go`
- `internal/config/config_test.go`
- `internal/gh/rest.go`
- `internal/gh/rest_test.go`
- `internal/gh/search.go`
- `internal/gh/search_test.go`
- `internal/gh/testdata/`
- `internal/poller/poller.go`
- `internal/poller/poller_test.go`
- `internal/tui/app.go`
- `internal/tui/app_test.go`
- `cmd/argus/main.go`
- `README.md`