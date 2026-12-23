package state

import (
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/asphodel-labs/argus/internal/model"
	"github.com/asphodel-labs/argus/internal/poller"
)

const PRCacheFile = "prs.json"
const cacheVersion = 1

type CacheKey struct {
	Host, Account, User string
	Orgs                []string
}

type PRCache struct {
	Snapshot *poller.Snapshot
	Details  map[string]CachedDetail
}

type CachedDetail struct {
	PR          model.PR
	At          time.Time
	FilesLoaded bool
	Files       []model.ChangedFile
	Diffs       map[string]CachedDiff
}

type CachedDiff struct {
	Patch  string
	Binary bool
}

type diskCache struct {
	Version int
	Key     CacheKey
	PRCache
}

// CacheWriter has one producer (the UI loop). Published snapshots and
// their nested slices are immutable. Only the newest pending write matters.
type CacheWriter struct {
	path    string
	key     CacheKey
	pending chan PRCache
	done    chan struct{}
}

func OpenPRCache(dir string, key CacheKey) (*CacheWriter, *PRCache) {
	if key.Host == "" || key.Account == "" || key.User == "" {
		return nil, nil
	}
	w := &CacheWriter{filepath.Join(dir, PRCacheFile), key, make(chan PRCache, 1), make(chan struct{})}
	saved := w.read()
	go w.run()
	return w, saved
}

// Combine bursts of detail completions into one write per window. Closing
// pending bypasses the timer and flushes the most recent snapshot.
func (w *CacheWriter) run() {
	defer close(w.done)
	for c := range w.pending {
		timer := time.NewTimer(150 * time.Millisecond)
	collect:
		for {
			select {
			case next, ok := <-w.pending:
				if !ok {
					timer.Stop()
					break collect
				}
				c = next
			case <-timer.C:
				break collect
			}
		}
		_ = w.write(c, os.Rename)
	}
}

func (w *CacheWriter) Save(c PRCache) {
	select {
	case <-w.pending:
	default:
	}
	w.pending <- c
}

func (w *CacheWriter) Close() {
	close(w.pending)
	<-w.done
}

type envelope struct {
	Data   json.RawMessage
	Digest [sha256.Size]byte
}

func (w *CacheWriter) read() *PRCache {
	b, err := os.ReadFile(w.path)
	var e envelope
	var c diskCache
	if err != nil || json.Unmarshal(b, &e) != nil || sha256.Sum256(e.Data) != e.Digest || json.Unmarshal(e.Data, &c) != nil ||
		c.Version != cacheVersion || c.Key.Host != w.key.Host || c.Key.Account != w.key.Account || c.Key.User != w.key.User || !slices.Equal(c.Key.Orgs, w.key.Orgs) ||
		c.Snapshot == nil || c.Snapshot.RefreshedAt.IsZero() {
		return nil
	}
	return &c.PRCache
}

func (w *CacheWriter) write(c PRCache, replace func(string, string) error) error {
	data, err := json.Marshal(diskCache{cacheVersion, w.key, c})
	if err != nil {
		return err
	}
	dir := filepath.Dir(w.path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".prs-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = json.NewEncoder(f).Encode(envelope{data, sha256.Sum256(data)}); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return replace(f.Name(), w.path)
}
