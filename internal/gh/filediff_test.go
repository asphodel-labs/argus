package gh

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"

	"github.com/asphodel-labs/argus/internal/model"
)

type fileServer struct{ *httptest.Server }

func (s fileServer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Scheme = "http"
	r.URL.Host = s.Listener.Addr().String()
	return s.Client().Transport.RoundTrip(r)
}

func TestPRFileDiff(t *testing.T) {
	t.Run("detail revisions", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), "baseRefOid") || !strings.Contains(string(body), "headRefOid") {
				t.Error("missing revision fields")
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"data":{"repository":{"pullRequest":{"baseRefOid":"base","headRefOid":"tip"}}}}`)
		}))
		defer srv.Close()
		c, err := New(api.ClientOptions{Host: "github.com", AuthToken: "test", Transport: fileServer{srv}})
		if err != nil {
			t.Fatal(err)
		}
		pr, err := c.PRDetail(t.Context(), "acme", "api", 1)
		if err != nil || pr.BaseSHA != "base" || pr.HeadSHA != "tip" {
			t.Fatal(pr.BaseSHA, pr.HeadSHA, err)
		}
	})
	for _, tc := range []struct {
		name, status, previous, fail, want string
		binary                             bool
	}{
		{"symlink", "modified", "", "", "-first.txt", false},
		{"missing blob", "modified", "", "missing", "load merge base", false},
		{"modified", "modified", "", "", "-before\n+after", false},
		{"rename", "renamed", "old #.txt", "", "-before\n+after", false},
		{"addition", "added", "", "", "+after", false},
		{"deletion", "removed", "", "", "-before", false},
		{"binary", "modified", "", "", "", true},
		{"compare error", "modified", "", "compare", "find merge base", false},
		{"absent SHA", "modified", "", "empty", "missing merge base", false},
		{"old error", "modified", "", "fork", "load merge base", false},
		{"head error", "modified", "", "tip", "load head", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seen := make(chan string, 10)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") == "" {
					t.Error("missing auth")
				}
				if r.URL.Path == "/repos/acme/api/compare/base...tip" {
					seen <- "compare"
					if tc.fail == "compare" {
						http.Error(w, "offline", 500)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					if tc.fail == "empty" {
						fmt.Fprint(w, "{}")
						return
					}
					fmt.Fprint(w, `{"merge_base_commit":{"sha":"fork"}}`)
					return
				}
				if tc.name == "symlink" && strings.Contains(r.URL.Path, "/contents/") {
					// The Contents endpoint follows both links to identical target bytes.
					fmt.Fprintln(w, "same target contents")
					return
				}
				if r.URL.Path == "/graphql" {
					var req struct {
						Query     string
						Variables map[string]string
					}
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						t.Error(err)
						http.Error(w, "bad query", 400)
						return
					}
					ref, name, _ := strings.Cut(req.Variables["expression"], ":")
					wantName := "dir/a?.txt"
					if ref == "fork" && tc.previous != "" {
						wantName = tc.previous
					}
					if name != wantName || req.Variables["owner"] != "acme" || req.Variables["repo"] != "api" || !strings.Contains(req.Query, "... on Blob") {
						t.Errorf("unexpected lookup %+v", req)
					}
					w.Header().Set("Content-Type", "application/json")
					if tc.fail == "missing" {
						fmt.Fprint(w, `{"data":{"repository":{"object":null}}}`)
						return
					}
					fmt.Fprintf(w, `{"data":{"repository":{"object":{"oid":"blob-%s"}}}}`, ref)
					return
				}
				ref, ok := strings.CutPrefix(r.URL.Path, "/repos/acme/api/git/blobs/blob-")
				if !ok || !strings.Contains(r.Header.Get("Accept"), "raw") {
					t.Errorf("unexpected request %s", r.URL)
				}
				seen <- ref
				if tc.name == "symlink" {
					fmt.Fprint(w, map[string]string{"fork": "first.txt", "tip": "second.txt"}[ref])
					return
				}
				if ref == tc.fail {
					http.Error(w, "missing", 404)
					return
				}
				if ref == "fork" {
					fmt.Fprintln(w, "before")
				} else if tc.binary {
					fmt.Fprint(w, "bin\x00")
				} else {
					fmt.Fprintln(w, "after")
				}
			}))
			defer srv.Close()
			c, err := New(api.ClientOptions{Host: "github.com", AuthToken: "test", Transport: fileServer{srv}})
			if err != nil {
				t.Fatal(err)
			}
			pr := model.PR{Repo: model.Repo{Owner: "acme", Name: "api"}, BaseSHA: "base", HeadSHA: "tip"}
			got, binary, err := c.PRFileDiff(t.Context(), pr, model.ChangedFile{Filename: "dir/a?.txt", PreviousFilename: tc.previous, Status: tc.status})
			if tc.fail != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatal(got, err)
				}
				return
			}
			if err != nil || binary != tc.binary || !strings.Contains(got, tc.want) || !binary && !strings.HasPrefix(got, "@@") {
				t.Fatal(got, binary, err)
			}
			if tc.name == "symlink" && !strings.Contains(got, "+second.txt") {
				t.Fatal(got)
			}
			close(seen)
			var calls []string
			for call := range seen {
				calls = append(calls, call)
			}
			want := "compare fork tip"
			if tc.status == "added" {
				want = "tip"
			} else if tc.status == "removed" {
				want = "compare fork"
			}
			if strings.Join(calls, " ") != want {
				t.Fatal(calls)
			}
		})
	}
}
