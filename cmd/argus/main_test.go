package main

import (
	"context"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"text/template"

	ghconfig "github.com/cli/go-gh/v2/pkg/config"

	"github.com/asphodel-labs/argus/internal/config"
	"github.com/asphodel-labs/argus/internal/keymap"
	"github.com/asphodel-labs/argus/internal/poller"
	"github.com/asphodel-labs/argus/internal/stats"
	"github.com/asphodel-labs/argus/internal/tui"
)

func TestLoadKeymapMissingFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	km, err := loadKeymap()
	if err != nil {
		t.Fatalf("loadKeymap: %v", err)
	}
	if got, want := km.Bindings(), keymap.Default().Bindings(); len(got) != len(want) || km.Leader() != "space" {
		t.Fatalf("%d bindings with leader %q, want the %d defaults", len(got), km.Leader(), len(want))
	}
}

func TestLoadKeymapBadFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".config", "argus", "keymap.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[normal]\n\"q\" = \"quit\"\n\"Z\" = \"nope\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := loadKeymap()
	want := "keymap: " + path + ":3: unknown action"
	if err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Fatalf("loadKeymap error = %v, want %q", err, want)
	}
}

func TestLoadKeymapUserFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".config", "argus", "keymap.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("leader = \",\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	km, err := loadKeymap()
	if err != nil {
		t.Fatalf("loadKeymap: %v", err)
	}
	if km.Leader() != "," {
		t.Fatalf("leader %q, want \",\"", km.Leader())
	}
}

// nopNotifier is a tui.Notifier that does nothing.
type nopNotifier struct{}

func (nopNotifier) Process(context.Context, *poller.Snapshot) error { return nil }

func TestNewNotifierNoStatsHook(t *testing.T) {
	n := nopNotifier{}
	if got := newNotifier(&config.Config{}, n); got != tui.Notifier(n) {
		t.Fatalf("newNotifier = %#v, want the notifier only", got)
	}
}

func TestNewNotifierStatsHook(t *testing.T) {
	n := nopNotifier{}
	tmpl := template.Must(template.New("stats_hook").Parse("echo {{.Review}}"))
	got := newNotifier(&config.Config{StatsHook: tmpl, User: "me"}, n)
	list, ok := got.(tui.Notifiers)
	if !ok || len(list) != 2 {
		t.Fatalf("newNotifier = %#v, want a list of two", got)
	}
	if list[0] != tui.Notifier(n) {
		t.Fatalf("list[0] = %#v, want the notifier", list[0])
	}
	hook, ok := list[1].(*stats.Hook)
	if !ok || hook == nil || hook.Template != tmpl || hook.User != "me" || hook.Runner == nil {
		t.Fatalf("list[1] = %#v, want the stats hook", list[1])
	}
}

func TestPRAgent(t *testing.T) {
	const url = "https://github.com/acme/api/pull/7"
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	for _, agent := range []string{"", "claude", "pi", "codex"} {
		name := agent
		var args []string
		if agent == "" {
			name = "claude"
		} else {
			args = []string{"-agent", agent}
		}
		bin := filepath.Join(dir, name)
		if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 1\n"), 0755); err != nil {
			t.Fatal(err)
		}
		for _, mode := range []string{"", "interactive"} {
			flags := args
			if mode != "" {
				flags = append(flags, "-mode", mode)
			}
			opts, err := parsePR(append(flags, url), io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			c := opts.launcher
			if c.Agent != name || c.Bin != bin || c.Mode != mode || !c.Background || opts.repo.FullName() != "acme/api" || opts.number != 7 {
				t.Fatalf("%v: %+v", flags, opts)
			}
		}
	}
	for _, tc := range []struct {
		args []string
		msg  string
	}{
		{[]string{"-agent", "", url}, "unknown agent"},
		{[]string{"-agent=other", url}, "unknown agent"},
		{[]string{"-agent", "pi", "-mode", "two words", url}, "one word"},
		{[]string{"-agent", "codex", url + "/files"}, "not a GitHub PR link"},
		{[]string{url, url}, "one PR link"},
		{nil, "one PR link"},
	} {
		if _, err := parsePR(tc.args, io.Discard); err == nil || !strings.Contains(err.Error(), tc.msg) {
			t.Errorf("%v: %v", tc.args, err)
		}
	}
	var help strings.Builder
	if _, err := parsePR([]string{"-h"}, &help); err != flag.ErrHelp {
		t.Fatal(err)
	}
	const example = `[[commands]]
name = "review-pi"
key = "P"
mode = "background"
run = "argus pr -agent pi {{.URL}}"`
	for _, part := range []string{
		"[-agent claude|pi|codex]", "[-mode <mode>] <url>", `default "claude"`,
		"/pr asks", "Pi and Codex receive no mode", "Shift+P", example,
	} {
		if !strings.Contains(help.String(), part) {
			t.Errorf("missing %q in %s", part, help.String())
		}
	}
}

func TestPRCacheLocalLogin(t *testing.T) {
	orig := ghconfig.Read
	t.Cleanup(func() { ghconfig.Read = orig })
	local := ghconfig.ReadFromString("hosts:\n  github.com:\n    user: alice\n    oauth_token: synthetic\n  git.example.org:\n    user: bob\n    oauth_token: synthetic-enterprise\n")
	ghconfig.Read = func(*ghconfig.Config) (*ghconfig.Config, error) { return local, nil }
	for _, name := range []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN"} {
		t.Setenv(name, "")
	}
	for _, tc := range []struct{ host, login, override string }{
		{"github.com", "alice", "GH_TOKEN"}, {"github.com", "alice", "GITHUB_TOKEN"},
		{"git.example.org", "bob", "GH_ENTERPRISE_TOKEN"}, {"git.example.org", "bob", "GITHUB_ENTERPRISE_TOKEN"},
	} {
		t.Setenv("GH_HOST", tc.host)
		cfg := &config.Config{}
		opts, account := localLogin(cfg)
		if account != tc.login || cfg.User != tc.login || opts.Host != tc.host {
			t.Fatalf("host %s login %q user %q", tc.host, account, cfg.User)
		}
		if err := config.ResolveUser(t.Context(), cfg, nil); err != nil {
			t.Fatal(err)
		}
		t.Setenv(tc.override, "override")
		cfg.User = "configured"
		opts, account = localLogin(cfg)
		if account != "" || cfg.User != "configured" || opts.AuthToken != "override" {
			t.Fatal(tc.override)
		}
		t.Setenv(tc.override, "")
	}
}
