package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/mmcdole/kino/internal/media"
)

// cacheEntry holds one cached list alongside its fetch timestamp and server
// version. FetchedAt records the last full server fetch (never a read or local
// patch); zero means expired while keeping items available for offline fallback.
type cacheEntry struct {
	Items     []media.ListItem
	FetchedAt time.Time
	Version   int64
}

func (c *Catalog) get(key string) (cacheEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.getLocked(key)
}

func (c *Catalog) getLocked(key string) (cacheEntry, bool) {
	if e, ok := c.entries[key]; ok {
		return e, true
	}
	if c.disk == nil {
		return cacheEntry{}, false
	}
	e, ok := c.disk.get(key)
	if ok {
		c.entries[key] = e
	}
	return e, ok
}

func (c *Catalog) put(key string, e cacheEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.putLocked(key, e)
}

func (c *Catalog) putIfLive(ctx context.Context, key string, e cacheEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	c.putLocked(key, e)
}

func (c *Catalog) putLocked(key string, e cacheEntry) {
	c.entries[key] = e
	if c.disk != nil {
		if err := c.disk.put(key, e); err != nil {
			slog.Warn("cache write failed", "key", key, "error", err)
		}
	}
}

func (c *Catalog) deleteLocked(key string) {
	delete(c.entries, key)
	if c.disk != nil {
		_ = os.Remove(c.disk.path(key))
	}
}

// ClearCache stops further disk writes for this catalog, clears its in-memory
// cache, and deletes all persisted cache files safely under the cache mutex.
func (c *Catalog) ClearCache() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.disk = nil
	clear(c.entries)
	return ClearCache()
}

// diskCache stores one atomically-replaced JSON file per cache key so multiple
// kino processes (e.g. TUI and kino menu) can share the directory without locks.
type diskCache struct {
	dir string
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

func (d *diskCache) get(key string) (cacheEntry, bool) {
	data, err := os.ReadFile(d.path(key))
	if err != nil {
		return cacheEntry{}, false
	}
	return decodeEntry(data)
}

func (d *diskCache) put(key string, e cacheEntry) error {
	data, err := encodeEntry(e)
	if err != nil {
		return err
	}
	return writeFileAtomic(d.dir, d.path(key), data)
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

// ----------------------------------------------------------------------------
// JSON encoding for persisted cache entries
// ----------------------------------------------------------------------------

type storedItem struct {
	Type     string          `json:"type"`
	Item     *media.Item     `json:"item,omitempty"`
	Show     *media.Show     `json:"show,omitempty"`
	Season   *media.Season   `json:"season,omitempty"`
	Library  *media.Library  `json:"library,omitempty"`
	Playlist *media.Playlist `json:"playlist,omitempty"`
}

type storedEntry struct {
	Items     []storedItem `json:"items"`
	FetchedAt time.Time    `json:"fetched_at"`
	Version   int64        `json:"version"`
}

func encodeEntry(e cacheEntry) ([]byte, error) {
	items := make([]storedItem, len(e.Items))
	for i, it := range e.Items {
		switch v := it.(type) {
		case *media.Item:
			items[i] = storedItem{Type: "item", Item: v}
		case *media.Show:
			items[i] = storedItem{Type: "show", Show: v}
		case *media.Season:
			items[i] = storedItem{Type: "season", Season: v}
		case *media.Library:
			items[i] = storedItem{Type: "library", Library: v}
		case *media.Playlist:
			items[i] = storedItem{Type: "playlist", Playlist: v}
		}
	}
	return json.Marshal(storedEntry{
		Items:     items,
		FetchedAt: e.FetchedAt,
		Version:   e.Version,
	})
}

func decodeEntry(data []byte) (cacheEntry, bool) {
	var raw storedEntry
	if len(data) == 0 || json.Unmarshal(data, &raw) != nil {
		return cacheEntry{}, false
	}
	items := make([]media.ListItem, 0, len(raw.Items))
	for _, w := range raw.Items {
		switch w.Type {
		case "item":
			if w.Item != nil {
				items = append(items, w.Item)
			}
		case "show":
			if w.Show != nil {
				items = append(items, w.Show)
			}
		case "season":
			if w.Season != nil {
				items = append(items, w.Season)
			}
		case "library":
			if w.Library != nil {
				items = append(items, w.Library)
			}
		case "playlist":
			if w.Playlist != nil {
				items = append(items, w.Playlist)
			}
		}
	}
	return cacheEntry{
		Items:     items,
		FetchedAt: raw.FetchedAt,
		Version:   raw.Version,
	}, true
}

// ----------------------------------------------------------------------------
// Cache directory paths
// ----------------------------------------------------------------------------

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
// server never share a cache.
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
