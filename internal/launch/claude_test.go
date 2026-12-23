package launch

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/asphodel-labs/argus/internal/model"
	"github.com/asphodel-labs/argus/internal/review"
)

// reply is the result of one fake command.
type reply struct {
	stdout string
	stderr string
	code   int
	err    error
}

// fakeRunner records each command as its argument list. It returns the
// reply for the full command line, else the reply for the command name,
// else an empty success.
type fakeRunner struct {
	calls   [][]string
	replies map[string]reply
}

func (f *fakeRunner) Run(_ context.Context, name string, args ...string) (string, string, int, error) {
	call := append([]string{name}, args...)
	f.calls = append(f.calls, call)
	r, ok := f.replies[strings.Join(call, " ")]
	if !ok {
		r = f.replies[name]
	}
	return r.stdout, r.stderr, r.code, r.err
}

// windowList is the agtermctl call that lists the windows.
const windowList = "agtermctl window list --json"

// git is the start of a git call of the worktree code.
const git = "git -c core.hooksPath=/dev/null -c core.fsmonitor=false -C "

func testPR() model.PR {
	return model.PR{
		Repo:    model.Repo{Owner: "acme", Name: "api"},
		Number:  7,
		URL:     "https://github.com/acme/api/pull/7",
		HeadSHA: "abc123",
		BaseRef: "main",
	}
}

// env returns a Getenv that reads vars.
func env(vars map[string]string) func(string) string {
	return func(key string) string { return vars[key] }
}

// fishEnv is a Getenv with the SHELL of the user.
var fishEnv = env(map[string]string{"SHELL": "/opt/homebrew/bin/fish"})

// setup returns a Claude with a clone under a temporary repo root. One
// fake runner runs git and agtermctl.
func setup(t *testing.T) (c *Claude, r *fakeRunner, clone string) {
	t.Helper()
	root := t.TempDir()
	clone = filepath.Join(root, "acme", "api")
	if err := os.MkdirAll(filepath.Join(clone, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	r = &fakeRunner{replies: map[string]reply{windowList: {stdout: `{"result":{"windows":[]}}`}}}
	return &Claude{
		Worktrees: &review.Worktrees{Runner: r, RepoRoot: root},
		Runner:    r,
		SessionID: "s1",
		Bin:       "/opt/homebrew/bin/claude",
		Getenv:    fishEnv,
	}, r, clone
}

// fishCommand is the --command value for the default test PR with the fish
// login shell and the Homebrew claude.
const fishCommand = `'/opt/homebrew/bin/fish' -lc ''\''/opt/homebrew/bin/claude'\'' '\''--setting-sources'\'' '\''user'\'' '\''--strict-mcp-config'\'' '\''/pr https://github.com/acme/api/pull/7'\'''`

func TestCommand(t *testing.T) {
	c := &Claude{Getenv: env(nil)}
	name, args := c.Command(testPR(), review.Worktree{Dir: "/src/acme/api/.worktrees/argus-pr-7"})
	if name != "agtermctl" {
		t.Errorf("name = %q", name)
	}
	want := []string{"session", "new", "--workspace-name", "reviews", "--create-workspace",
		"--cwd", "/src/acme/api/.worktrees/argus-pr-7", "--name", "api#7",
		"--command", `'/bin/zsh' -lc ''\''claude'\'' '\''--setting-sources'\'' '\''user'\'' '\''--strict-mcp-config'\'' '\''/pr https://github.com/acme/api/pull/7'\'''`}
	if !slices.Equal(args, want) {
		t.Errorf("empty SHELL args:\n got %q\nwant %q", args, want)
	}

	c = &Claude{Agtermctl: "/bin/agtermctl", Bin: "/opt/homebrew/bin/claude", Getenv: fishEnv}
	name, args = c.Command(testPR(), review.Worktree{Dir: "/w"})
	if name != "/bin/agtermctl" {
		t.Errorf("name = %q", name)
	}
	want = []string{"session", "new", "--workspace-name", "reviews", "--create-workspace",
		"--cwd", "/w", "--name", "api#7", "--command", fishCommand}
	if !slices.Equal(args, want) {
		t.Errorf("fish args:\n got %q\nwant %q", args, want)
	}
}

func TestShell(t *testing.T) {
	if got := (&Claude{Getenv: fishEnv}).Shell(); got != "/opt/homebrew/bin/fish" {
		t.Errorf("Shell = %q", got)
	}
	if got := (&Claude{Getenv: env(nil)}).Shell(); got != DefaultShell {
		t.Errorf("Shell with empty SHELL = %q, want %q", got, DefaultShell)
	}
}

// argsScript is a program that prints each argument on its own line.
const argsScript = "#!/bin/sh\nfor a; do printf '%s\\n' \"$a\"; done\n"

// TestClaudeCommandQuoting checks the quoting with a real sh. The claude
// path has a space and a single quote, and the URL has shell characters.
func TestClaudeCommandQuoting(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	dir := filepath.Join(t.TempDir(), "My Tools")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "it's claude")
	if err := os.WriteFile(bin, []byte(argsScript), 0o755); err != nil {
		t.Fatal(err)
	}
	pr := testPR()
	pr.URL = "https://github.com/acme/api/pull/7?x=$HOME&y=`id`'z"
	c := &Claude{Bin: bin, Getenv: fishEnv}
	inner := c.InnerCommand(pr)

	// sh -c runs the inner command as the login shell does: the claude
	// binary gets the prompt as one argument.
	out, err := exec.Command(sh, "-c", inner).Output()
	if err != nil {
		t.Fatalf("sh -c %q: %v", inner, err)
	}
	if want := "--setting-sources\nuser\n--strict-mcp-config\n/pr " + pr.URL + "\n"; string(out) != want {
		t.Errorf("sh -c inner:\n got %q\nwant %q", out, want)
	}

	// fish reads the inner command the same way. The test skips fish if it
	// is not installed.
	if fish, err := exec.LookPath("fish"); err == nil {
		out, err := exec.Command(fish, "--no-config", "-c", inner).Output()
		if err != nil {
			t.Fatalf("fish -c %q: %v", inner, err)
		}
		if want := "--setting-sources\nuser\n--strict-mcp-config\n/pr " + pr.URL + "\n"; string(out) != want {
			t.Errorf("fish -c inner:\n got %q\nwant %q", out, want)
		}
	}

	// The --command value splits into the shell, -lc, and the inner
	// command.
	out, err = exec.Command(sh, "-c", `for a in `+c.ClaudeCommand(pr)+`; do printf '%s\n' "$a"; done`).Output()
	if err != nil {
		t.Fatal(err)
	}
	if want := "/opt/homebrew/bin/fish\n-lc\n" + inner + "\n"; string(out) != want {
		t.Errorf("command split:\n got %q\nwant %q", out, want)
	}
}

func TestLaunch(t *testing.T) {
	c, r, clone := setup(t)
	r.replies[git+clone+" rev-parse --git-path info/exclude"] = reply{stdout: ".git/info/exclude\n"}
	wt, err := c.Launch(context.Background(), testPR())
	if err != nil {
		t.Fatal(err)
	}
	wtDir := filepath.Join(clone, ".worktrees", "argus-pr-7")
	if wt.Dir != wtDir || wt.ExcludeErr != nil {
		t.Errorf("worktree = %+v", wt)
	}
	var got []string
	for _, call := range r.calls[:len(r.calls)-1] {
		got = append(got, strings.Join(call, " "))
	}
	wantCalls := []string{
		windowList,
		git + clone + ` config --get-regexp ^remote\..*\.url$`,
		"gh auth token --hostname github.com",
		git + clone + " -c credential.helper= -c credential.helper=!gh auth git-credential fetch https://github.com/acme/api.git refs/pull/7/head +refs/heads/main:refs/remotes/origin/main",
		git + clone + " rev-parse --git-path info/exclude",
		git + clone + " worktree add --detach " + wtDir + " abc123",
		git + wtDir + " ls-files -z -- *mise.toml *mise.*.toml *.tool-versions",
	}
	if !slices.Equal(got, wantCalls) {
		t.Fatalf("calls:\n got %q\nwant %q", got, wantCalls)
	}
	want := []string{"agtermctl", "session", "new", "--workspace-name", "reviews", "--create-workspace",
		"--cwd", wtDir, "--name", "api#7", "--command", fishCommand}
	if last := r.calls[len(r.calls)-1]; !slices.Equal(last, want) {
		t.Errorf("launch:\n got %q\nwant %q", last, want)
	}
}

func TestLaunchRequiresAgterm(t *testing.T) {
	c, r, _ := setup(t)
	c.SessionID = ""
	if _, err := c.Launch(context.Background(), testPR()); !errors.Is(err, ErrNoAgterm) {
		t.Fatalf("err = %v, want ErrNoAgterm", err)
	}
	if len(r.calls) != 0 {
		t.Errorf("calls = %q, want none", r.calls)
	}
}

func TestLaunchMissingClone(t *testing.T) {
	c, r, _ := setup(t)
	pr := testPR()
	pr.Repo.Name = "web"
	var missing *review.MissingClone
	if _, err := c.Launch(context.Background(), pr); !errors.As(err, &missing) {
		t.Fatalf("err = %v, want *review.MissingClone", err)
	}
	if missing.Repo != "acme/web" {
		t.Errorf("missing = %+v", missing)
	}
	if len(r.calls) != 0 {
		t.Errorf("calls = %q, want none", r.calls)
	}
}

func TestLaunchErrors(t *testing.T) {
	tests := []struct {
		name  string
		reply map[string]reply
		want  string
	}{
		{"setup fails", map[string]reply{"git": {code: 128}}, "exited with code 128"},
		{"window list fails", map[string]reply{windowList: {code: 1, stderr: "no socket"}}, "agtermctl window list --json exited with code 1: no socket"},
		{"window list bad JSON", map[string]reply{windowList: {stdout: "{"}}, "read the output of agtermctl window list --json"},
		{"agtermctl cannot start", map[string]reply{"agtermctl": {code: -1, err: errors.New("not found")}}, "run agtermctl: not found"},
		{"agtermctl exit with stderr", map[string]reply{"agtermctl": {code: 1, stderr: "no socket\n"}}, "agtermctl session new exited with code 1: no socket"},
		{"agtermctl exit", map[string]reply{"agtermctl": {code: 2}}, "agtermctl session new exited with code 2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, r, _ := setup(t)
			for k, v := range tt.reply {
				r.replies[k] = v
			}
			_, err := c.Launch(context.Background(), testPR())
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestLaunchSessionOpen(t *testing.T) {
	windows := `{"result":{"windows":[{"id":"W1","open":true},{"id":"W2","open":false}]}}`
	tree := func(cwd, split string) string {
		return `{"result":{"tree":{"workspaces":[{"sessions":[{"cwd":"/x"},{"cwd":"` + cwd + `","splitCwd":"` + split + `"}]}]}}}`
	}
	tests := []struct {
		name string
		// tree builds the tree JSON of window W1 from the worktree
		// directory and its form with the symbolic links resolved.
		tree func(wtDir, real string) string
		open bool
	}{
		{"cwd", func(wtDir, _ string) string { return tree(wtDir, "") }, true},
		{"cwd below", func(wtDir, _ string) string { return tree(wtDir+"/web", "") }, true},
		{"split", func(wtDir, _ string) string { return tree("/y", wtDir) }, true},
		{"resolved path", func(_, real string) string { return tree(real, "") }, true},
		{"other PR", func(wtDir, _ string) string { return tree(wtDir+"0", "") }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, r, clone := setup(t)
			// The clone path goes through a symbolic link.
			link := filepath.Join(t.TempDir(), "link")
			if err := os.Symlink(clone, link); err != nil {
				t.Fatal(err)
			}
			c.Worktrees.Repos = map[string]string{"acme/api": link}
			wtDir := filepath.Join(link, ".worktrees", "argus-pr-7")
			real, err := filepath.EvalSymlinks(clone)
			if err != nil {
				t.Fatal(err)
			}
			r.replies[windowList] = reply{stdout: windows}
			r.replies["agtermctl tree --json --window W1"] = reply{stdout: tt.tree(wtDir, filepath.Join(real, ".worktrees", "argus-pr-7"))}
			_, err = c.Launch(context.Background(), testPR())
			if tt.open != errors.Is(err, ErrSessionOpen) {
				t.Fatalf("err = %v, want open %v", err, tt.open)
			}
			for _, call := range r.calls {
				if strings.Join(call, " ") == "agtermctl tree --json --window W2" {
					t.Fatal("tree call for the closed window")
				}
				if tt.open && call[0] == "git" {
					t.Fatalf("git call %q for an open session", call)
				}
			}
		})
	}
}

func TestLaunchModeAndBackground(t *testing.T) {
	c, r, _ := setup(t)
	c.SessionID = ""
	c.Background = true
	c.Mode = "interactive"
	wt, err := c.Launch(context.Background(), testPR())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"agtermctl", "session", "new", "--workspace-name", "reviews", "--create-workspace", "--no-select",
		"--cwd", wt.Dir, "--name", "api#7",
		"--command", `'/opt/homebrew/bin/fish' -lc ''\''/opt/homebrew/bin/claude'\'' '\''--setting-sources'\'' '\''user'\'' '\''--strict-mcp-config'\'' '\''/pr https://github.com/acme/api/pull/7 interactive'\'''`}
	if last := r.calls[len(r.calls)-1]; !slices.Equal(last, want) {
		t.Errorf("launch:\n got %q\nwant %q", last, want)
	}
}

func TestSessionOpenWithoutAgtermctl(t *testing.T) {
	c, r, clone := setup(t)
	r.replies[windowList] = reply{code: -1, err: &exec.Error{Name: "agtermctl", Err: exec.ErrNotFound}}
	open, err := c.SessionOpen(context.Background(), filepath.Join(clone, ".worktrees", "argus-pr-7"))
	if open || err != nil {
		t.Fatalf("SessionOpen = %v, %v; want false, nil", open, err)
	}
}

func TestReviewAgentLaunch(t *testing.T) {
	for _, agent := range []string{"claude", "pi", "codex"} {
		for _, mode := range []string{"", "interactive"} {
			t.Run(agent+"/"+mode, func(t *testing.T) {
				c, r, clone := setup(t)
				c.Agent, c.Mode, c.Background, c.SessionID = agent, mode, true, ""
				c.Bin = filepath.Join(t.TempDir(), "reviewer's "+agent)
				if err := os.WriteFile(c.Bin, []byte(argsScript), 0755); err != nil {
					t.Fatal(err)
				}
				pr := testPR()
				wt, err := c.Launch(context.Background(), pr)
				if err != nil {
					t.Fatal(err)
				}
				dir := filepath.Join(clone, ".worktrees", "argus-pr-7")
				want := []string{"agtermctl", "session", "new", "--workspace-name", "reviews", "--create-workspace", "--no-select", "--cwd", dir, "--name", "api#7", "--command", c.ClaudeCommand(pr)}
				if got := r.calls[len(r.calls)-1]; wt.Dir != dir || !slices.Equal(got, want) {
					t.Fatalf("dir %q, launch %q", wt.Dir, got)
				}
				prompt := "Review the pull request at " + pr.URL
				if mode != "" {
					prompt += " using review mode " + mode
				}
				if agent == "claude" {
					prompt = "--setting-sources\nuser\n--strict-mcp-config\n/pr " + pr.URL
					if mode != "" {
						prompt += " " + mode
					}
				}
				out, err := exec.Command("/bin/sh", "-c", c.InnerCommand(pr)).CombinedOutput()
				if err != nil || string(out) != prompt+"\n" {
					t.Fatalf("arguments %q, error %v", out, err)
				}
				r.calls = nil
				r.replies[windowList] = reply{stdout: `{"result":{"windows":[{"id":"W1","open":true}]}}`}
				r.replies["agtermctl tree --json --window W1"] = reply{stdout: `{"result":{"tree":{"cwd":"` + dir + `"}}}`}
				if _, err := c.Launch(context.Background(), pr); !errors.Is(err, ErrSessionOpen) || len(r.calls) != 2 {
					t.Fatalf("duplicate: %v, calls %q", err, r.calls)
				}
			})
		}
	}
}

func TestReviewCommandPrompt(t *testing.T) {
	pr := testPR()
	pr.URL += "?q=it's $(echo unsafe)"
	for _, agent := range []string{"claude", "pi", "codex"} {
		c := Claude{Agent: agent, Bin: filepath.Join(t.TempDir(), "reviewer's "+agent), Mode: "quick"}
		if err := os.WriteFile(c.Bin, []byte(argsScript), 0755); err != nil {
			t.Fatal(err)
		}
		for _, slash := range []bool{true, false} {
			c.SlashPrompt = slash
			want := "/pr " + pr.URL + " quick\n"
			if agent == "claude" {
				want = "--setting-sources\nuser\n--strict-mcp-config\n" + want
			} else if !slash {
				want = "Review the pull request at " + pr.URL + " using review mode quick\n"
			}
			out, err := exec.Command("/bin/sh", "-c", c.InnerCommand(pr)).CombinedOutput()
			if err != nil || string(out) != want {
				t.Fatalf("%s slash=%t: %q, %v, want %q", agent, slash, out, err, want)
			}
		}
	}
}
