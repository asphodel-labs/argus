package gh

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"

	"github.com/asphodel-labs/argus/internal/model"
)

// ErrNotFound means that GitHub cannot find the repository or the PR.
var ErrNotFound = errors.New("not found")

// actionsAppSlug is the app slug of the check runs of GitHub Actions.
const actionsAppSlug = "github-actions"

// Page sizes of the detail query. The query reads the first or the last
// page only; it does not paginate.
const (
	detailChecks         = 100
	detailReviews        = 100
	detailThreads        = 100
	detailThreadComments = 50
	detailComments       = 100
	detailReviewRequests = 50
	detailAssignees      = 50
	detailStackEntries   = 50
)

var checkFields = fmt.Sprintf(`commits(last: 1) {
        nodes {
          commit {
            statusCheckRollup {
              state
              contexts(first: %d) {
                nodes {
                  __typename
                  ... on CheckRun {
                    name
                    status
                    conclusion
                    detailsUrl
                    checkSuite { app { slug } workflowRun { databaseId } }
                  }
                  ... on StatusContext {
                    context
                    state
                    targetUrl
                    creator { login }
                  }
                }
              }
            }
          }
        }
      }`, detailChecks)

var checksQuery = `query PRChecks($owner: String!, $repo: String!, $number: Int!) {
 repository(owner:$owner,name:$repo) {
 pullRequest(number:$number) { id headRefOid ` + checkFields + ` }
 }
}`

var detailQuery = fmt.Sprintf(`query PRDetail($owner: String!, $repo: String!, $number: Int!) {
  repository(owner: $owner, name: $repo) {
    mergeCommitAllowed
    squashMergeAllowed
    rebaseMergeAllowed
    deleteBranchOnMerge
    pullRequest(number: $number) {
      id
      number
      changedFiles additions deletions
      title
      url
      state
      body
      isDraft
      isInMergeQueue
      mergeable
      mergeStateStatus
      reviewDecision
      createdAt
      updatedAt
      headRefOid baseRefOid
      headRefName
      baseRefName
      repository { name owner { login } }
      author { __typename login }
      labels(first: 20) { nodes { name } }
      %s
      reviews(last: %d) {
        totalCount
        nodes { id author { __typename login } state body submittedAt }
      }
      reviewThreads(first: %d) {
        totalCount
        nodes {
          id
          path
          line
          originalLine
          isOutdated
          isResolved
          hunk: comments(first: 1) { nodes { diffHunk } }
          comments(first: %d) { nodes { ...CommentFields } }
        }
      }
      comments(last: %d) {
        totalCount
        nodes { ...CommentFields }
      }
      reviewRequests(first: %d) {
        nodes {
          requestedReviewer {
            __typename
            ... on User { id login name }
            ... on Team { id combinedSlug name }
            ... on Bot { id login }
          }
        }
      }
      assignees(first: %d) { nodes { id login name } }
      stack {
        id
        number
        size
        entries(first: %d) { nodes { position pullRequest { number title state } } }
      }
      stackEntry { position }
    }
  }
}

fragment CommentFields on Comment {
  ... on Node { id }
  author { __typename login }
  body
  createdAt
  ... on Reactable { reactionGroups { content viewerHasReacted reactors { totalCount } } }
}`, checkFields, detailReviews, detailThreads, detailThreadComments, detailComments,
	detailReviewRequests, detailAssignees, detailStackEntries)

type reactionGroupJSON struct {
	Content          string `json:"content"`
	ViewerHasReacted bool   `json:"viewerHasReacted"`
	Reactors         struct {
		TotalCount int `json:"totalCount"`
	} `json:"reactors"`
}

type commentJSON struct {
	ID             string              `json:"id"`
	Author         *actorJSON          `json:"author"`
	Body           string              `json:"body"`
	CreatedAt      time.Time           `json:"createdAt"`
	ReactionGroups []reactionGroupJSON `json:"reactionGroups"`
}

// comment returns the comment. It drops the reaction groups with no reactors.
func (c commentJSON) comment() model.Comment {
	out := model.Comment{ID: c.ID, Author: c.Author.actor(), Body: c.Body, CreatedAt: c.CreatedAt}
	for _, g := range c.ReactionGroups {
		if g.Reactors.TotalCount == 0 {
			continue
		}
		out.Reactions = append(out.Reactions, model.Reaction{
			Content:          g.Content,
			Count:            g.Reactors.TotalCount,
			ViewerHasReacted: g.ViewerHasReacted,
		})
	}
	return out
}

type checkContextJSON struct {
	Typename string `json:"__typename"`

	// CheckRun fields.
	Name       string  `json:"name"`
	Status     string  `json:"status"`
	Conclusion *string `json:"conclusion"`
	DetailsURL *string `json:"detailsUrl"`
	CheckSuite *struct {
		App *struct {
			Slug string `json:"slug"`
		} `json:"app"`
		WorkflowRun *struct {
			DatabaseID int64 `json:"databaseId"`
		} `json:"workflowRun"`
	} `json:"checkSuite"`

	// StatusContext fields.
	Context   string  `json:"context"`
	State     string  `json:"state"`
	TargetURL *string `json:"targetUrl"`
	Creator   *struct {
		Login string `json:"login"`
	} `json:"creator"`
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// check returns the check. Only a check run of GitHub Actions with a
// workflow run is rerunnable.
func (c checkContextJSON) check() model.Check {
	if c.Typename == "StatusContext" {
		out := model.Check{Name: c.Context, URL: deref(c.TargetURL)}
		if c.Creator != nil {
			out.App = c.Creator.Login
		}
		switch model.CheckState(c.State) {
		case model.CheckPending, model.CheckExpected:
			out.Status = "PENDING"
		default:
			out.Status = "COMPLETED"
			out.Conclusion = c.State
		}
		return out
	}
	out := model.Check{
		Name:       c.Name,
		Status:     c.Status,
		Conclusion: deref(c.Conclusion),
		URL:        deref(c.DetailsURL),
	}
	if s := c.CheckSuite; s != nil {
		if s.App != nil {
			out.App = s.App.Slug
		}
		if s.WorkflowRun != nil && out.App == actionsAppSlug {
			out.WorkflowRunID = s.WorkflowRun.DatabaseID
			out.Rerunnable = out.WorkflowRunID != 0
		}
	}
	return out
}

// prDetailJSON embeds the summary fields. Its own Comments, Reviews, and
// ReviewThreads fields hide the summary fields with the same JSON names,
// so the decoder fills only the detail shape.
type prDetailJSON struct {
	model.ChangeTotals
	prSummaryJSON
	BaseSHA          string `json:"baseRefOid"`
	Body             string `json:"body"`
	HeadRefName      string `json:"headRefName"`
	MergeStateStatus string `json:"mergeStateStatus"`
	Commits          struct {
		Nodes []struct {
			Commit struct {
				StatusCheckRollup *struct {
					State    string `json:"state"`
					Contexts struct {
						Nodes []checkContextJSON `json:"nodes"`
					} `json:"contexts"`
				} `json:"statusCheckRollup"`
			} `json:"commit"`
		} `json:"nodes"`
	} `json:"commits"`
	Reviews struct {
		TotalCount int `json:"totalCount"`
		Nodes      []struct {
			ID          string     `json:"id"`
			Author      *actorJSON `json:"author"`
			State       string     `json:"state"`
			Body        string     `json:"body"`
			SubmittedAt *time.Time `json:"submittedAt"`
		} `json:"nodes"`
	} `json:"reviews"`
	ReviewThreads struct {
		TotalCount int `json:"totalCount"`
		Nodes      []struct {
			ID           string `json:"id"`
			Path         string `json:"path"`
			Line         *int   `json:"line"`
			OriginalLine *int   `json:"originalLine"`
			IsOutdated   bool   `json:"isOutdated"`
			IsResolved   bool   `json:"isResolved"`
			Hunk         struct {
				Nodes []struct {
					DiffHunk string `json:"diffHunk"`
				} `json:"nodes"`
			} `json:"hunk"`
			Comments struct {
				Nodes []commentJSON `json:"nodes"`
			} `json:"comments"`
		} `json:"nodes"`
	} `json:"reviewThreads"`
	Comments struct {
		TotalCount int           `json:"totalCount"`
		Nodes      []commentJSON `json:"nodes"`
	} `json:"comments"`
	ReviewRequests struct {
		Nodes []struct {
			RequestedReviewer *reviewerJSON `json:"requestedReviewer"`
		} `json:"nodes"`
	} `json:"reviewRequests"`
	Assignees struct {
		Nodes []userJSON `json:"nodes"`
	} `json:"assignees"`
}

// userJSON is a user with its node id and its display name.
type userJSON struct {
	ID    string  `json:"id"`
	Login string  `json:"login"`
	Name  *string `json:"name"`
}

func (u userJSON) actor() model.Actor {
	return model.Actor{ID: u.ID, Login: u.Login, Name: deref(u.Name), Typename: model.TypenameUser}
}

// reviewerJSON is a member of the GitHub RequestedReviewer union.
type reviewerJSON struct {
	Typename     string  `json:"__typename"`
	ID           string  `json:"id"`
	Login        string  `json:"login"`
	CombinedSlug string  `json:"combinedSlug"`
	Name         *string `json:"name"`
}

// actor returns the reviewer. ok is false for a type that the query does
// not read, for example a Mannequin.
func (r reviewerJSON) actor() (model.Actor, bool) {
	switch r.Typename {
	case model.TypenameUser, model.TypenameBot:
		return model.Actor{ID: r.ID, Login: r.Login, Name: deref(r.Name), Typename: r.Typename}, true
	case model.TypenameTeam:
		return model.Actor{ID: r.ID, Login: r.CombinedSlug, Name: deref(r.Name), Typename: r.Typename}, true
	}
	return model.Actor{}, false
}

type detailResponse struct {
	Repository *struct {
		MergeCommitAllowed  bool          `json:"mergeCommitAllowed"`
		SquashMergeAllowed  bool          `json:"squashMergeAllowed"`
		RebaseMergeAllowed  bool          `json:"rebaseMergeAllowed"`
		DeleteBranchOnMerge bool          `json:"deleteBranchOnMerge"`
		PullRequest         *prDetailJSON `json:"pullRequest"`
	} `json:"repository"`
}

// PRDetail returns one PR with the summary fields and the detail fields:
// body, checks, reviews, threads with all comments and reactions, PR
// comments, the merge fields, the requested reviewers, and the assignees. It returns an error that wraps
// ErrNotFound if GitHub cannot find the repository or the PR. It does not
// set NewestAuthor; only the search summaries fill it.
func (c *Client) PRDetail(ctx context.Context, owner, repo string, n int) (model.PR, error) {
	name := fmt.Sprintf("PR detail %s/%s#%d", owner, repo, n)
	vars := map[string]any{"owner": owner, "repo": repo, "number": n}
	var resp detailResponse
	if err := c.query(ctx, name, detailQuery, vars, &resp); err != nil {
		var gqlErr *api.GraphQLError
		if errors.As(err, &gqlErr) && allNotFound(gqlErr) {
			return model.PR{}, fmt.Errorf("%s: %w", name, ErrNotFound)
		}
		return model.PR{}, err
	}
	if resp.Repository == nil || resp.Repository.PullRequest == nil {
		return model.PR{}, fmt.Errorf("%s: %w", name, ErrNotFound)
	}

	r := resp.Repository
	d := r.PullRequest
	pr := d.pr()
	pr.Body = d.Body
	pr.BaseSHA = d.BaseSHA
	totals := d.ChangeTotals
	pr.ChangeTotals = &totals
	pr.HeadRef = d.HeadRefName
	pr.MergeStateStatus = model.MergeStateStatus(d.MergeStateStatus)
	pr.DeleteBranchOnMerge = r.DeleteBranchOnMerge
	for _, m := range []struct {
		allowed bool
		method  model.MergeMethod
	}{
		{r.MergeCommitAllowed, model.MergeMethodMerge},
		{r.SquashMergeAllowed, model.MergeMethodSquash},
		{r.RebaseMergeAllowed, model.MergeMethodRebase},
	} {
		if m.allowed {
			pr.MergeMethods = append(pr.MergeMethods, m.method)
		}
	}

	d.fillChecks(&pr)

	pr.ReviewCount = d.Reviews.TotalCount
	for _, rv := range d.Reviews.Nodes {
		review := model.Review{ID: rv.ID, Author: rv.Author.actor(), State: rv.State, Body: rv.Body}
		if rv.SubmittedAt != nil {
			review.SubmittedAt = *rv.SubmittedAt
		}
		pr.Reviews = append(pr.Reviews, review)
	}

	pr.ThreadCount = d.ReviewThreads.TotalCount
	for _, t := range d.ReviewThreads.Nodes {
		th := model.Thread{ID: t.ID, Path: t.Path, IsResolved: t.IsResolved, Outdated: t.IsOutdated}
		if t.Line != nil {
			th.Line = *t.Line
		}
		if t.OriginalLine != nil {
			th.OriginalLine = *t.OriginalLine
		}
		if len(t.Hunk.Nodes) > 0 {
			th.Hunk = t.Hunk.Nodes[0].DiffHunk
		}
		for _, cm := range t.Comments.Nodes {
			th.Comments = append(th.Comments, cm.comment())
		}
		pr.Threads = append(pr.Threads, th)
	}

	pr.CommentCount = d.Comments.TotalCount
	for _, cm := range d.Comments.Nodes {
		pr.Comments = append(pr.Comments, cm.comment())
	}

	for _, rr := range d.ReviewRequests.Nodes {
		if rr.RequestedReviewer == nil {
			continue
		}
		if a, ok := rr.RequestedReviewer.actor(); ok {
			pr.RequestedReviewers = append(pr.RequestedReviewers, a)
		}
	}
	for _, u := range d.Assignees.Nodes {
		pr.Assignees = append(pr.Assignees, u.actor())
	}
	return pr, nil
}

func (d *prDetailJSON) fillChecks(pr *model.PR) {
	if k := len(d.Commits.Nodes); k > 0 {
		if roll := d.Commits.Nodes[k-1].Commit.StatusCheckRollup; roll != nil {
			pr.Rollup = model.CheckState(roll.State)
			for _, cc := range roll.Contexts.Nodes {
				pr.Checks = append(pr.Checks, cc.check())
			}
		}
	}
}

// PRChecks verifies individual contexts even when the rollup hasn't changed.
func (c *Client) PRChecks(ctx context.Context, pr model.PR) (model.CheckState, []model.Check, error) {
	var resp detailResponse
	vars := map[string]any{"owner": pr.Repo.Owner, "repo": pr.Repo.Name, "number": pr.Number}
	if err := c.query(ctx, "PR checks", checksQuery, vars, &resp); err != nil {
		return "", nil, err
	}
	if resp.Repository == nil || resp.Repository.PullRequest == nil {
		return "", nil, ErrNotFound
	}
	d := resp.Repository.PullRequest
	if d.ID != pr.ID || d.HeadRefOid != pr.HeadSHA || len(d.Commits.Nodes) != 1 {
		return "", nil, errors.New("incomplete or outdated checks")
	}
	if roll := d.Commits.Nodes[0].Commit.StatusCheckRollup; roll != nil && (roll.State == "" || roll.Contexts.Nodes == nil) {
		return "", nil, errors.New("incomplete check contexts")
	}
	var result model.PR
	d.fillChecks(&result)
	return result.Rollup, result.Checks, nil
}
