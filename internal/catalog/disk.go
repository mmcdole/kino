package catalog

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mmcdole/kino/internal/media"
)

// cachedEntry is one collection's persisted payload and freshness metadata.
// FetchedAt records a successful server fetch, never a read or local patch.
type cachedEntry struct {
	Items     []media.ListItem
	FetchedAt time.Time
	Version   int64
}

// diskStore is the private persistence boundary used by Catalog (nil in
// memory-only mode; *diskCache in production; injectable in tests).
type diskStore interface {
	get(key string) (cachedEntry, bool)
	put(key string, entry cachedEntry) error
	// updateMatching passes every persisted entry mentioning one of ids to fn,
	// atomically writes the entries fn returns, and invokes after (if non-nil)
	// while still holding the disk lock so no concurrent get observes updated
	// files before in-memory state is reconciled.
	updateMatching(ids []string, fn func(map[string]cachedEntry) map[string]cachedEntry, after func(saved []string, err error))
}

// diskCache stores one atomically-replaced JSON file per collection key so
// multiple kino instances can share the same directory without file locks.
type diskCache struct {
	dir string
	mu  sync.RWMutex
}

func openDiskCache(dir string) (*diskCache, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	// Remove leftover BoltDB file from older versions if present.
	_ = os.Remove(filepath.Join(dir, "kino.db"))
	return &diskCache{dir: dir}, nil
}

func (d *diskCache) path(key string) string {
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(d.dir, hex.EncodeToString(sum[:16])+".json")
}

func (d *diskCache) get(key string) (cachedEntry, bool) {
	d.mu.RLock()
	data, err := os.ReadFile(d.path(key))
	d.mu.RUnlock()
	if err != nil {
		return cachedEntry{}, false
	}
	_, e, ok := decodeEntry(data)
	return e, ok
}

func (d *diskCache) put(key string, e cachedEntry) error {
	data, err := encodeEntry(key, e)
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return writeFileAtomic(d.dir, d.path(key), data)
}

// updateMatching passes every persisted file mentioning one of ids to fn,
// atomically rewrites the entries fn returns, and invokes after while still
// holding d.mu so concurrent disk reads cannot observe updated files before
// in-memory state is reconciled.
func (d *diskCache) updateMatching(ids []string, fn func(map[string]cachedEntry) map[string]cachedEntry, after func(saved []string, err error)) {
	needles := make([][]byte, len(ids))
	for i, id := range ids {
		needles[i], _ = json.Marshal(id)
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	dirEntries, err := os.ReadDir(d.dir)
	if err != nil {
		if after != nil {
			after(nil, err)
		}
		return
	}

	lists := make(map[string]cachedEntry)
	for _, entry := range dirEntries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(d.dir, entry.Name()))
		if err != nil {
			continue
		}
		if !slices.ContainsFunc(needles, func(n []byte) bool { return bytes.Contains(data, n) }) {
			continue
		}
		if key, e, ok := decodeEntry(data); ok && key != "" {
			lists[key] = e
		}
	}

	var saved []string
	var errs error
	for key, e := range fn(lists) {
		data, err := encodeEntry(key, e)
		if err != nil {
			errs = errors.Join(errs, err)
			continue
		}
		if err := writeFileAtomic(d.dir, d.path(key), data); err != nil {
			errs = errors.Join(errs, err)
			continue
		}
		saved = append(saved, key)
	}
	slices.Sort(saved)
	if after != nil {
		after(saved, errs)
	}
}

func writeFileAtomic(dir, target string, data []byte) error {
	tmp, err := os.CreateTemp(dir, ".kino-cache-*.tmp")
	if err != nil {
		return fmt.Errorf("create cache temp file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		cleanup()
		return err
	}
	return nil
}

func cacheBaseDir() string {
	switch runtime.GOOS {
	case "windows":
		return filepath.Join(os.Getenv("LOCALAPPDATA"), "kino", "cache")
	default:
		home, _ := os.UserHomeDir()
		return filepath.Join(home, ".local", "share", "kino", "cache")
	}
}

// CacheDir returns the cache directory for one server and user. Watch state,
// resume positions and playlists are per user, so two accounts on the same
// server never share a cache. (Plex configs have no user ID; those stay keyed
// by URL alone.)
func CacheDir(serverURL, userID string) string {
	url := strings.TrimRight(strings.ToLower(serverURL), "/")
	normalized := url + "|" + strings.ToLower(userID)
	hash := sha256.Sum256([]byte(normalized))
	return filepath.Join(cacheBaseDir(), hex.EncodeToString(hash[:6]))
}

// ClearCache removes all cached data for every server.
func ClearCache() error {
	if err := os.RemoveAll(cacheBaseDir()); err != nil {
		return fmt.Errorf("failed to clear cache: %w", err)
	}
	return nil
}
