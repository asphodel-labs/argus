// Package launch starts a review session for a PR in a new agterm session.
package launch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/asphodel-labs/argus/internal/execx"
	"github.com/asphodel-labs/argus/internal/model"
	"github.com/asphodel-labs/argus/internal/review"
)

// Workspace is the agterm workspace that holds the Claude sessions.
const Workspace = "reviews"

// DefaultShell is the login shell when SHELL is empty.
const DefaultShell = "/bin/zsh"

// ErrNoAgterm is the error of a launch outside agterm.
var ErrNoAgterm = errors.New("the Claude launch requires agterm")

// ErrSessionOpen is the error of a launch for a PR whose worktree is the
// work directory of an open agterm session.
var ErrSessionOpen = errors.New("a session for the PR is open already")

// Claude starts a review agent through the user's login shell
// in the PR worktree in a new agterm session.
type Claude struct {
	// Worktrees prepares the PR worktree.
	Worktrees *review.Worktrees
	// Runner runs agtermctl.
	Runner execx.Runner
	// SessionID is AGTERM_SESSION_ID. Empty means that argus does not run
	// in agterm.
	SessionID string
	// Agtermctl is the agtermctl command. It is "agtermctl" when empty.
	Agtermctl string
	// Agent selects claude (the default), pi or codex.
	Agent string
	// Bin overrides the executable path for Agent.
	Bin string
	// Getenv reads an environment variable. It is os.Getenv when nil.
	Getenv func(key string) string
	// Mode is the review mode, for example "interactive". Empty means
	// that /pr asks for the mode.
	Mode string
	// SlashPrompt sends /pr to Pi and Codex for the TUI :review command.
	SlashPrompt bool
	// Background is true for a launch from a process outside agterm, for
	// example `argus pr`. The launch then does not need SessionID, and the
	// new session does not take the focus.
	Background bool
}

// Shell returns the login shell of the user: SHELL, or DefaultShell when
// SHELL is empty.
func (c *Claude) Shell() string {
	getenv := c.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	if sh := getenv("SHELL"); sh != "" {
		return sh
	}
	return DefaultShell
}

// InnerCommand quotes each argument for fish and POSIX shells.
//
// Claude uses these settings because the PR author controls the worktree.
// --setting-sources user skips the project and local settings of the worktree.
// --strict-mcp-config without --mcp-config starts no MCP server, so the
// .mcp.json of the PR does not apply. The CLAUDE.md and the
// .claude/commands of the PR still reach claude.
func (c *Claude) InnerCommand(pr model.PR) string {
	agent := c.Agent
	if agent == "" {
		agent = "claude"
	}
	bin := c.Bin
	if bin == "" {
		bin = agent
	}
	words := []string{bin}
	var prompt string
	if agent == "claude" {
		words = append(words, "--setting-sources", "user", "--strict-mcp-config")
	}
	if !c.SlashPrompt && (agent == "pi" || agent == "codex") {
		prompt = "Review the pull request at " + pr.URL
		if c.Mode != "" {
			prompt += " using review mode " + c.Mode
		}
	} else {
		prompt = "/pr " + pr.URL
		if c.Mode != "" {
			prompt += " " + c.Mode
		}
	}
	words = append(words, prompt)
	for i, w := range words {
		words[i] = execx.ShellQuote(w)
	}
	return strings.Join(words, " ")
}

// ClaudeCommand returns the --command value: `<shell> -lc '<inner>'`.
// agterm splits the value into arguments with no shell and respects the
// quotes. The new session has the PATH of the agterm app, so the login
// shell gives the agent the full PATH of the user (gh, git, Homebrew).
func (c *Claude) ClaudeCommand(pr model.PR) string {
	return execx.ShellQuote(c.Shell()) + " -lc " + execx.ShellQuote(c.InnerCommand(pr))
}

// Command returns the agtermctl command and its arguments that make the
// review session for the PR in the worktree.
func (c *Claude) Command(pr model.PR, wt review.Worktree) (name string, args []string) {
	name = c.Agtermctl
	if name == "" {
		name = "agtermctl"
	}
	args = []string{"session", "new", "--workspace-name", Workspace, "--create-workspace"}
	if c.Background {
		args = append(args, "--no-select")
	}
	return name, append(args,
		"--cwd", wt.Dir,
		"--name", pr.Repo.Name+"#"+strconv.Itoa(pr.Number),
		"--command", c.ClaudeCommand(pr))
}

// Launch sets up the PR worktree and starts the agent in a new agterm
// session. pr must be a PR detail with the head SHA and the base branch.
// Launch returns the worktree, so that the caller can show Worktree.Dirty
// and Worktree.ExcludeErr. Launch returns ErrNoAgterm outside agterm, a
// *review.MissingClone error if the repository has no clone, and
// ErrSessionOpen if an agterm session works in the worktree already.
func (c *Claude) Launch(ctx context.Context, pr model.PR) (review.Worktree, error) {
	if c.SessionID == "" && !c.Background {
		return review.Worktree{}, ErrNoAgterm
	}
	dir, err := c.Worktrees.Dir(pr)
	if err != nil {
		return review.Worktree{}, err
	}
	// Check before the fetch, so that the worktree does not move under
	// the open review.
	open, err := c.SessionOpen(ctx, dir)
	if err != nil {
		return review.Worktree{}, err
	}
	if open {
		return review.Worktree{}, ErrSessionOpen
	}
	wt, err := c.Worktrees.Setup(ctx, pr)
	if err != nil {
		return review.Worktree{}, err
	}
	// A failed trust only makes mise ask for the trust in the session.
	_ = c.Worktrees.TrustMise(ctx, wt, pr)
	name, args := c.Command(pr, wt)
	_, stderr, code, err := c.Runner.Run(ctx, name, args...)
	if err != nil {
		return wt, fmt.Errorf("run %s: %w", name, err)
	}
	if code != 0 {
		if msg := strings.TrimSpace(stderr); msg != "" {
			return wt, fmt.Errorf("%s session new exited with code %d: %s", name, code, msg)
		}
		return wt, fmt.Errorf("%s session new exited with code %d", name, code)
	}
	return wt, nil
}

// SessionOpen reports whether a session or a split pane of an open agterm
// window has its work directory in the PR worktree dir. It returns false
// if agtermctl is not installed. agterm can give the path with or
// without the symbolic links resolved, so SessionOpen checks both forms.
func (c *Claude) SessionOpen(ctx context.Context, dir string) (bool, error) {
	dirs := []string{dir}
	// dir can be missing. Its clone exists.
	clone := filepath.Dir(filepath.Dir(dir))
	if real, err := filepath.EvalSymlinks(clone); err == nil {
		if rel, err := filepath.Rel(clone, dir); err == nil && filepath.Join(real, rel) != dir {
			dirs = append(dirs, filepath.Join(real, rel))
		}
	}
	var windows struct {
		Result struct {
			Windows []struct {
				ID   string `json:"id"`
				Open bool   `json:"open"`
			} `json:"windows"`
		} `json:"result"`
	}
	if err := c.agtermJSON(ctx, &windows, "window", "list", "--json"); err != nil {
		// Without agtermctl, no agterm session can be open.
		if errors.Is(err, exec.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	for _, w := range windows.Result.Windows {
		if !w.Open {
			continue
		}
		var tree any
		if err := c.agtermJSON(ctx, &tree, "tree", "--json", "--window", w.ID); err != nil {
			return false, err
		}
		if hasCwd(tree, dirs) {
			return true, nil
		}
	}
	return false, nil
}

// hasCwd reports whether an object in v that has a "cwd" key has a "cwd"
// or "splitCwd" value in one of dirs or under one of dirs.
func hasCwd(v any, dirs []string) bool {
	switch v := v.(type) {
	case map[string]any:
		if _, ok := v["cwd"]; ok {
			for _, key := range []string{"cwd", "splitCwd"} {
				s, _ := v[key].(string)
				for _, d := range dirs {
					if s != "" && (s == d || strings.HasPrefix(s, d+"/")) {
						return true
					}
				}
			}
		}
		for _, c := range v {
			if hasCwd(c, dirs) {
				return true
			}
		}
	case []any:
		for _, c := range v {
			if hasCwd(c, dirs) {
				return true
			}
		}
	}
	return false
}

// agtermJSON runs agtermctl with args and decodes its stdout into out.
func (c *Claude) agtermJSON(ctx context.Context, out any, args ...string) error {
	name := c.Agtermctl
	if name == "" {
		name = "agtermctl"
	}
	cmd := name + " " + strings.Join(args, " ")
	stdout, stderr, code, err := c.Runner.Run(ctx, name, args...)
	if err != nil {
		return fmt.Errorf("run %s: %w", cmd, err)
	}
	if code != 0 {
		return fmt.Errorf("%s exited with code %d: %s", cmd, code, strings.TrimSpace(stderr))
	}
	if err := json.Unmarshal([]byte(stdout), out); err != nil {
		return fmt.Errorf("read the output of %s: %w", cmd, err)
	}
	return nil
}
