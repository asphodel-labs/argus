package review

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSetupRemote(t *testing.T) {
	tests := []struct {
		name string
		urls string
		code int
		want string
	}{
		{"no remote", "", 1, "origin"},
		{"origin only", "remote.origin.url git@github.com:acme/api.git\n", 0, "origin"},
		{"fork", "remote.origin.url git@github.com:me/api.git\nremote.upstream.url https://github.com/Acme/API\n", 0, "upstream"},
		{"origin wins", "remote.base.url git@github.com:acme/api\nremote.origin.url ssh://git@github.com/acme/api.git\n", 0, "origin"},
		{"host alias", "remote.origin.url work:acme/api.git\n", 0, "origin"},
		{"other repo", "remote.up.url git@github.com:acme/api-v2.git\n", 0, "origin"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, r, clone, _ := setupEnv(t)
			r.set(remoteCall(clone), reply{stdout: tt.urls, code: tt.code})
			wt, err := w.Setup(context.Background(), reviewPR())
			if err != nil {
				t.Fatal(err)
			}
			if wt.Remote != tt.want {
				t.Fatalf("remote = %q, want %q", wt.Remote, tt.want)
			}
			fetch := "git -c core.hooksPath=/dev/null -c core.fsmonitor=false -C " + clone + " fetch " + tt.want +
				" refs/pull/7/head +refs/heads/main:refs/remotes/" + tt.want + "/main"
			if r.calls[1] != fetch {
				t.Fatalf("fetch = %q, want %q", r.calls[1], fetch)
			}
		})
	}

	w, r, clone, _ := setupEnv(t)
	r.set(remoteCall(clone), reply{code: 128})
	if _, err := w.Setup(context.Background(), reviewPR()); err == nil {
		t.Fatal("no error for a failed git config")
	}
}

func TestTrustMise(t *testing.T) {
	root := t.TempDir()
	clone := mkdir(t, filepath.Join(root, "api"))
	wtDir := mkdir(t, filepath.Join(clone, ".worktrees", "argus-pr-7"))
	write := func(path, data string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(clone, "mise.toml"), "same")
	write(filepath.Join(wtDir, "mise.toml"), "same")
	write(filepath.Join(clone, "web", ".tool-versions"), "old")
	write(filepath.Join(wtDir, "web", ".tool-versions"), "new")
	write(filepath.Join(wtDir, "new.mise.toml"), "only in the worktree")

	r := &fakeRunner{}
	lsFiles := "git -c core.hooksPath=/dev/null -c core.fsmonitor=false -C " + wtDir + " ls-files -z -- *mise.toml *mise.*.toml *.tool-versions"
	r.set(lsFiles, reply{stdout: "mise.toml\x00web/.tool-versions\x00new.mise.toml\x00"})
	w := &Worktrees{Runner: r}
	if err := w.TrustMise(context.Background(), Worktree{Clone: clone, Dir: wtDir}); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, r.calls,
		lsFiles,
		"mise trust --quiet "+filepath.Join(wtDir, "mise.toml"),
		"mise trust --untrust --quiet "+filepath.Join(wtDir, "web", ".tool-versions"),
		"mise trust --untrust --quiet "+filepath.Join(wtDir, "new.mise.toml"),
	)

	// No mise: TrustMise stops after the first mise call with no error.
	r = &fakeRunner{}
	r.set(lsFiles, reply{stdout: "mise.toml\x00web/.tool-versions\x00"})
	r.set("mise trust --quiet "+filepath.Join(wtDir, "mise.toml"), reply{code: -1, err: errors.New("not found")})
	w = &Worktrees{Runner: r}
	if err := w.TrustMise(context.Background(), Worktree{Clone: clone, Dir: wtDir}); err != nil {
		t.Fatal(err)
	}
	if len(r.calls) != 2 {
		t.Fatalf("calls = %q, want ls-files and one mise call", r.calls)
	}
}
