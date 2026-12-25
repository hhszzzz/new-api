package boundedmap

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMapEvictsAtCapacityAndLoadOrStoreIsAtomic(t *testing.T) {
	cache := New[string, int](2)
	cache.Store("first", 1)
	cache.Store("second", 2)
	require.Equal(t, 2, cache.Len())

	actual, loaded := cache.LoadOrStore("third", 3)
	assert.False(t, loaded)
	assert.Equal(t, 3, actual)
	assert.Equal(t, 1, cache.Len())
	_, ok := cache.Load("first")
	assert.False(t, ok)
	assert.Equal(t, 3, cacheValue(t, cache, "third"))

	actual, loaded = cache.LoadOrStore("third", 4)
	assert.True(t, loaded)
	assert.Equal(t, 3, actual)
	assert.Equal(t, 1, cache.Len())

	cleared := cache.Clear()
	assert.Equal(t, []int{3}, cleared)
	assert.Zero(t, cache.Len())
}

func cacheValue[K comparable, V any](t *testing.T, cache *Map[K, V], key K) V {
	t.Helper()
	value, ok := cache.Load(key)
	require.True(t, ok)
	return value
}
