// Package boundedmap provides a concurrency-safe map that evicts all entries
// before accepting a new entry once its configured capacity is reached.
package boundedmap

import "sync"

// Map is a small bounded concurrent map. Clearing the cache at capacity keeps
// its memory use predictable while avoiding per-entry eviction bookkeeping.
type Map[K comparable, V any] struct {
	mu         sync.RWMutex
	items      map[K]V
	maxEntries int
}

func New[K comparable, V any](maxEntries int) *Map[K, V] {
	if maxEntries < 1 {
		maxEntries = 1
	}
	return &Map[K, V]{items: make(map[K]V), maxEntries: maxEntries}
}

func (m *Map[K, V]) Load(key K) (V, bool) {
	m.mu.RLock()
	value, ok := m.items[key]
	m.mu.RUnlock()
	return value, ok
}

func (m *Map[K, V]) Store(key K, value V) {
	m.mu.Lock()
	if _, exists := m.items[key]; !exists && len(m.items) >= m.maxEntries {
		clear(m.items)
	}
	m.items[key] = value
	m.mu.Unlock()
}

func (m *Map[K, V]) LoadOrStore(key K, value V) (actual V, loaded bool) {
	m.mu.Lock()
	if actual, loaded = m.items[key]; loaded {
		m.mu.Unlock()
		return actual, true
	}
	if len(m.items) >= m.maxEntries {
		clear(m.items)
	}
	m.items[key] = value
	m.mu.Unlock()
	return value, false
}

func (m *Map[K, V]) Delete(key K) {
	m.mu.Lock()
	delete(m.items, key)
	m.mu.Unlock()
}

// Clear removes every entry and returns the former values to callers that
// need to release resources associated with them.
func (m *Map[K, V]) Clear() []V {
	m.mu.Lock()
	values := make([]V, 0, len(m.items))
	for key, value := range m.items {
		values = append(values, value)
		delete(m.items, key)
	}
	m.mu.Unlock()
	return values
}

func (m *Map[K, V]) Len() int {
	m.mu.RLock()
	length := len(m.items)
	m.mu.RUnlock()
	return length
}
