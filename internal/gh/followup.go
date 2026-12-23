package gh

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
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
 headRefName headRepository { nameWithOwner }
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
	HeadRefName    string
	HeadRepository struct{ NameWithOwner string }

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
	if pr.HeadSHA != "" && pr.HeadSHA != last.Commit.OID && n.HeadRepository.NameWithOwner != "" && n.HeadRefName != "" {
		pr.FollowUp, err = c.headPushedAfter(ctx, n, last.SubmittedAt)
		if err != nil || pr.FollowUp {
			return pr, err
		}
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

// A pending review can point at an older revision when submitted. The
// commit date can also precede the push. Check the latest change on the
// source branch (possibly in a fork) against the head we actually read.
func (c *Client) headPushedAfter(ctx context.Context, n prSummaryJSON, submitted time.Time) (bool, error) {
	ref := "refs/heads/" + n.HeadRefName
	path := "repos/" + n.HeadRepository.NameWithOwner + "/activity?per_page=1&ref=" + url.QueryEscape(ref)
	var events []struct {
		After     string
		Timestamp time.Time
		PushedAt  time.Time `json:"pushed_at"`
	}
	if err := c.rest.DoWithContext(ctx, http.MethodGet, path, nil, &events); err != nil {
		return false, fmt.Errorf("follow-up activity for %s: %w", ref, err)
	}
	if len(events) == 0 || events[0].After != n.HeadRefOid {
		return false, nil
	}
	at := events[0].Timestamp
	if at.IsZero() {
		at = events[0].PushedAt
	}
	return at.After(submitted), nil
}
