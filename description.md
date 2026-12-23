Discover follow-up reviews and mark them in Needs my review

Extend the existing GitHub NeedsMyReview merge, PR model, poller and TUI list. Use GitHub history and the viewer’s latest submitted review. Keep current filters and refresh schedules. Avoid full-detail reads for every candidate on every poll. Add focused TestFollowUp tests in gh, poller and tui using mock data.
- Discover previously reviewed open PRs without current requests or assignments, including later search pages. After a COMMENTED or CHANGES_REQUESTED review, independently detect new commits and subsequent author replies in review threads where the viewer previously commented.
- Exclude earlier activity, unrelated threads, other participants’ replies, pending reviews as triggers, approval, metadata changes, CI updates and viewer-authored PRs. Another reviewer’s later review must not hide the viewer’s review.
- The next submitted review clears the marker. A new comment review or change request resets the baseline for another cycle. Reconstruct the same result after restart.
- Merge by PR ID with existing requests and assignments. Verify one row and one count, retain independent membership after clearing, remove closed or merged PRs and preserve valid markers across single-PR refreshes.
- Render Follow-up needed alongside the normal row status only while due. Do not mutate GitHub requests or assignments.

## Files

- `internal/gh/search.go`
- `internal/gh/search_test.go`
- `internal/gh/followup.go`
- `internal/gh/followup_test.go`
- `internal/model/pr.go`
- `internal/poller/poller.go`
- `internal/poller/poller_test.go`
- `internal/tui/list.go`
- `internal/tui/list_test.go`