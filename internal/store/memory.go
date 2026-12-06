package store

import (
	"maps"
	"slices"
	"sync"

	"github.com/mmcdole/kino/internal/media"
)

// Memory is an in-memory snapshot cache used when the disk cache cannot be
// opened (and in unit tests). Stored snapshots are treated as immutable.
type Memory struct {
	mu        sync.RWMutex
	snapshots map[string]media.CachedList
}

func NewMemory() *Memory {
	return &Memory{snapshots: make(map[string]media.CachedList)}
}

func (m *Memory) Load(key string) (media.CachedList, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	l, ok := m.snapshots[key]
	return l, ok
}

func (m *Memory) Save(key string, l media.CachedList) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.snapshots[key] = l
	return nil
}

// Update hands every snapshot to fn and saves the ones it returns. The memory
// cache is small enough that it does not filter by ids.
func (m *Memory) Update(ids []string, fn func(map[string]media.CachedList) map[string]media.CachedList) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	lists := maps.Clone(m.snapshots)
	changed := fn(lists)
	for key, l := range changed {
		m.snapshots[key] = l
	}
	return slices.Sorted(maps.Keys(changed)), nil
}

func (m *Memory) Close() error { return nil }
