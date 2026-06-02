package geoip

import (
	"container/list"
	"sync"
	"time"
)

type TTLCache struct {
	mu         sync.Mutex
	maxEntries int
	now        func() time.Time
	items      map[string]*list.Element
	order      *list.List
}

type cacheEntry struct {
	key       string
	location  *Location
	found     bool
	expiresAt time.Time
}

func NewTTLCache(maxEntries int, now func() time.Time) *TTLCache {
	if maxEntries <= 0 {
		maxEntries = 50000
	}
	if now == nil {
		now = time.Now
	}
	return &TTLCache{
		maxEntries: maxEntries,
		now:        now,
		items:      make(map[string]*list.Element, maxEntries),
		order:      list.New(),
	}
}

func (c *TTLCache) Get(key string) (*Location, bool, bool) {
	if c == nil || key == "" {
		return nil, false, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	el, ok := c.items[key]
	if !ok {
		return nil, false, false
	}
	entry := el.Value.(*cacheEntry)
	if !entry.expiresAt.IsZero() && !entry.expiresAt.After(c.now()) {
		c.order.Remove(el)
		delete(c.items, key)
		return nil, false, false
	}
	c.order.MoveToFront(el)
	return cloneLocation(entry.location), entry.found, true
}

func (c *TTLCache) Set(key string, location *Location, found bool, ttl time.Duration) {
	if c == nil || key == "" || ttl <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	entry := &cacheEntry{
		key:       key,
		location:  cloneLocation(location),
		found:     found,
		expiresAt: c.now().Add(ttl),
	}
	if el, ok := c.items[key]; ok {
		el.Value = entry
		c.order.MoveToFront(el)
		return
	}

	c.items[key] = c.order.PushFront(entry)
	for len(c.items) > c.maxEntries {
		oldest := c.order.Back()
		if oldest == nil {
			return
		}
		oldestEntry := oldest.Value.(*cacheEntry)
		delete(c.items, oldestEntry.key)
		c.order.Remove(oldest)
	}
}

func cloneLocation(location *Location) *Location {
	if location == nil {
		return nil
	}
	out := *location
	return &out
}
