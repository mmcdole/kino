package cache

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
)

// Store is the persistent snapshot cache, stored as one atomically-replaced
// JSON file per collection key. Multiple kino instances can share the same
// directory without exclusive file locks.
type Store struct {
	dir string
	mu  sync.RWMutex
}

// Open prepares the cache directory dir.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	// Remove leftover BoltDB file from older versions if present.
	_ = os.Remove(filepath.Join(dir, "kino.db"))
	return &Store{dir: dir}, nil
}

func (s *Store) path(key string) string {
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(s.dir, hex.EncodeToString(sum[:16])+".json")
}

// Get returns the entry stored under key.
func (s *Store) Get(key string) (Entry, bool) {
	s.mu.RLock()
	data, err := os.ReadFile(s.path(key))
	s.mu.RUnlock()
	if err != nil {
		return Entry{}, false
	}
	_, e, ok := decodeSnapshot(data)
	return e, ok
}

// Put atomically replaces the entry stored under key.
func (s *Store) Put(key string, e Entry) error {
	data, err := encodeSnapshot(key, e)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return writeFileAtomic(s.dir, s.path(key), data)
}

// Update hands every entry that mentions one of matchIDs to fn and atomically
// writes the entries fn returns. It returns the saved keys.
func (s *Store) Update(matchIDs []string, fn func(map[string]Entry) map[string]Entry) ([]string, error) {
	needles := make([][]byte, len(matchIDs))
	for i, id := range matchIDs {
		needles[i], _ = json.Marshal(id)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}

	lists := make(map[string]Entry)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.dir, entry.Name()))
		if err != nil {
			continue
		}
		if !slices.ContainsFunc(needles, func(n []byte) bool { return bytes.Contains(data, n) }) {
			continue
		}
		if key, e, ok := decodeSnapshot(data); ok && key != "" {
			lists[key] = e
		}
	}

	var saved []string
	for key, e := range fn(lists) {
		data, err := encodeSnapshot(key, e)
		if err != nil {
			return nil, err
		}
		if err := writeFileAtomic(s.dir, s.path(key), data); err != nil {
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
