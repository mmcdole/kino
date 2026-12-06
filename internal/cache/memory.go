package cache

import (
	"maps"
	"slices"
	"sync"
)

// Memory is an in-memory snapshot cache used when the disk cache cannot be
// opened (and in unit tests). Stored snapshots are treated as immutable.
type Memory struct {
	mu        sync.RWMutex
	snapshots map[string]Entry
}

func NewMemory() *Memory {
	return &Memory{snapshots: make(map[string]Entry)}
}

func (m *Memory) Load(key string) (Entry, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	e, ok := m.snapshots[key]
	return e, ok
}

func (m *Memory) Save(key string, e Entry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.snapshots[key] = e
	return nil
}

// Update hands every snapshot to fn and saves the ones it returns. The memory
// cache is small enough that it does not filter by ids.
func (m *Memory) Update(ids []string, fn func(map[string]Entry) map[string]Entry) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	lists := maps.Clone(m.snapshots)
	changed := fn(lists)
	for key, e := range changed {
		m.snapshots[key] = e
	}
	return slices.Sorted(maps.Keys(changed)), nil
}

func (m *Memory) Close() error { return nil }
