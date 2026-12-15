package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/asphodel-labs/argus/internal/keymap"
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
