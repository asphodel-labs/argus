package gh

import (
	"context"
	"errors"

	"github.com/asphodel-labs/argus/internal/model"
)

const queueQuery = `query MergeQueue($owner: String!, $repo: String!, $branch: String!, $after: String) {
 rateLimit { cost remaining resetAt }
 repository(owner: $owner, name: $repo) {
   mergeQueue(branch: $branch) {
     entries(first: 100, after: $after) {
       totalCount
       pageInfo { endCursor hasNextPage }
       nodes { position pullRequest { number title } }
     }
   }
 }
}`

type QueueEntry struct {
	Position    int
	PullRequest struct {
		Number int
		Title  string
	}
}

type QueuePage struct {
	TotalCount int
	Nodes      []QueueEntry
	PageInfo   struct {
		EndCursor   string
		HasNextPage bool
	}
}

// MergeQueue reads one page so the poller can check the rate limit between pages.
func (c *Client) MergeQueue(ctx context.Context, repo model.Repo, branch, after string) (QueuePage, RateLimit, error) {
	vars := map[string]any{"owner": repo.Owner, "repo": repo.Name, "branch": branch}
	if after != "" {
		vars["after"] = after
	}
	var data struct {
		RateLimit  RateLimit
		Repository *struct {
			MergeQueue *struct{ Entries *QueuePage }
		}
	}
	if err := c.query(ctx, "merge queue", queueQuery, vars, &data); err != nil {
		return QueuePage{}, data.RateLimit, err
	}
	if data.Repository == nil {
		return QueuePage{}, data.RateLimit, errors.New("missing repository")
	}
	q := data.Repository.MergeQueue
	if q == nil { // No queue configured.
		return QueuePage{}, data.RateLimit, nil
	}
	if q.Entries == nil {
		return QueuePage{}, data.RateLimit, errors.New("missing queue entries")
	}
	return *q.Entries, data.RateLimit, nil
}
