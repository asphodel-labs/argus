Повтор PR между страницами поиска стирает сохранённые данные

Failure: a full refresh can accept an incomplete PR list and erase saved data. The organization and personal scopes use sort:updated-desc, so a PR can move between pages while the pages load. fetchPages (internal/poller/poller.go:780) appends page.PRs and does not check for repeated PR IDs. The check in fetchAll (internal/poller/poller.go:766) compares only IssueCount with len(res.PRs). With 100 matches on two pages, one repeated PR and one missing PR still give 100 entries. The refresh then succeeds, clears Saved, and removes the details and diffs of the missing PR from memory and disk.

SearchAll in internal/gh/search.go already rejects a repeated PR ID. fetchPages does not use SearchAll, because it reads only the loaded page count.

Criteria:
1. fetchPages returns an error when a PR ID occurs twice in the pages of one full refresh, also when HasNextPage is still true after the last page read. fetchAll then fails as for other incomplete search results: no snapshot is published, the paging state does not change, and the usual error and backoff apply.
2. After RestoreDepth with a two-page scope, a refresh with one repeated and one missing PR, where the entry count equals IssueCount, sends an Update with Err and no Snapshot. The next refresh with correct pages publishes the full snapshot.
3. loadMore keeps its present behavior: it skips a repeated PR and gives no error.

Test: add TestPRCacheOverlappingPages in internal/poller/poller_test.go, next to TestPRCachePageDepth. Let fakeGH.Search return overlapping pages for one query. The test must fail on the present code. Keep the change in internal/poller.

Narrow test: go test ./internal/poller -run '^(TestPRCache.*|TestKeptPageCount|TestLoadMoreSkipsGapAndKeepsBackoff)$' -count=1

A Finding of the review after main of r44#02.

Severity: high
Place: internal/poller/poller.go:788

A follow-up; run it or close it. fetchPages appends results without checking for repeated PR IDs. Organization and personal searches use sort:updated-desc, so a PR can move between pages during a refresh, a case already recognized by loadMore. With 100 matches over two pages, one repeated PR and one missing PR still produce 100 decoded entries. The aggregate completeness check accepts the result, clears Saved and prunes the missing PR's details and diffs from memory and disk. Reject overlapping pages during full refresh before publishing the snapshot, and cover this with a restored multi-page test.