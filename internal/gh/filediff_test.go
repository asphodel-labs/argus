package gh

import (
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
				ref := r.URL.Query().Get("ref")
				seen <- ref
				name := "dir/a?.txt"
				if ref == "fork" && tc.previous != "" {
					name = tc.previous
				}
				if r.URL.Path != "/repos/acme/api/contents/"+name || !strings.Contains(r.Header.Get("Accept"), "raw") {
					t.Errorf("unexpected request %s", r.URL)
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
