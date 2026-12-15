// Package stats counts the PR stats of a snapshot and runs the stats hook.
package stats

import (
	"github.com/asphodel-labs/argus/internal/config"
	"github.com/asphodel-labs/argus/internal/model"
	"github.com/asphodel-labs/argus/internal/poller"
)

// Counts holds the stats of one snapshot. The fields are the template fields
// of the stats hook.
type Counts = config.StatsData

// Count returns the stats of snap for the user me.
// Review is the number of PRs in the needs-review section. Waiting and Ready
// are the PRs of the my-PRs section with StatusPendingReview and
// StatusApproved.
func Count(snap *poller.Snapshot, me string) Counts {
	var c Counts
	for _, sec := range snap.Sections {
		switch sec.Scope.Kind {
		case poller.ScopeNeedsReview:
			c.Review = len(sec.PRs)
		case poller.ScopeMine:
			for _, pr := range sec.PRs {
				switch model.DeriveStatus(pr, me) {
				case model.StatusPendingReview:
					c.Waiting++
				case model.StatusApproved:
					c.Ready++
				}
			}
		}
	}
	return c
}
