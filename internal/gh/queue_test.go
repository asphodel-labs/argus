package gh

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/asphodel-labs/argus/internal/model"
)

func TestQueuePages(t *testing.T) {
	var pages map[string]json.RawMessage
	if err := json.Unmarshal([]byte(fixture(t, "queue.json").body), &pages); err != nil {
		t.Fatal(err)
	}
	c, _ := newTestClient(t, func(r gqlRequest) reply {
		if !strings.Contains(r.Query, "mergeQueue(branch: $branch)") || !strings.Contains(r.Query, "after: $after") || r.Variables["owner"] != "org" || r.Variables["repo"] != "api" {
			t.Fatalf("request %+v", r)
		}
		key := r.Variables["branch"].(string)
		if after, ok := r.Variables["after"].(string); ok {
			key = after
		}
		return reply{200, string(pages[key])}
	})
	repo := model.Repo{Owner: "org", Name: "api"}
	ctx := context.Background()
	first, rl, err := c.MergeQueue(ctx, repo, "main", "")
	if err != nil || rl.Remaining != 4321 || !first.PageInfo.HasNextPage || first.Nodes[0].PullRequest.Title != "Outside the list" {
		t.Fatal(first, rl, err)
	}
	last, _, err := c.MergeQueue(ctx, repo, "main", first.PageInfo.EndCursor)
	if err != nil || last.PageInfo.HasNextPage || last.Nodes[0].Position != 1 {
		t.Fatal(last, err)
	}
	for _, branch := range []string{"release", "disabled"} {
		page, _, err := c.MergeQueue(ctx, repo, branch, "")
		if err != nil || len(page.Nodes) != 0 {
			t.Fatal(page, err)
		}
	}
}
