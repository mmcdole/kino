package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/mmcdole/kino/internal/media"
)

// Disk is the persistent snapshot cache, stored as one atomically-replaced
// JSON file per collection key. Multiple kino instances can share the same
// directory without exclusive file locks.
type Disk struct {
	dir string
	mu  sync.RWMutex
}

// OpenDisk prepares the cache directory dir.
func OpenDisk(dir string) (*Disk, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	// Remove leftover BoltDB file from older versions if present.
	_ = os.Remove(filepath.Join(dir, "kino.db"))
	return &Disk{dir: dir}, nil
}

// Close is a no-op because Disk does not hold open file handles.
func (d *Disk) Close() error { return nil }

func (d *Disk) path(key string) string {
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(d.dir, hex.EncodeToString(sum[:16])+".json")
}

// Load returns the snapshot stored under key.
func (d *Disk) Load(key string) (media.CachedList, bool) {
	d.mu.RLock()
	data, err := os.ReadFile(d.path(key))
	d.mu.RUnlock()
	if err != nil {
		return media.CachedList{}, false
	}
	_, l, ok := decodeSnapshot(data)
	return l, ok
}

// Save atomically replaces the snapshot stored under key.
func (d *Disk) Save(key string, l media.CachedList) error {
	data, err := encodeSnapshot(key, l)
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return writeFileAtomic(d.dir, d.path(key), data)
}

// Update hands every snapshot that mentions one of ids to fn and atomically
// writes the snapshots fn returns. It returns the saved keys.
func (d *Disk) Update(ids []string, fn func(map[string]media.CachedList) map[string]media.CachedList) ([]string, error) {
	needles := make([][]byte, len(ids))
	for i, id := range ids {
		needles[i], _ = json.Marshal(id)
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	entries, err := os.ReadDir(d.dir)
	if err != nil {
		return nil, err
	}

	lists := make(map[string]media.CachedList)
	for _, entry := range entries {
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
		if key, l, ok := decodeSnapshot(data); ok && key != "" {
			lists[key] = l
		}
	}

	var saved []string
	for key, l := range fn(lists) {
		data, err := encodeSnapshot(key, l)
		if err != nil {
			return nil, err
		}
		if err := writeFileAtomic(d.dir, d.path(key), data); err != nil {
			return nil, err
		}
		saved = append(saved, key)
	}
	slices.Sort(saved)
	return saved, nil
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
