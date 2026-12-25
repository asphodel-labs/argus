// Package config loads the argus TOML config file.
package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"text/template"
	"text/template/parse"
	"time"
	"unicode"

	"github.com/cli/go-gh/v2/pkg/auth"
	ghconfig "github.com/cli/go-gh/v2/pkg/config"
	"github.com/pelletier/go-toml/v2"

	"github.com/asphodel-labs/argus/internal/execx"
	"github.com/asphodel-labs/argus/internal/keymap"
	"github.com/asphodel-labs/argus/internal/model"
)

// Default values for optional settings.
const (
	DefaultRefreshInterval = 10 * time.Minute
	DefaultMinRefreshGap   = 5 * time.Minute
	DefaultPRPollInterval  = 15 * time.Second
	DefaultRepoRoot        = "~/sources"
	DefaultCloneProtocol   = CloneSSH
)

// Clone protocols for the clone_protocol key.
const (
	// CloneSSH clones with `git clone git@github.com:<owner>/<repo>.git`.
	CloneSSH = "ssh"
	// CloneHTTPS clones with `gh repo clone`.
	CloneHTTPS = "https"
)

// Config is the parsed config file.
type Config struct {
	Orgs            []string
	User            string
	RefreshInterval time.Duration
	// MinRefreshGap is the minimum time between two full refreshes that
	// new notifications start.
	MinRefreshGap time.Duration
	// PRPollInterval is the time between two ETag polls of the open PRs.
	PRPollInterval time.Duration
	RepoRoot       string
	// CloneProtocol is CloneSSH or CloneHTTPS.
	CloneProtocol string
	BotLogins     []string
	Repos         map[string]string
	// Owners maps an owner to a root directory. The clone of a repository
	// of that owner is at <dir>/<repo>.
	Owners map[string]string
	Colors map[string]string
	// LabelColors maps a label name to its color.
	LabelColors map[string]string
	// Commands holds the custom commands of the [[commands]] tables.
	Commands []Command
	// QuietHours is the daily period with no desktop notifications.
	// The zero value has no quiet period.
	QuietHours QuietHours
	// StatsHook is the parsed run template of the [stats_hook] table.
	// Nil means no hook.
	StatsHook *template.Template
}

// QuietHours is a daily period in local time. Start and End are minutes
// after midnight. The period includes Start and excludes End. If End is
// before Start, the period goes past midnight. Start equal to End means
// no quiet period.
type QuietHours struct {
	Start int
	End   int
}

// Contains reports whether the local clock time of t is in the period.
func (q QuietHours) Contains(t time.Time) bool {
	if q.Start == q.End {
		return false
	}
	m := t.Hour()*60 + t.Minute()
	if q.Start < q.End {
		return m >= q.Start && m < q.End
	}
	return m >= q.Start || m < q.End
}

// parseQuietHours parses "HH:MM-HH:MM". An empty value gives no quiet period.
func parseQuietHours(value string) (QuietHours, error) {
	if value == "" {
		return QuietHours{}, nil
	}
	start, end, ok := strings.Cut(value, "-")
	if !ok {
		return QuietHours{}, fmt.Errorf("quiet_hours %q must be HH:MM-HH:MM", value)
	}
	var q QuietHours
	var err error
	if q.Start, err = parseClock(strings.TrimSpace(start)); err != nil {
		return QuietHours{}, fmt.Errorf("quiet_hours %q: %w", value, err)
	}
	if q.End, err = parseClock(strings.TrimSpace(end)); err != nil {
		return QuietHours{}, fmt.Errorf("quiet_hours %q: %w", value, err)
	}
	if q.Start == q.End {
		return QuietHours{}, fmt.Errorf("quiet_hours %q: start and end are the same", value)
	}
	return q, nil
}

// parseClock parses "HH:MM" in 24-hour time and returns the minutes after
// midnight.
func parseClock(s string) (int, error) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, fmt.Errorf("time %q must be HH:MM", s)
	}
	return t.Hour()*60 + t.Minute(), nil
}

// Modes of a custom command.
const (
	// ModeBackground runs the command with sh -c and shows the result in
	// the status bar.
	ModeBackground = "background"
	// ModeOverlay runs the command in an agterm overlay.
	ModeOverlay = "overlay"
)

// builtinCommands holds the names of the built-in commands of the command
// line. A custom command must not use one of these names.
var builtinCommands = []string{"draft", "ready", "close", "queue", "q"}

// Command is a custom command from a [[commands]] table.
type Command struct {
	// Name runs the command with :name.
	Name string
	// Key is an optional key sequence in the keymap form, for example "X",
	// "<C-t>", or "<leader>x". It is empty if the command has no key.
	Key string
	// Mode is ModeBackground or ModeOverlay.
	Mode string
	// Run is the parsed shell template. Render fills it with the PR fields.
	Run *template.Template
}

// CommandData holds the template fields of a custom command.
// Each field is a quoted shell word.
type CommandData struct {
	Owner  string
	Repo   string
	Number string
	URL    string
	// Branch is the head branch.
	Branch string
	// Base is the base branch.
	Base  string
	Title string
}

// NewCommandData returns the template fields of pr. It quotes each field
// with execx.ShellQuote.
func NewCommandData(pr model.PR) CommandData {
	return CommandData{
		Owner:  execx.ShellQuote(pr.Repo.Owner),
		Repo:   execx.ShellQuote(pr.Repo.Name),
		Number: execx.ShellQuote(strconv.Itoa(pr.Number)),
		URL:    execx.ShellQuote(pr.URL),
		Branch: execx.ShellQuote(pr.HeadRef),
		Base:   execx.ShellQuote(pr.BaseRef),
		Title:  execx.ShellQuote(pr.Title),
	}
}

// Render returns the shell script of the command for pr.
func (c Command) Render(pr model.PR) (string, error) {
	return execute(c.Run, NewCommandData(pr))
}

// StatsData holds the template fields of the stats hook.
type StatsData struct {
	// Review is the number of all PRs that wait for my review.
	Review int
	// BotReview is the part of Review by bots.
	BotReview int
	// Waiting is the number of my PRs that wait for a reviewer.
	Waiting int
	// Ready is the number of my PRs that are ready to merge.
	Ready int
}

func execute(t *template.Template, data any) (string, error) {
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}

type fileCommand struct {
	Name string `toml:"name"`
	Key  string `toml:"key"`
	Mode string `toml:"mode"`
	Run  string `toml:"run"`
}

type fileStatsHook struct {
	Run string `toml:"run"`
}

type fileConfig struct {
	Orgs            []string          `toml:"orgs"`
	User            string            `toml:"user"`
	RefreshInterval string            `toml:"refresh_interval"`
	MinRefreshGap   string            `toml:"min_refresh_gap"`
	PRPollInterval  string            `toml:"pr_poll_interval"`
	RepoRoot        string            `toml:"repo_root"`
	CloneProtocol   string            `toml:"clone_protocol"`
	BotLogins       []string          `toml:"bot_logins"`
	Repos           map[string]string `toml:"repos"`
	Owners          map[string]string `toml:"owners"`
	Colors          map[string]string `toml:"colors"`
	LabelColors     map[string]string `toml:"label_colors"`
	Commands        []fileCommand     `toml:"commands"`
	QuietHours      string            `toml:"quiet_hours"`
	StatsHook       fileStatsHook     `toml:"stats_hook"`
}

// DefaultPath returns ~/.config/argus/config.toml.
func DefaultPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find home directory: %w", err)
	}
	return filepath.Join(home, ".config", "argus", "config.toml"), nil
}

// Load reads the config file at path.
// A missing file gives the default config.
func Load(path string) (*Config, error) {
	var fc fileConfig
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, fmt.Errorf("read config %s: %w", path, err)
	default:
		if err := toml.Unmarshal(data, &fc); err != nil {
			return nil, fmt.Errorf("parse config %s: %w", path, err)
		}
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("find home directory: %w", err)
	}

	cfg := &Config{
		Orgs:            fc.Orgs,
		User:            fc.User,
		RefreshInterval: DefaultRefreshInterval,
		MinRefreshGap:   DefaultMinRefreshGap,
		PRPollInterval:  DefaultPRPollInterval,
		RepoRoot:        expandHome(DefaultRepoRoot, home),
		CloneProtocol:   DefaultCloneProtocol,
		BotLogins:       fc.BotLogins,
		Repos:           map[string]string{},
		Owners:          map[string]string{},
		Colors:          map[string]string{},
		LabelColors:     map[string]string{},
	}
	if err := parseDuration("refresh_interval", fc.RefreshInterval, &cfg.RefreshInterval); err != nil {
		return nil, err
	}
	if err := parseDuration("min_refresh_gap", fc.MinRefreshGap, &cfg.MinRefreshGap); err != nil {
		return nil, err
	}
	if err := parseDuration("pr_poll_interval", fc.PRPollInterval, &cfg.PRPollInterval); err != nil {
		return nil, err
	}
	if cfg.QuietHours, err = parseQuietHours(fc.QuietHours); err != nil {
		return nil, err
	}
	switch fc.CloneProtocol {
	case "":
	case CloneSSH, CloneHTTPS:
		cfg.CloneProtocol = fc.CloneProtocol
	default:
		return nil, fmt.Errorf("clone_protocol %q must be %q or %q", fc.CloneProtocol, CloneSSH, CloneHTTPS)
	}
	if fc.RepoRoot != "" {
		cfg.RepoRoot = expandHome(fc.RepoRoot, home)
	}
	for repo, dir := range fc.Repos {
		cfg.Repos[repo] = expandHome(dir, home)
	}
	for owner, dir := range fc.Owners {
		cfg.Owners[owner] = expandHome(dir, home)
	}
	for name, color := range fc.Colors {
		cfg.Colors[name] = color
	}
	for name, color := range fc.LabelColors {
		cfg.LabelColors[name] = color
	}
	cmds, err := parseCommands(fc.Commands)
	if err != nil {
		return nil, err
	}
	cfg.Commands = cmds
	if strings.TrimSpace(fc.StatsHook.Run) != "" {
		if cfg.StatsHook, err = parseRun("stats_hook", fc.StatsHook.Run, StatsData{}); err != nil {
			return nil, fmt.Errorf("stats_hook: %w", err)
		}
	}
	return cfg, nil
}

// parseCommands checks the [[commands]] tables and parses their templates.
func parseCommands(fcs []fileCommand) ([]Command, error) {
	var cmds []Command
	names := map[string]bool{}
	keys := map[string]string{}
	for i, fc := range fcs {
		switch {
		case fc.Name == "":
			return nil, fmt.Errorf("commands[%d]: name is empty", i)
		case strings.ContainsFunc(fc.Name, unicode.IsSpace):
			return nil, fmt.Errorf("command %q: name has a space", fc.Name)
		case names[fc.Name]:
			return nil, fmt.Errorf("command %q: name is not unique", fc.Name)
		}
		for _, b := range builtinCommands {
			if fc.Name == b {
				return nil, fmt.Errorf("command %q: name is a built-in command", fc.Name)
			}
		}
		names[fc.Name] = true

		mode := fc.Mode
		switch mode {
		case "":
			mode = ModeBackground
		case ModeBackground, ModeOverlay:
		default:
			return nil, fmt.Errorf("command %q: mode %q must be %q or %q", fc.Name, fc.Mode, ModeBackground, ModeOverlay)
		}

		if fc.Key != "" {
			if err := keymap.CheckKeys(fc.Key); err != nil {
				return nil, fmt.Errorf("command %q: key %q: %w", fc.Name, fc.Key, err)
			}
			if other, ok := keys[fc.Key]; ok {
				return nil, fmt.Errorf("command %q: key %q is also the key of command %q", fc.Name, fc.Key, other)
			}
			keys[fc.Key] = fc.Name
		}

		if strings.TrimSpace(fc.Run) == "" {
			return nil, fmt.Errorf("command %q: run is empty", fc.Name)
		}
		t, err := parseRun(fc.Name, fc.Run, CommandData{})
		if err != nil {
			return nil, fmt.Errorf("command %q: %w", fc.Name, err)
		}
		cmds = append(cmds, Command{Name: fc.Name, Key: fc.Key, Mode: mode, Run: t})
	}
	return cmds, nil
}

// parseRun parses the run template text, checks its field names against
// the type of data, and renders it once with data.
func parseRun(name, text string, data any) (*template.Template, error) {
	t, err := template.New(name).Parse(text)
	if err != nil {
		return nil, fmt.Errorf("parse run: %w", err)
	}
	typ := reflect.TypeOf(data)
	// The render skips a branch that it does not take, so a walk of
	// the parse tree checks the field names in each branch.
	for _, tt := range t.Templates() {
		if tt.Tree == nil {
			continue
		}
		if err := checkFields(tt.Root, typ); err != nil {
			return nil, fmt.Errorf("check run: %w", err)
		}
	}
	// A render with zero values finds other execute errors at load.
	if _, err := execute(t, data); err != nil {
		return nil, fmt.Errorf("render run: %w", err)
	}
	return t, nil
}

// checkFields returns an error for a field name in the node n that is not
// a field of the struct type typ. Each field of typ has a basic type, so a
// field of a field is also an error.
func checkFields(n parse.Node, typ reflect.Type) error {
	switch n := n.(type) {
	case *parse.ListNode:
		if n == nil {
			return nil
		}
		for _, c := range n.Nodes {
			if err := checkFields(c, typ); err != nil {
				return err
			}
		}
	case *parse.ActionNode:
		return checkFields(n.Pipe, typ)
	case *parse.PipeNode:
		if n == nil {
			return nil
		}
		for _, c := range n.Cmds {
			if err := checkFields(c, typ); err != nil {
				return err
			}
		}
	case *parse.CommandNode:
		for _, a := range n.Args {
			if err := checkFields(a, typ); err != nil {
				return err
			}
		}
	case *parse.FieldNode:
		return checkField(n.Ident, typ)
	case *parse.VariableNode:
		// $ is the data value. Another variable holds a value
		// that the walk does not know.
		if n.Ident[0] == "$" && len(n.Ident) > 1 {
			return checkField(n.Ident[1:], typ)
		}
	case *parse.ChainNode:
		if err := checkFields(n.Node, typ); err != nil {
			return err
		}
		if len(n.Field) > 0 {
			return fmt.Errorf("field %q of a value", n.Field[0])
		}
	case *parse.IfNode:
		return checkBranch(&n.BranchNode, typ)
	case *parse.RangeNode:
		return checkBranch(&n.BranchNode, typ)
	case *parse.WithNode:
		return checkBranch(&n.BranchNode, typ)
	case *parse.TemplateNode:
		return checkFields(n.Pipe, typ)
	}
	return nil
}

func checkBranch(b *parse.BranchNode, typ reflect.Type) error {
	if err := checkFields(b.Pipe, typ); err != nil {
		return err
	}
	if err := checkFields(b.List, typ); err != nil {
		return err
	}
	return checkFields(b.ElseList, typ)
}

// checkField returns an error if ident is not one field of typ.
func checkField(ident []string, typ reflect.Type) error {
	f, ok := typ.FieldByName(ident[0])
	if !ok {
		return fmt.Errorf("unknown field %q", ident[0])
	}
	if len(ident) > 1 {
		return fmt.Errorf("field %q of a %s", ident[1], f.Type)
	}
	return nil
}

// LocalAccount identifies the active gh login without contacting GitHub.
// Environment tokens can belong to someone else, even with a configured user.
func LocalAccount(host, source string) string {
	if source != "gh" && source != "oauth_token" {
		return ""
	}
	cfg, err := ghconfig.Read(nil)
	if err != nil || cfg == nil {
		return ""
	}
	login, err := cfg.Get([]string{"hosts", auth.NormalizeHostname(host), "user"})
	if err != nil {
		return ""
	}
	return strings.TrimSpace(login)
}

// ResolveUser sets cfg.User from `gh api user` when the config has no user.
func ResolveUser(ctx context.Context, cfg *Config, r execx.Runner) error {
	if cfg.User != "" {
		return nil
	}
	stdout, stderr, code, err := r.Run(ctx, "gh", "api", "user", "--jq", ".login")
	if err != nil {
		return fmt.Errorf("run gh api user: %w", err)
	}
	if code != 0 {
		return fmt.Errorf("gh api user exited with code %d: %s", code, strings.TrimSpace(stderr))
	}
	login := strings.TrimSpace(stdout)
	if login == "" {
		return errors.New("gh api user returned an empty login")
	}
	cfg.User = login
	return nil
}

// parseDuration sets *d from the value of the config key name.
// An empty value keeps *d. A value that is not positive is an error.
func parseDuration(name, value string, d *time.Duration) error {
	if value == "" {
		return nil
	}
	v, err := time.ParseDuration(value)
	if err != nil {
		return fmt.Errorf("parse %s %q: %w", name, value, err)
	}
	if v <= 0 {
		return fmt.Errorf("%s %q must be positive", name, value)
	}
	*d = v
	return nil
}

func expandHome(path, home string) string {
	if path == "~" {
		return home
	}
	if strings.HasPrefix(path, "~/") {
		return filepath.Join(home, path[2:])
	}
	return path
}
