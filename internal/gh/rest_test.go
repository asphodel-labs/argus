package gh

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"

	"github.com/asphodel-labs/argus/internal/model"
)

// restReply is the response of the fake REST transport.
type restReply struct {
	status int
	header http.Header
	body   string
}

// restTransport serves REST replies and records each request.
type restTransport struct {
	handle func(r *http.Request) restReply
	mu     sync.Mutex
	reqs   []*http.Request
}

func (f *restTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.reqs = append(f.reqs, r)
	f.mu.Unlock()

	rep := f.handle(r)
	h := rep.header
	if h == nil {
		h = http.Header{}
	}
	if rep.body != "" && h.Get("Content-Type") == "" {
		h.Set("Content-Type", "application/json; charset=utf-8")
	}
	return &http.Response{
		StatusCode: rep.status,
		Status:     http.StatusText(rep.status),
		Header:     h,
		Body:       io.NopCloser(bytes.NewBufferString(rep.body)),
		Request:    r,
	}, nil
}

func (f *restTransport) requests() []*http.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*http.Request(nil), f.reqs...)
}

func newRESTTestClient(t *testing.T, handle func(r *http.Request) restReply) (*Client, *restTransport) {
	t.Helper()
	ft := &restTransport{handle: handle}
	c, err := New(api.ClientOptions{Host: "github.com", AuthToken: "test-token", Transport: ft})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c, ft
}

func TestRerun(t *testing.T) {
	repo := model.Repo{Owner: "acme", Name: "api"}
	tests := []struct {
		name string
		call func(c *Client) error
		path string
	}{
		{"failed jobs", func(c *Client) error { return c.RerunFailedJobs(context.Background(), repo, 1001) },
			"/repos/acme/api/actions/runs/1001/rerun-failed-jobs"},
		{"all jobs", func(c *Client) error { return c.RerunWorkflow(context.Background(), repo, 1001) },
			"/repos/acme/api/actions/runs/1001/rerun"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, ft := newRESTTestClient(t, func(*http.Request) restReply {
				return restReply{status: http.StatusCreated, body: "{}"}
			})
			if err := tt.call(c); err != nil {
				t.Fatalf("rerun: %v", err)
			}
			reqs := ft.requests()
			if len(reqs) != 1 {
				t.Fatalf("requests = %d, want 1", len(reqs))
			}
			if reqs[0].Method != http.MethodPost || reqs[0].URL.Path != tt.path || reqs[0].URL.Host != "api.github.com" {
				t.Errorf("request = %s %s", reqs[0].Method, reqs[0].URL)
			}
		})
	}
}

func TestRerunError(t *testing.T) {
	c, _ := newRESTTestClient(t, func(*http.Request) restReply {
		return restReply{status: http.StatusForbidden, body: `{"message": "This workflow run is not rerunnable"}`}
	})
	err := c.RerunFailedJobs(context.Background(), model.Repo{Owner: "acme", Name: "api"}, 7)
	var httpErr *api.HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusForbidden {
		t.Fatalf("err = %v, want HTTP 403", err)
	}
	if httpErr.Message != "This workflow run is not rerunnable" {
		t.Errorf("message = %q", httpErr.Message)
	}
}

// restFixture returns a 200 REST reply with the body of testdata/name.
func restFixture(t *testing.T, name string) restReply {
	t.Helper()
	f := fixture(t, name)
	return restReply{status: f.status, body: f.body}
}

func TestDefaultBranch(t *testing.T) {
	c, ft := newRESTTestClient(t, func(*http.Request) restReply {
		return restFixture(t, "repo.json")
	})
	got, err := c.DefaultBranch(context.Background(), model.Repo{Owner: "acme", Name: "api"})
	if err != nil {
		t.Fatalf("DefaultBranch: %v", err)
	}
	if got != "master" {
		t.Errorf("branch = %q, want master", got)
	}
	reqs := ft.requests()
	if len(reqs) != 1 || reqs[0].Method != http.MethodGet || reqs[0].URL.Path != "/repos/acme/api" {
		t.Errorf("requests = %v", reqs)
	}
}

func TestDefaultBranchNotFound(t *testing.T) {
	c, _ := newRESTTestClient(t, func(*http.Request) restReply {
		return restReply{status: http.StatusNotFound, body: `{"message": "Not Found"}`}
	})
	_, err := c.DefaultBranch(context.Background(), model.Repo{Owner: "acme", Name: "gone"})
	var httpErr *api.HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusNotFound {
		t.Fatalf("err = %v, want HTTP 404", err)
	}
	if !strings.HasPrefix(err.Error(), "default branch acme/gone: ") {
		t.Errorf("err = %q", err)
	}
}

func TestBranchRuns(t *testing.T) {
	c, ft := newRESTTestClient(t, func(*http.Request) restReply {
		return restFixture(t, "branch_runs.json")
	})
	got, err := c.BranchRuns(context.Background(), model.Repo{Owner: "acme", Name: "api"}, "master", 20)
	if err != nil {
		t.Fatalf("BranchRuns: %v", err)
	}
	reqs := ft.requests()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d, want 1", len(reqs))
	}
	r := reqs[0]
	if r.Method != http.MethodGet || r.URL.Path != "/repos/acme/api/actions/runs" {
		t.Errorf("request = %s %s", r.Method, r.URL)
	}
	q := r.URL.Query()
	if q.Get("branch") != "master" || q.Get("per_page") != "20" || q.Get("exclude_pull_requests") != "true" {
		t.Errorf("query = %v", q)
	}
	// The fork pull_request run 30433650 is dropped. The schedule run stays.
	want := []model.WorkflowRun{
		{
			ID: 30433642, Number: 562, Attempt: 2, Workflow: "CI", Title: "Fix the retry loop",
			Event: "push", Status: "completed", Conclusion: "failure",
			HeadSHA:   "acb5820ced9479c074f688cc328bf03f341a511d",
			UpdatedAt: time.Date(2026, 11, 19, 10, 15, 0, 0, time.UTC),
			URL:       "https://github.com/acme/api/actions/runs/30433642",
		},
		{
			ID: 30433700, Number: 88, Attempt: 1, Workflow: "Nightly", Title: "Nightly",
			Event: "schedule", Status: "queued", Conclusion: "",
			HeadSHA:   "acb5820ced9479c074f688cc328bf03f341a511d",
			UpdatedAt: time.Date(2026, 11, 19, 3, 0, 0, 0, time.UTC),
			URL:       "https://github.com/acme/api/actions/runs/30433700",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("runs =\n%+v\nwant\n%+v", got, want)
	}
}

func TestBranchRunsEmpty(t *testing.T) {
	c, _ := newRESTTestClient(t, func(*http.Request) restReply {
		return restReply{status: http.StatusOK, body: `{"total_count": 0, "workflow_runs": []}`}
	})
	got, err := c.BranchRuns(context.Background(), model.Repo{Owner: "acme", Name: "api"}, "main", 20)
	if err != nil {
		t.Fatalf("BranchRuns: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("runs = %+v, want none", got)
	}
}

func TestBranchRunsServerError(t *testing.T) {
	c, _ := newRESTTestClient(t, func(*http.Request) restReply {
		return restReply{status: http.StatusInternalServerError, body: `{"message": "Server Error"}`}
	})
	_, err := c.BranchRuns(context.Background(), model.Repo{Owner: "acme", Name: "api"}, "main", 20)
	var httpErr *api.HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusInternalServerError {
		t.Fatalf("err = %v, want HTTP 500", err)
	}
	if !strings.HasPrefix(err.Error(), "branch runs acme/api: ") {
		t.Errorf("err = %q", err)
	}
}

const notificationsBody = `[
  {
    "id": "1",
    "reason": "review_requested",
    "unread": true,
    "updated_at": "2026-11-16T10:00:00Z",
    "subject": {"title": "Add retry", "type": "PullRequest", "url": "https://api.github.com/repos/acme/api/pulls/42"},
    "repository": {"full_name": "acme/api"}
  },
  {
    "id": "2",
    "reason": "ci_activity",
    "unread": false,
    "updated_at": "2026-11-15T09:30:00Z",
    "subject": {"title": "CI failed", "type": "CheckSuite", "url": ""},
    "repository": {"full_name": "dave/tools"}
  }
]`

func TestNotificationsChanged(t *testing.T) {
	c, ft := newRESTTestClient(t, func(*http.Request) restReply {
		return restReply{
			status: http.StatusOK,
			header: http.Header{
				"Last-Modified":   []string{"Mon, 16 Nov 2026 10:00:00 GMT"},
				"X-Poll-Interval": []string{"120"},
			},
			body: notificationsBody,
		}
	})

	res, err := c.Notifications(context.Background(), "")
	if err != nil {
		t.Fatalf("Notifications: %v", err)
	}
	req := ft.requests()[0]
	if req.Method != http.MethodGet || req.URL.Path != "/notifications" || req.URL.Query().Get("per_page") != "50" {
		t.Errorf("request = %s %s", req.Method, req.URL)
	}
	if h := req.Header.Get("If-Modified-Since"); h != "" {
		t.Errorf("If-Modified-Since = %q, want none on the first request", h)
	}

	want := NotificationsResult{
		Changed:      true,
		LastModified: "Mon, 16 Nov 2026 10:00:00 GMT",
		PollInterval: 120 * time.Second,
		Threads: []Notification{
			{ID: "1", Reason: "review_requested", Unread: true, UpdatedAt: time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC),
				Title: "Add retry", Type: "PullRequest", URL: "https://api.github.com/repos/acme/api/pulls/42",
				Repo: model.Repo{Owner: "acme", Name: "api"}},
			{ID: "2", Reason: "ci_activity", UpdatedAt: time.Date(2026, 11, 15, 9, 30, 0, 0, time.UTC),
				Title: "CI failed", Type: "CheckSuite", Repo: model.Repo{Owner: "dave", Name: "tools"}},
		},
	}
	if !reflect.DeepEqual(res, want) {
		t.Errorf("result = %+v, want %+v", res, want)
	}
}

func TestNotificationsNotModified(t *testing.T) {
	const since = "Mon, 16 Nov 2026 10:00:00 GMT"
	c, ft := newRESTTestClient(t, func(*http.Request) restReply {
		return restReply{status: http.StatusNotModified, header: http.Header{"X-Poll-Interval": []string{"90"}}}
	})

	res, err := c.Notifications(context.Background(), since)
	if err != nil {
		t.Fatalf("Notifications: %v", err)
	}
	want := NotificationsResult{LastModified: since, PollInterval: 90 * time.Second}
	if !reflect.DeepEqual(res, want) {
		t.Errorf("result = %+v, want %+v", res, want)
	}
	if h := ft.requests()[0].Header.Get("If-Modified-Since"); h != since {
		t.Errorf("If-Modified-Since = %q, want %q", h, since)
	}
}

func TestNotificationsDefaultPollInterval(t *testing.T) {
	c, _ := newRESTTestClient(t, func(*http.Request) restReply {
		return restReply{status: http.StatusOK, header: http.Header{"X-Poll-Interval": []string{"bad"}}, body: "[]"}
	})
	res, err := c.Notifications(context.Background(), "")
	if err != nil {
		t.Fatalf("Notifications: %v", err)
	}
	if !res.Changed || res.PollInterval != DefaultPollInterval || res.Threads != nil {
		t.Errorf("result = %+v", res)
	}
}

func TestNotificationsHTTPError(t *testing.T) {
	c, _ := newRESTTestClient(t, func(*http.Request) restReply {
		return restReply{status: http.StatusUnauthorized, body: `{"message": "Bad credentials"}`}
	})
	_, err := c.Notifications(context.Background(), "Mon, 16 Nov 2026 10:00:00 GMT")
	var httpErr *api.HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusUnauthorized {
		t.Errorf("err = %v, want HTTP 401", err)
	}
}

func TestHeaderTransportOnlyForThatRequest(t *testing.T) {
	c, ft := newRESTTestClient(t, func(*http.Request) restReply {
		return restReply{status: http.StatusOK, body: "[]"}
	})
	if _, err := c.Notifications(context.Background(), "Mon, 16 Nov 2026 10:00:00 GMT"); err != nil {
		t.Fatalf("Notifications: %v", err)
	}
	if _, err := c.Notifications(context.Background(), ""); err != nil {
		t.Fatalf("Notifications: %v", err)
	}
	reqs := ft.requests()
	if reqs[0].Header.Get("If-Modified-Since") == "" || reqs[1].Header.Get("If-Modified-Since") != "" {
		t.Errorf("If-Modified-Since = %q, %q", reqs[0].Header.Get("If-Modified-Since"), reqs[1].Header.Get("If-Modified-Since"))
	}
	if reqs[0].Header.Get("Authorization") == "" {
		t.Error("Authorization header missing")
	}
}

func TestConditionalGets(t *testing.T) {
	repo := model.Repo{Owner: "acme", Name: "api"}
	sha := strings.Repeat("a", 40)
	tests := []struct {
		name    string
		fixture string
		path    string
		call    func(c *Client, etag string) (bool, string, error)
	}{
		{"pull", "pull.json", "/repos/acme/api/pulls/101", func(c *Client, etag string) (bool, string, error) {
			return c.PullETag(context.Background(), repo, 101, etag)
		}},
		{"check runs", "check_runs.json", "/repos/acme/api/commits/" + sha + "/check-runs", func(c *Client, etag string) (bool, string, error) {
			return c.CheckRunsETag(context.Background(), repo, sha, etag)
		}},
		{"status", "commit_status.json", "/repos/acme/api/commits/" + sha + "/status", func(c *Client, etag string) (bool, string, error) {
			return c.StatusETag(context.Background(), repo, sha, etag)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, ft := newRESTTestClient(t, func(r *http.Request) restReply {
				if r.Header.Get("If-None-Match") == `"e1"` {
					return restReply{status: http.StatusNotModified, header: http.Header{"Etag": []string{`"e1"`}}}
				}
				rep := restFixture(t, tt.fixture)
				rep.header = http.Header{"Etag": []string{`"e1"`}}
				return rep
			})

			changed, etag, err := tt.call(c, "")
			if err != nil || !changed || etag != `"e1"` {
				t.Fatalf("first call = %v %q %v, want changed with ETag \"e1\"", changed, etag, err)
			}
			changed, etag, err = tt.call(c, `"e1"`)
			if err != nil || changed || etag != `"e1"` {
				t.Fatalf("304 call = %v %q %v, want not changed with the same ETag", changed, etag, err)
			}
			reqs := ft.requests()
			if len(reqs) != 2 {
				t.Fatalf("requests = %d, want 2", len(reqs))
			}
			for _, r := range reqs {
				if r.Method != http.MethodGet || r.URL.Path != tt.path {
					t.Errorf("request = %s %s, want GET %s", r.Method, r.URL, tt.path)
				}
			}
			if h := reqs[0].Header.Get("If-None-Match"); h != "" {
				t.Errorf("If-None-Match = %q, want none without an ETag", h)
			}
			if h := reqs[1].Header.Get("If-None-Match"); h != `"e1"` {
				t.Errorf("If-None-Match = %q, want \"e1\"", h)
			}
		})
	}
}

func TestConditionalGetNewETag(t *testing.T) {
	c, _ := newRESTTestClient(t, func(*http.Request) restReply {
		rep := restFixture(t, "pull.json")
		rep.header = http.Header{"Etag": []string{`W/"e2"`}}
		return rep
	})
	changed, etag, err := c.PullETag(context.Background(), model.Repo{Owner: "acme", Name: "api"}, 101, `"e1"`)
	if err != nil || !changed || etag != `W/"e2"` {
		t.Errorf("result = %v %q %v, want changed with ETag W/\"e2\"", changed, etag, err)
	}
}

func TestConditionalGetErrors(t *testing.T) {
	tests := []struct {
		status    int
		secondary bool
	}{
		{http.StatusForbidden, true},
		{http.StatusTooManyRequests, true},
		{http.StatusNotFound, false},
		{http.StatusInternalServerError, false},
	}
	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.status), func(t *testing.T) {
			c, _ := newRESTTestClient(t, func(*http.Request) restReply {
				return restReply{status: tt.status, body: `{"message": "error"}`}
			})
			changed, etag, err := c.StatusETag(context.Background(), model.Repo{Owner: "acme", Name: "api"}, "abc", `"e1"`)
			if err == nil || changed || etag != `"e1"` {
				t.Fatalf("result = %v %q %v, want an error", changed, etag, err)
			}
			if got := errors.Is(err, ErrSecondaryLimit); got != tt.secondary {
				t.Errorf("errors.Is(err, ErrSecondaryLimit) = %v, want %v (err %v)", got, tt.secondary, err)
			}
			var httpErr *api.HTTPError
			if !errors.As(err, &httpErr) || httpErr.StatusCode != tt.status {
				t.Errorf("err = %v, want HTTP %d", err, tt.status)
			}
		})
	}
}

type changesHandler http.HandlerFunc

func (h changesHandler) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	w.Header().Set("Content-Type", "application/json")
	h(w, r)
	resp := w.Result()
	resp.Request = r
	return resp, nil
}

func TestOverviewChangesPagination(t *testing.T) {
	first := fixture(t, "pr_files.json").body
	fail := false
	handler := changesHandler(func(w http.ResponseWriter, r *http.Request) {
		write := func(body string) {
			t.Helper()
			if _, err := io.WriteString(w, body); err != nil {
				t.Fatal(err)
			}
		}
		if r.Method == "POST" {
			write(`{"data":{"repository":{"pullRequest":{"number":42,"changedFiles":4,"additions":9,"deletions":2}}}}`)
			return
		}
		if r.URL.Path != "/repos/acme/api/pulls/42/files" || r.URL.Query().Get("per_page") != "100" {
			t.Fatalf("request %v", r.URL)
		}
		switch r.URL.Query().Get("page") {
		case "1":
			w.Header().Set("Link", `<https://api.github.com/repos/acme/api/pulls/42/files?page=2>; rel="next", <https://api.github.com/repos/acme/api/pulls/42/files?page=2>; rel="last"`)
			write(first)
		case "2":
			if fail {
				w.WriteHeader(500)
				return
			}
			write(`[{"filename":"missing","additions":3}]`)
		default:
			t.Fatalf("unexpected page %v", r.URL)
		}
	})
	c, err := New(api.ClientOptions{Host: "github.com", AuthToken: "test", Transport: handler})
	if err != nil {
		t.Fatal(err)
	}
	pr, err := c.PRDetail(t.Context(), "acme", "api", 42)
	if err != nil || pr.ChangeTotals == nil || *pr.ChangeTotals.ChangedFiles != 4 || *pr.ChangeTotals.Additions != 9 || *pr.ChangeTotals.Deletions != 2 {
		t.Fatalf("totals %v err %v", pr.ChangeTotals, err)
	}
	repo := model.Repo{Owner: "acme", Name: "api"}
	files, err := c.PRFiles(t.Context(), repo, 42)
	if err != nil || len(files) != 3 || files[0].PreviousFilename != "old.go" || files[0].Patch == "" || !files[1].Binary || *files[1].Additions != 0 || files[2].Binary || files[2].Deletions != nil || *files[2].Additions != 3 {
		t.Fatalf("files %+v err %v", files, err)
	}
	fail = true
	files, err = c.PRFiles(t.Context(), repo, 42)
	if err == nil || len(files) != 2 {
		t.Fatalf("partial files %+v err %v", files, err)
	}
}
