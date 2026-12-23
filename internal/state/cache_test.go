package state

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/asphodel-labs/argus/internal/poller"
)

func TestPRCachePrivateAtomic(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "argus")
	key := CacheKey{"github.com", "me", "scope", []string{"org"}}
	w, empty := OpenPRCache(dir, key)
	if empty != nil {
		t.Fatal("missing cache restored")
	}
	snap := func(i int) PRCache { return PRCache{Snapshot: &poller.Snapshot{RefreshedAt: time.Unix(int64(i), 0)}} }
	for i := 1; i <= 100; i++ {
		w.Save(snap(i))
	}
	w.Close()
	mode := func(path string, want os.FileMode) {
		st, err := os.Stat(path)
		if err != nil || st.Mode().Perm() != want {
			t.Fatalf("%s: %v %v", path, st, err)
		}
	}
	mode(dir, 0700)
	mode(w.path, 0600)
	check := func() {
		c := w.read()
		if c == nil || c.Snapshot.RefreshedAt.Unix() != 100 {
			t.Fatal("lost complete cache")
		}
	}
	check()
	err := w.write(snap(101), func(tmp, path string) error {
		mode(tmp, 0600)
		if filepath.Dir(tmp) != dir || path != w.path {
			t.Fatal("non-atomic paths")
		}
		check()
		return errors.New("interrupted")
	})
	if err == nil {
		t.Fatal("expected write error")
	}
	check()
	for _, other := range []CacheKey{{"other", "me", "scope", key.Orgs}, {key.Host, "other", "scope", key.Orgs}, {key.Host, "me", "other", key.Orgs}, {key.Host, "me", "scope", nil}} {
		r, c := OpenPRCache(dir, other)
		r.Close()
		if c != nil {
			t.Fatalf("restored mismatch %v", other)
		}
	}
	data, err := os.ReadFile(w.path)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{nil, data[:len(data)/2], []byte("{}"), bytes.ReplaceAll(data, []byte("1970"), []byte("1971")), bytes.ReplaceAll(data, []byte(`"Version":1`), []byte(`"Version":9`))} {
		if err := os.WriteFile(w.path, bad, 0600); err != nil {
			t.Fatal(err)
		}
		if w.read() != nil {
			t.Fatal("restored damaged cache")
		}
	}
	if w, c := OpenPRCache(dir, CacheKey{Host: "github.com", User: "me"}); w != nil || c != nil {
		t.Fatal("unidentified account")
	}
}
