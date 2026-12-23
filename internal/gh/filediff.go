package gh

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"strings"
	"unicode/utf8"

	"github.com/aymanbagabas/go-udiff"

	"github.com/asphodel-labs/argus/internal/model"
)

// PRFileDiff returns unified hunks and whether either version is binary.
func (c *Client) PRFileDiff(ctx context.Context, pr model.PR, f model.ChangedFile) (string, bool, error) {
	if f.Binary {
		return "", true, nil
	}
	if pr.BaseSHA == "" || pr.HeadSHA == "" {
		return "", false, fmt.Errorf("missing PR revision")
	}
	root := "repos/" + pr.Repo.FullName()
	var old, head string
	if f.Status != "added" {
		var comparison struct {
			MergeBase struct{ SHA string } `json:"merge_base_commit"`
		}
		path := root + "/compare/" + pr.BaseSHA + "..." + pr.HeadSHA + "?per_page=1"
		if err := c.rest.DoWithContext(ctx, http.MethodGet, path, nil, &comparison); err != nil {
			return "", false, fmt.Errorf("find merge base: %w", err)
		}
		if comparison.MergeBase.SHA == "" {
			return "", false, fmt.Errorf("missing merge base")
		}
		name := f.Filename
		if f.PreviousFilename != "" {
			name = f.PreviousFilename
		}
		var err error
		old, err = c.fileVersion(ctx, pr.Repo, name, comparison.MergeBase.SHA)
		if err != nil {
			return "", false, fmt.Errorf("load merge base: %w", err)
		}
		if binaryContent(old) {
			return "", true, nil
		}
	}
	if f.Status != "removed" {
		var err error
		head, err = c.fileVersion(ctx, pr.Repo, f.Filename, pr.HeadSHA)
		if err != nil {
			return "", false, fmt.Errorf("load head: %w", err)
		}
		if binaryContent(head) {
			return "", true, nil
		}
	}
	// Overview supplies its own file headers.
	_, hunks, _ := strings.Cut(udiff.Unified("old", "new", old, head), "\n")
	_, hunks, _ = strings.Cut(hunks, "\n")
	return hunks, false, nil
}

func binaryContent(s string) bool { return strings.ContainsRune(s, 0) || !utf8.ValidString(s) }

const fileBlobQuery = `query($owner: String!, $repo: String!, $expression: String!) {
  repository(owner: $owner, name: $repo) {
    object(expression: $expression) {
      ... on Blob { oid }
    }
  }
}`

// Resolve the Git tree entry at revision:path. The Contents endpoint can
// follow a symlink, while its Git blob holds the link target itself.
func (c *Client) fileVersion(ctx context.Context, repo model.Repo, name, sha string) (string, error) {
	vars := map[string]any{"owner": repo.Owner, "repo": repo.Name, "expression": sha + ":" + name}
	var respData struct {
		Repository struct {
			Object struct {
				OID string `json:"oid"`
			}
		}
	}
	if err := c.query(ctx, "resolve file blob", fileBlobQuery, vars, &respData); err != nil {
		return "", err
	}
	oid := respData.Repository.Object.OID
	if oid == "" {
		return "", fmt.Errorf("no Git blob for %s at %s", name, sha)
	}
	path := "repos/" + repo.FullName() + "/git/blobs/" + oid
	ctx = withHeaders(ctx, http.Header{"Accept": {"application/vnd.github.raw+json"}})
	resp, err := c.rest.RequestWithContext(ctx, http.MethodGet, path, nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var buf strings.Builder
	_, err = io.Copy(&buf, resp.Body)
	return buf.String(), err
}
