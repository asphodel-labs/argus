Повторить обновление PR после сбоя

Failure: in internal/poller/poller.go refreshPRs (lines 527-543), a failed PRSummary call sends Update{Err} and continues. The PR ID does not go back in p.prDue. pollPR already stored the new ETag, so later polls get a 304. The change shows only at the next full refresh (RefreshInterval), not at the next PR poll tick.
Fix: collect the IDs of failed reads in the loop. After the loop, put them back in p.prDue with markDue, so that the next tick reads them again. Do not re-add them inside the loop, because that loops forever on a steady error. Keep the rate limit pause behaviour as it is: after notePause, the loop stops, and the rest of prDue stays.
Criteria: a PR whose single-PR refresh failed is read again on the next tick, and its change reaches a snapshot with Changed.
Test: add TestPRPollFailedRefreshRetriesNextTick in internal/poller/poller_test.go, next to TestPRPoll200RefreshesThePR. The fake PullETag gives a 200. PRSummary fails once with a plain error, then succeeds. The next tick gets a 304 from PullETag. Expect one Update with Err, then a snapshot with the PR in Changed. Run: go test ./internal/poller -run 'TestPRPoll'.

A Finding of the review after main of etagpoll#01.

Severity: medium
Place: internal/poller/poller.go:520

Trigger: a poll call gets a 200 and stores the new ETag, then the GraphQL call that reads that PR again fails (for example a network error or a 502). Path: refreshPRs takes the ID out of prDue, sends Update{Err}, and continues; the ID does not go back in prDue. Impact: the stored ETag already matches GitHub, so later polls get a 304. The change shows only at the next full refresh (up to refresh_interval, 10 min), not in about 15 s as the Ticket's goal says. This is new code, and it is the same kind of problem as Finding 2, which the Worker fixed only for a failed CI call. Fix: put the ID back in prDue after a failed call (for example on the next tick), or do not store the new ETag until the refresh succeeds.