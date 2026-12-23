package gh

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/asphodel-labs/argus/internal/model"
)

func mockHeadPush(t *testing.T, c *Client, day string) {
	t.Helper()
	rest, _ := newRESTTestClient(t, func(r *http.Request) restReply {
		if r.URL.Path != "/repos/dev/fork/activity" || r.URL.Query().Get("ref") != "refs/heads/topic/test" {
			t.Fatal(r.URL)
		}
		return restReply{status: 200, body: `[{"after":"new","timestamp":"2026-01-` + day + `T00:00:00Z"}]`}
	})
	c.rest = rest.rest
}

const sourceBranch = `"headRepository":{"nameWithOwner":"dev/fork"},"headRefName":"topic/test",`

func TestFollowUpSearch(t *testing.T) {
	const base = `"state":"OPEN","author":{"login":"dev"},"history":{"nodes":[{"author":{"login":"me"},"state":"COMMENTED","submittedAt":"2026-01-02T00:00:00Z","commit":{"oid":"old"}}]}`
	const commit = sourceBranch + `"headRefOid":"new","commits":{"nodes":[{"commit":{"committedDate":"2026-01-01T00:00:00Z"}}]}`
	const thread = `"discussions":{"nodes":[{"id":"thread","comments":{"nodes":[{"author":{"login":"me"},"createdAt":"2026-01-01T00:00:00Z"}],"pageInfo":{"hasNextPage":true,"endCursor":"comment"}}}]}`
	handle := func(req gqlRequest) reply {
		nodes, page := "", ""
		switch req.Variables["q"] {
		case QueryReviewRequested, QueryAssigned:
			nodes = `{"id":"both","state":"OPEN"}`
		case QueryReviewed:
			if !strings.Contains(req.Query, "submittedAt") || strings.Contains(req.Query, " body ") {
				t.Fatalf("unexpected selection %s", req.Query)
			}
			switch req.Variables["after"] {
			case nil:
				nodes = `{"id":"both",` + base + "," + commit + `},{"id":"quiet",` + base + `}`
				page = `,"pageInfo":{"hasNextPage":true,"endCursor":"second"}`
			case "second":
				nodes = `{"id":"reply",` + base + "," + thread + `},{"id":"push",` + base + "," + commit + `}`
			default:
				t.Fatal(req.Variables)
			}
		case nil:
			if req.Variables["id"] != "thread" || req.Variables["after"] != "comment" {
				t.Fatal(req.Variables)
			}
			return reply{200, `{"data":{"node":{"more":{"nodes":[{"author":{"login":"dev"},"createdAt":"2026-01-04T00:00:00Z"}]}}}}`}
		default:
			t.Fatal(req.Variables)
		}
		viewer := ""
		if req.Variables["q"] == QueryReviewed {
			viewer = `"viewer":{"login":"Me"},`
		}
		return reply{200, `{"data":{` + viewer + `"search":{"nodes":[` + nodes + `]` + page + `}}}`}
	}
	for range 2 {
		c, ft := newTestClient(t, handle)
		mockHeadPush(t, c, "03")
		res, err := c.NeedsMyReview(context.Background())
		if err != nil || len(ft.requests()) != 5 || res.IssueCount != 3 || len(res.PRs) != 3 {
			t.Fatalf("search: %+v %v", res, err)
		}
		for i, id := range []string{"both", "reply", "push"} {
			pr := res.PRs[i]
			if pr.ID != id || !pr.FollowUp || pr.FollowUpOnly != (i > 0) {
				t.Fatalf("row %d: %+v", i, pr)
			}
		}
	}
}

func TestFollowUpCycles(t *testing.T) {
	var n prSummaryJSON
	n.State = "OPEN"
	n.Author = &actorJSON{Login: "dev"}
	at := func(day int) time.Time { return time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC) }
	review := func(login, state string, day int) {
		n.History.Nodes = append(n.History.Nodes, reviewEvent{Author: actorJSON{Login: login}, State: state, SubmittedAt: at(day)})
	}
	comment := func(login string, day int) threadComment {
		return threadComment{Author: actorJSON{Login: login}, CreatedAt: at(day)}
	}
	thread := func(comments ...threadComment) discussion {
		return discussion{Comments: historyPage[threadComment]{Nodes: comments}}
	}
	c := &Client{}
	check := func(want bool) {
		t.Helper()
		pr, err := c.withFollowUp(context.Background(), n, "me", &RateLimit{})
		if err != nil || pr.FollowUp != want {
			t.Fatalf("due=%v want %v err=%v", pr.FollowUp, want, err)
		}
	}
	review("me", "PENDING", 1)
	n.Discussions.Nodes = []discussion{thread(comment("me", 1), comment("dev", 2))}
	check(false)
	review("me", "CHANGES_REQUESTED", 3)
	n.UpdatedAt = at(8)
	n.Discussions.Nodes = append(n.Discussions.Nodes, thread(comment("other", 1), comment("dev", 4)), thread(comment("me", 2), comment("other", 4)), thread(comment("dev", 4), comment("me", 5)))
	pending := comment("me", 2)
	pending.State = "PENDING"
	n.Discussions.Nodes = append(n.Discussions.Nodes, thread(pending, comment("dev", 4)))
	check(false)
	review("me", "PENDING", 6)
	review("other", "APPROVED", 7)
	n.Discussions.Nodes = append(n.Discussions.Nodes, thread(comment("me", 1), comment("dev", 4), comment("other", 5)))
	check(true)
	review("me", "COMMENTED", 6)
	check(false)
	n.Discussions.Nodes = append(n.Discussions.Nodes, thread(comment("me", 5), comment("dev", 7)))
	check(true)
	n.Author.Login = "me"
	check(false)
	n.Author.Login = "dev"
	review("me", "APPROVED", 8)
	n.Discussions.Nodes = append(n.Discussions.Nodes, thread(comment("me", 5), comment("dev", 9)))
	check(false)
}

func TestFollowUpSummaryCommit(t *testing.T) {
	const review = `{"author":{"login":"me"},"state":"CHANGES_REQUESTED","submittedAt":"2026-01-02T00:00:00Z","commit":{"oid":"old"}}`
	const reset = `,{"author":{"login":"me"},"state":"COMMENTED","submittedAt":"2026-01-04T00:00:00Z","commit":{"oid":"old"}}`
	for _, tc := range []struct {
		day, head, extra string
		due              bool
	}{
		// Same local commit date, different branch push times.
		{"01", "new", "", false},
		{"02", "new", "", false},
		{"03", "old", "", false},
		{"03", "new", "", true},
		{"03", "new", reset, false},
	} {
		c, _ := newTestClient(t, func(req gqlRequest) reply {
			if !strings.Contains(req.Query, "history: reviews") || !strings.Contains(req.Query, "commit { oid }") || !strings.Contains(req.Query, "headRefOid") {
				t.Fatal(req.Query)
			}
			return reply{200, `{"data":{"viewer":{"login":"me"},"repository":{"pullRequest":{
 ` + sourceBranch + `"id":"p","state":"OPEN","author":{"login":"dev"},"headRefOid":"` + tc.head + `",
 "updatedAt":"2026-01-06T00:00:00Z",
 "commits":{"nodes":[{"commit":{"committedDate":"2026-01-01T00:00:00Z","statusCheckRollup":{"state":"SUCCESS"}}}]},
 "history":{"nodes":[` + review + tc.extra + `]}
 }}}}`}
		})
		mockHeadPush(t, c, tc.day)
		pr, _, err := c.PRSummary(context.Background(), model.Repo{Owner: "a", Name: "b"}, 1)
		if err != nil || !pr.FollowUpChecked || pr.FollowUp != tc.due {
			t.Fatalf("%+v: due=%v err=%v", tc, pr.FollowUp, err)
		}
	}
}

func TestFollowUpMembership(t *testing.T) {
	const team = `{"requestedReviewer":{"__typename":"Team"}}`
	const direct = `{"requestedReviewer":{"__typename":"User","login":"ME"}}`
	const assigned = `{"login":"Me"}`
	for _, tc := range []struct {
		name, assignee, requests string
		search                   []string
		only, wantErr            bool
	}{
		{name: "assigned", assignee: assigned},
		{name: "direct", requests: direct},
		{name: "assigned and team", assignee: assigned, requests: team},
		{name: "team and direct", requests: team + "," + direct},
		{name: "other user", requests: `{"requestedReviewer":{"__typename":"User","login":"other"}}`, only: true},
		{name: "viewer team", requests: team, search: []string{`{"nodes":[{"id":"p"}]}`}},
		{name: "child team member on second page", requests: team, search: []string{
			`{"issueCount":2,"nodes":[{"id":"other"}],"pageInfo":{"hasNextPage":true,"endCursor":"next"}}`,
			`{"issueCount":2,"nodes":[{"id":"p"}]}`,
		}},
		{name: "other team", assignee: `{"login":"other"}`, requests: team, search: []string{`{"nodes":[{"id":"other"}]}`}, only: true},
		{name: "failed search", requests: team, search: []string{""}, wantErr: true},
		{name: "missing search", requests: team, search: []string{"null"}, wantErr: true},
		{name: "incomplete search", requests: team, search: []string{`{"issueCount":1,"nodes":[]}`}, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := 0
			c, ft := newTestClient(t, func(req gqlRequest) reply {
				if q := req.Variables["q"]; q != nil {
					if q != QueryReviewRequested+" repo:a/b" || page >= len(tc.search) || (page == 1 && req.Variables["after"] != "next") {
						t.Fatalf("unexpected search %v", req.Variables)
					}
					body := tc.search[page]
					page++
					if body == "" {
						return reply{200, `{"errors":[{"message":"unavailable"}]}`}
					}
					return reply{200, `{"data":{"search":` + body + `}}`}
				}
				if !strings.Contains(req.Query, "assignees(") || !strings.Contains(req.Query, "reviewRequests(") || !strings.Contains(req.Query, "requestedReviewer { __typename") {
					t.Fatal(req.Query)
				}
				return reply{200, `{"data":{"viewer":{"login":"me"},"repository":{"pullRequest":{"id":"p","state":"OPEN","assignees":{"nodes":[` + tc.assignee + `]},"reviewRequests":{"nodes":[` + tc.requests + `]}}}}}`}
			})
			pr, _, err := c.PRSummary(context.Background(), model.Repo{Owner: "a", Name: "b"}, 1)
			if (err != nil) != tc.wantErr || (!tc.wantErr && !pr.FollowUpChecked) || pr.FollowUpOnly != tc.only || len(ft.requests()) != 1+len(tc.search) {
				t.Fatalf("only=%v checked=%v requests=%d error=%v", pr.FollowUpOnly, pr.FollowUpChecked, len(ft.requests()), err)
			}
		})
	}
}
