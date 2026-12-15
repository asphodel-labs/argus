package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"text/template"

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
