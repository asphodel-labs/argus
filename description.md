PR с запросом ревью на команду пропадает при обновлении

Failure: a single-PR refresh removes a PR from Needs my review while a review request to the viewer's team is still active. The section search uses review-requested:@me (internal/gh/search.go:24), which also returns PRs requested from a team of the viewer. PRSummary (internal/gh/search.go:399-405) reads only requestedReviewer { ... on User { login } } and compares the login with the viewer. A team request decodes with an empty login, so FollowUpOnly becomes true. When no follow-up is due, replacePR (internal/poller/poller.go:698) deletes the row. The row comes back only at the next full refresh.

Criteria:
1. PRSummary returns FollowUpOnly=false for an open, unassigned PR with an active review request to a team that the viewer belongs to. The result agrees with the review-requested:@me search, also for a member of a child team.
2. PRSummary returns FollowUpOnly=true when the only requests are to other users or to teams that the viewer does not belong to, and the viewer is not assigned.
3. A direct user request and an assignment work as now. Make an extra GitHub request only when the PR has a team request and no direct request or assignment of the viewer.
4. When the team membership cannot be read, PRSummary returns an error, or keeps the membership unknown so that the poller retains the old value. It must not report FollowUpOnly=true, because that removes the row.

Possible way: when a team request is present and there is no direct match, run the same review-requested:@me search limited to the repository of the PR, read all its pages, and look for the PR ID. This uses the same rule as the section search. Another way is good if it meets the criteria.

Tests: extend TestFollowUpMembership in internal/gh/followup_test.go with a team of the viewer, a team of other people, and a failed membership read. The present case with "requestedReviewer":{} expects removal; make it an explicit team that the viewer is not in. Add a case to TestFollowUpSingleRefresh in internal/poller/poller_test.go: a row with an active team request stays, with an unchanged Total, after a refresh with no follow-up due. The new team case must fail on the present code. Tests use the httptest server and fakes, never real GitHub.

Narrow tests: go test ./internal/gh -run '^TestFollowUp' -count=1 and go test ./internal/poller -run '^TestFollowUp' -count=1

A Finding of the review after main of followup#02.

Severity: medium
Place: internal/gh/search.go:405

A follow-up; run it or close it. The section search uses review-requested:@me, which includes requests to teams the viewer belongs to, as documented in [GitHub's search reference](https://docs.github.com/en/search-github/searching-on-github/searching-issues-and-pull-requests#search-by-pull-request-review-status-and-reviewer). The new membership check selects only User reviewers. For an unassigned PR requested from the viewer's team, a single-PR refresh therefore sets FollowUpOnly to true and removes the row whenever no follow-up is due, even if the team request remains active. Previously the poller retained the independent membership established by the search. Recheck team membership consistently with the section search and cover an active team request during single-PR refresh.