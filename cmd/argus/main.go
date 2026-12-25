// Command argus is a terminal UI for GitHub pull requests.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"

	tea "charm.land/bubbletea/v2"
	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/cli/go-gh/v2/pkg/auth"

	"github.com/asphodel-labs/argus/internal/commands"
	"github.com/asphodel-labs/argus/internal/config"
	"github.com/asphodel-labs/argus/internal/execx"
	"github.com/asphodel-labs/argus/internal/gh"
	"github.com/asphodel-labs/argus/internal/keymap"
	"github.com/asphodel-labs/argus/internal/launch"
	"github.com/asphodel-labs/argus/internal/model"
	"github.com/asphodel-labs/argus/internal/notify"
	"github.com/asphodel-labs/argus/internal/poller"
	"github.com/asphodel-labs/argus/internal/review"
	"github.com/asphodel-labs/argus/internal/state"
	"github.com/asphodel-labs/argus/internal/stats"
	"github.com/asphodel-labs/argus/internal/tui"
)

// version is the release version. The release build sets it with
// -ldflags "-X main.version=<tag>".
var version = "dev"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "argus:", err)
		os.Exit(1)
	}
}

func run() error {
	defaultPath, err := config.DefaultPath()
	if err != nil {
		return err
	}
	configPath := flag.String("config", defaultPath, "path to the config file")
	showVersion := flag.Bool("version", false, "show the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println("argus", version)
		return nil
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	if flag.Arg(0) == "pr" {
		return runPR(cfg, flag.Args()[1:])
	}
	km, err := loadKeymap()
	if err != nil {
		return err
	}
	clientOptions, account := localLogin(cfg)
	if err := config.ResolveUser(context.Background(), cfg, execx.Exec{}); err != nil {
		return err
	}
	styles, err := tui.NewStyles(cfg.Colors)
	if err != nil {
		return fmt.Errorf("config %s: %w", *configPath, err)
	}
	labelColors, err := tui.ParseLabelColors(cfg.LabelColors)
	if err != nil {
		return fmt.Errorf("config %s: %w", *configPath, err)
	}
	stateDir, err := stateDir()
	if err != nil {
		return err
	}
	merges, err := state.Open(stateDir)
	if err != nil {
		return err
	}
	client, err := gh.New(clientOptions)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := poller.New(client, poller.Options{
		User:            cfg.User,
		Orgs:            cfg.Orgs,
		RefreshInterval: cfg.RefreshInterval,
		MinRefreshGap:   cfg.MinRefreshGap,
		PRPollInterval:  cfg.PRPollInterval,
	})
	cache, saved := state.OpenPRCache(stateDir, state.CacheKey{Host: clientOptions.Host, Account: account, User: cfg.User, Orgs: cfg.Orgs})
	if cache != nil {
		defer cache.Close()
	}
	if saved != nil && !p.RestoreDepth(saved.Snapshot) {
		saved = nil
	}
	worktrees := newWorktrees(cfg)
	reviewer := &review.Revdiff{
		Worktrees: worktrees,
		GitHub:    client,
		StateDir:  stateDir,
		SessionID: os.Getenv("AGTERM_SESSION_ID"),
		Bin:       binPath("revdiff"),
	}
	launcher := &launch.Claude{
		Worktrees: worktrees,
		Runner:    execx.Exec{},
		SessionID: os.Getenv("AGTERM_SESSION_ID"),
		Bin:       binPath("claude"),
	}
	notifier := &notify.Notifier{
		Runner:   execx.Exec{},
		SeenPath: filepath.Join(stateDir, notify.SeenFile),
		Me:       cfg.User,
		Quiet:    cfg.QuietHours,
	}
	commander := &commands.Runner{
		Runner:    execx.Exec{},
		Clones:    worktrees,
		SessionID: os.Getenv("AGTERM_SESSION_ID"),
	}
	m, err := tui.New(tui.Options{Cache: cache, Saved: saved, Context: ctx, Poller: p, Notifier: newNotifier(cfg, notifier), Detail: client, Styles: styles,
		Search: client, Orgs: cfg.Orgs, GitHub: client, Merges: merges, Runner: execx.Exec{}, Cloner: worktrees, Reviewer: reviewer, Launcher: launcher,
		Commands: cfg.Commands, Commander: commander, LogViewer: commander,
		Me: cfg.User, BotLogins: cfg.BotLogins, Keymap: km,
		LabelConfig: labelColors, LabelStore: state.OpenLabelColors(stateDir, tui.LabelPalette, labelColors),
	})
	if err != nil {
		return fmt.Errorf("config %s: %w", *configPath, err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = p.Run(ctx) // Run returns only the context error.
	}()
	cleaned := make(chan struct{})
	// The cleanup removes only clean worktrees of merged or closed PRs
	// that no agterm session uses. It runs at the start and then at each
	// refresh interval, so that a long argus run also removes the
	// worktrees of PRs that the authors merge later.
	worktrees.Busy = launcher.SessionOpen
	go func() {
		defer close(cleaned)
		worktrees.CleanupLoop(ctx, client, cfg.RefreshInterval)
	}()
	_, err = tea.NewProgram(m).Run()
	cancel()
	<-done
	// Cleanup does not stop a git command halfway, so wait for it.
	<-cleaned
	return err
}

// Pin both clients to the credentials used for local cache selection.
func localLogin(cfg *config.Config) (api.ClientOptions, string) {
	host, _ := auth.DefaultHost()
	token, source := auth.TokenForHost(host)
	account := config.LocalAccount(host, source)
	if cfg.User == "" {
		cfg.User = account
	}
	return api.ClientOptions{Host: host, AuthToken: token}, account
}

// loadKeymap reads ~/.config/argus/keymap.toml over the default keymap. A
// missing file gives the defaults. An error has the form
// "keymap: <path>:<line>: <message>".
func loadKeymap() (*keymap.Keymap, error) {
	path, err := keymap.DefaultPath()
	if err != nil {
		return nil, err
	}
	return keymap.Load(path)
}

// newNotifier returns n, plus the stats hook if cfg has a [stats_hook]
// table. Without the table, cfg.StatsHook is nil, and a hook with a nil
// Template panics on the first snapshot.
func newNotifier(cfg *config.Config, n tui.Notifier) tui.Notifier {
	if cfg.StatsHook == nil {
		return n
	}
	return tui.Notifiers{n, &stats.Hook{Runner: execx.Exec{}, Template: cfg.StatsHook, User: cfg.User, BotLogins: cfg.BotLogins}}
}

// newWorktrees returns the clone lookup and the worktree setup of cfg.
func newWorktrees(cfg *config.Config) *review.Worktrees {
	return &review.Worktrees{Runner: execx.Exec{}, RepoRoot: cfg.RepoRoot, Repos: cfg.Repos, Owners: cfg.Owners, HTTPS: cfg.CloneProtocol == config.CloneHTTPS}
}

// modeWord matches a /pr review mode: one word.
var modeWord = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

type prOptions struct {
	repo     model.Repo
	number   int
	launcher launch.Claude
}

func parsePR(args []string, output io.Writer) (*prOptions, error) {
	fs := flag.NewFlagSet("pr", flag.ContinueOnError)
	fs.SetOutput(output)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(fs.Output(), "usage: argus [-config <path>] pr [-agent claude|pi|codex] [-mode <mode>] <url>")
		fs.PrintDefaults()
		_, _ = fmt.Fprintln(fs.Output(), `
To review the selected PR with Pi using Shift+P, add this to your config:

[[commands]]
name = "review-pi"
key = "P"
mode = "background"
run = "argus pr -agent pi {{.URL}}"`)
	}
	agent := fs.String("agent", "claude", "review agent (claude, pi or codex)")
	mode := fs.String("mode", "", "review mode (one word). If omitted, Claude's /pr asks and Pi and Codex receive no mode")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	switch *agent {
	case "claude", "pi", "codex":
	default:
		return nil, fmt.Errorf("unknown agent %q (want claude, pi or codex)", *agent)
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return nil, errors.New("pr needs one PR link")
	}
	if *mode != "" && !modeWord.MatchString(*mode) {
		return nil, fmt.Errorf("mode %q must be one word", *mode)
	}
	repo, n, err := launch.ParseURL(fs.Arg(0))
	if err != nil {
		return nil, err
	}
	return &prOptions{
		repo:   repo,
		number: n,
		launcher: launch.Claude{
			Agent:      *agent,
			Bin:        binPath(*agent),
			Mode:       *mode,
			Background: true,
		},
	}, nil
}

func runPR(cfg *config.Config, args []string) error {
	opts, err := parsePR(args, os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	client, err := gh.New(api.ClientOptions{})
	if err != nil {
		return err
	}
	ctx := context.Background()
	pr, err := client.PRDetail(ctx, opts.repo.Owner, opts.repo.Name, opts.number)
	if err != nil {
		return err
	}
	opts.launcher.Worktrees = newWorktrees(cfg)
	opts.launcher.Runner = execx.Exec{}
	wt, err := opts.launcher.Launch(ctx, pr)
	if errors.Is(err, launch.ErrSessionOpen) {
		fmt.Fprintf(os.Stderr, "argus: a session for %s is open already\n", pr.URL)
		return nil
	}
	if err != nil {
		return err
	}
	if wt.Dirty {
		fmt.Fprintf(os.Stderr, "argus: warning: %s has local changes, so argus did not move it to the PR head\n", wt.Dir)
	}
	if wt.ExcludeErr != nil {
		fmt.Fprintln(os.Stderr, "argus: warning:", wt.ExcludeErr)
	}
	return nil
}

// stateDir returns ~/.local/state/argus.
func stateDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find home directory: %w", err)
	}
	return filepath.Join(home, ".local", "state", "argus"), nil
}

// binPath returns the absolute path of the command name. agterm runs the
// overlay command and the --command of a new session with the PATH of the
// agterm app, which can miss the directory of revdiff or claude. binPath
// returns name if the lookup fails.
func binPath(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
	}
	return name
}
