package gh

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/asphodel-labs/argus/internal/model"
)

// Only the reviewed search and single-PR refresh need this history. Keep
// bodies, diffs and check details out of the list queries.
const reviewFields = "author { login } state submittedAt commit { oid }"
const commentFields = "author { login } createdAt state"
const pageFields = "pageInfo { hasNextPage endCursor }"
const threadFields = "id comments(first: 10) { " + pageFields + " nodes { " + commentFields + " } }"
const followUpFields = `
 history: reviews(first: 50) { ` + pageFields + ` nodes { ` + reviewFields + ` } }
 discussions: reviewThreads(first: 20) { ` + pageFields + ` nodes { ` + threadFields + ` } }
`

type historyPage[T any] struct {
	Nodes    []T
	PageInfo struct {
		HasNextPage bool
		EndCursor   string
	}
}

type reviewEvent struct {
	Author      actorJSON
	State       string
	SubmittedAt time.Time
	Commit      struct{ OID string }
}

type threadComment struct {
	Author    actorJSON
	CreatedAt time.Time
	State     string
}

type discussion struct {
	ID       string
	Comments historyPage[threadComment]
}

type followUpHistory struct {
	History     historyPage[reviewEvent]
	Discussions historyPage[discussion]
}

// Continue only connections that overflow the inline selection.
func readHistory[T any](ctx context.Context, c *Client, id, kind, field, fields string, page historyPage[T], rl *RateLimit) ([]T, error) {
	nodes := page.Nodes
	for page.PageInfo.HasNextPage {
		cursor := page.PageInfo.EndCursor
		query := fmt.Sprintf(`query FollowUp($id: ID!, $after: String!) {
 rateLimit { cost remaining resetAt }
 node(id: $id) { ... on %s { more: %s(first: 100, after: $after) { %s nodes { %s } } } }
 }`, kind, field, pageFields, fields)
		var resp struct {
			RateLimit rateLimitJSON
			Node      struct{ More *historyPage[T] }
		}
		if err := c.query(ctx, "follow-up "+field, query, map[string]any{"id": id, "after": cursor}, &resp); err != nil {
			return nil, err
		}
		*rl = resp.RateLimit.rateLimit()
		if resp.Node.More == nil || cursor == "" || resp.Node.More.PageInfo.EndCursor == cursor {
			return nil, fmt.Errorf("incomplete follow-up %s", field)
		}
		page = *resp.Node.More
		nodes = append(nodes, page.Nodes...)
	}
	return nodes, nil
}

func (c *Client) withFollowUp(ctx context.Context, n prSummaryJSON, viewer string, rl *RateLimit) (model.PR, error) {
	pr := n.pr()
	if viewer == "" {
		return pr, nil
	}
	pr.FollowUpChecked = true
	if pr.State != "OPEN" || strings.EqualFold(pr.Author.Login, viewer) {
		return pr, nil
	}
	reviews, err := readHistory(ctx, c, n.ID, "PullRequest", "reviews", reviewFields, n.History, rl)
	if err != nil {
		return pr, err
	}
	var last reviewEvent
	for _, r := range reviews {
		if strings.EqualFold(r.Author.Login, viewer) && r.State != "PENDING" && !r.SubmittedAt.IsZero() && !r.SubmittedAt.Before(last.SubmittedAt) {
			last = r
		}
	}
	if last.State != "COMMENTED" && last.State != "CHANGES_REQUESTED" {
		return pr, nil
	}
	// A commit can be created before review and pushed afterward. Compare
	// revisions whenever possible. GitHub can omit the review's commit.
	if last.Commit.OID != "" && pr.HeadSHA != "" {
		pr.FollowUp = last.Commit.OID != pr.HeadSHA
	} else if len(n.Commits.Nodes) > 0 {
		pr.FollowUp = n.Commits.Nodes[0].Commit.CommittedDate.After(last.SubmittedAt)
	}
	if pr.FollowUp {
		return pr, nil
	}
	if pr.Author.Login == "" {
		return pr, nil
	}
	threads, err := readHistory(ctx, c, n.ID, "PullRequest", "reviewThreads", threadFields, n.Discussions, rl)
	if err != nil {
		return pr, err
	}
	for _, thread := range threads {
		comments, err := readHistory(ctx, c, thread.ID, "PullRequestReviewThread", "comments", commentFields, thread.Comments, rl)
		if err != nil {
			return pr, err
		}
		var firstViewer, lastAuthor time.Time
		for _, comment := range comments {
			if comment.State == "PENDING" || comment.CreatedAt.IsZero() {
				continue
			}
			if strings.EqualFold(comment.Author.Login, viewer) && (firstViewer.IsZero() || comment.CreatedAt.Before(firstViewer)) {
				firstViewer = comment.CreatedAt
			}
			if strings.EqualFold(comment.Author.Login, pr.Author.Login) && comment.CreatedAt.After(lastAuthor) {
				lastAuthor = comment.CreatedAt
			}
		}
		if !firstViewer.IsZero() && lastAuthor.After(firstViewer) && lastAuthor.After(last.SubmittedAt) {
			pr.FollowUp = true
			break
		}
	}
	return pr, nil
}
