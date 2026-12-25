package model

import (
	"container/list"
	"sync"
	"time"
)

const (
	userModelRouteCacheTTL        = 45 * time.Second
	userModelRouteCacheMaxEntries = 4096
)

type userModelRouteCacheEntry struct {
	userId    int
	routes    []*UserModelRoute
	expiresAt time.Time
}

type userModelRouteCacheLoad struct {
	done       chan struct{}
	generation uint64
	err        error
}

type userModelRouteCache struct {
	mu         sync.Mutex
	entries    map[int]*list.Element
	lru        *list.List
	loads      map[int]*userModelRouteCacheLoad
	generation map[int]uint64
}

var enabledUserModelRouteCache = userModelRouteCache{
	entries:    make(map[int]*list.Element),
	lru:        list.New(),
	loads:      make(map[int]*userModelRouteCacheLoad),
	generation: make(map[int]uint64),
}

func cloneUserModelRoute(route *UserModelRoute) *UserModelRoute {
	if route == nil {
		return nil
	}
	cloned := *route
	cloned.Groups = append([]string(nil), route.Groups...)
	cloned.ExecutionGroups = append([]string(nil), route.ExecutionGroups...)
	cloned.ChannelIds = append([]int(nil), route.ChannelIds...)
	cloned.AggregateIds = append([]int(nil), route.AggregateIds...)
	return &cloned
}

func cloneUserModelRoutes(routes []*UserModelRoute) []*UserModelRoute {
	cloned := make([]*UserModelRoute, 0, len(routes))
	for _, route := range routes {
		cloned = append(cloned, cloneUserModelRoute(route))
	}
	return cloned
}

func (cache *userModelRouteCache) get(userId int, load func() ([]*UserModelRoute, error)) ([]*UserModelRoute, error) {
	for {
		cache.mu.Lock()
		if element := cache.entries[userId]; element != nil {
			entry := element.Value.(*userModelRouteCacheEntry)
			if time.Now().Before(entry.expiresAt) {
				cache.lru.MoveToFront(element)
				routes := cloneUserModelRoutes(entry.routes)
				cache.mu.Unlock()
				return routes, nil
			}
			cache.removeEntry(element)
		}
		if pending := cache.loads[userId]; pending != nil {
			cache.mu.Unlock()
			<-pending.done
			if pending.err != nil {
				return nil, pending.err
			}
			continue
		}
		pending := &userModelRouteCacheLoad{done: make(chan struct{}), generation: cache.generation[userId]}
		cache.loads[userId] = pending
		cache.mu.Unlock()

		routes, err := load()

		cache.mu.Lock()
		generationChanged := cache.generation[userId] != pending.generation
		if err == nil && !generationChanged {
			cache.insert(userId, cloneUserModelRoutes(routes))
		}
		pending.err = err
		delete(cache.loads, userId)
		if !generationChanged {
			delete(cache.generation, userId)
		}
		close(pending.done)
		cache.mu.Unlock()
		if generationChanged {
			continue
		}
		return cloneUserModelRoutes(routes), err
	}
}

func (cache *userModelRouteCache) insert(userId int, routes []*UserModelRoute) {
	entry := &userModelRouteCacheEntry{
		userId:    userId,
		routes:    routes,
		expiresAt: time.Now().Add(userModelRouteCacheTTL),
	}
	if element := cache.entries[userId]; element != nil {
		element.Value = entry
		cache.lru.MoveToFront(element)
	} else {
		cache.entries[userId] = cache.lru.PushFront(entry)
	}
	for cache.lru.Len() > userModelRouteCacheMaxEntries {
		cache.removeEntry(cache.lru.Back())
	}
}

func (cache *userModelRouteCache) removeEntry(element *list.Element) {
	if element == nil {
		return
	}
	entry := element.Value.(*userModelRouteCacheEntry)
	delete(cache.entries, entry.userId)
	cache.lru.Remove(element)
}

// InvalidateUserModelRouteCache removes one user's enabled route snapshot.
func InvalidateUserModelRouteCache(userId int) {
	if userId <= 0 {
		return
	}
	enabledUserModelRouteCache.mu.Lock()
	if enabledUserModelRouteCache.loads[userId] != nil {
		enabledUserModelRouteCache.generation[userId]++
	}
	if element := enabledUserModelRouteCache.entries[userId]; element != nil {
		enabledUserModelRouteCache.removeEntry(element)
	}
	enabledUserModelRouteCache.mu.Unlock()
}

// InvalidateAllUserModelRouteCache clears route snapshots after shared route
// inputs such as group definitions or aggregate membership are changed.
func InvalidateAllUserModelRouteCache() {
	enabledUserModelRouteCache.mu.Lock()
	for userId := range enabledUserModelRouteCache.loads {
		enabledUserModelRouteCache.generation[userId]++
	}
	enabledUserModelRouteCache.entries = make(map[int]*list.Element)
	enabledUserModelRouteCache.lru.Init()
	enabledUserModelRouteCache.mu.Unlock()
}
