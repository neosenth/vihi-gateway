package geoip

import (
	"testing"
	"time"
)

func TestTTLCacheStoresPositiveAndNegativeEntries(t *testing.T) {
	now := time.Date(2026, 6, 2, 12, 0, 0, 0, time.UTC)
	cache := NewTTLCache(10, func() time.Time { return now })

	cache.Set("8.8.8.8", &Location{Latitude: 37.422, Longitude: -122.085}, true, time.Hour)
	loc, found, cached := cache.Get("8.8.8.8")
	if !cached || !found || loc == nil {
		t.Fatalf("expected positive cache hit, got cached=%v found=%v loc=%+v", cached, found, loc)
	}

	cache.Set("9.9.9.9", nil, false, time.Minute)
	loc, found, cached = cache.Get("9.9.9.9")
	if !cached || found || loc != nil {
		t.Fatalf("expected negative cache hit, got cached=%v found=%v loc=%+v", cached, found, loc)
	}
}

func TestTTLCacheExpiresEntries(t *testing.T) {
	now := time.Date(2026, 6, 2, 12, 0, 0, 0, time.UTC)
	cache := NewTTLCache(10, func() time.Time { return now })

	cache.Set("8.8.8.8", &Location{Latitude: 37.422, Longitude: -122.085}, true, time.Minute)
	now = now.Add(2 * time.Minute)

	if loc, found, cached := cache.Get("8.8.8.8"); cached || found || loc != nil {
		t.Fatalf("expected expired cache miss, got cached=%v found=%v loc=%+v", cached, found, loc)
	}
}

func TestTTLCacheEvictsOldestEntries(t *testing.T) {
	now := time.Date(2026, 6, 2, 12, 0, 0, 0, time.UTC)
	cache := NewTTLCache(2, func() time.Time { return now })

	cache.Set("1.1.1.1", &Location{Latitude: 1, Longitude: 1}, true, time.Hour)
	cache.Set("2.2.2.2", &Location{Latitude: 2, Longitude: 2}, true, time.Hour)
	if _, _, cached := cache.Get("1.1.1.1"); !cached {
		t.Fatal("expected 1.1.1.1 to be cached")
	}
	cache.Set("3.3.3.3", &Location{Latitude: 3, Longitude: 3}, true, time.Hour)

	if _, _, cached := cache.Get("2.2.2.2"); cached {
		t.Fatal("expected least recently used entry to be evicted")
	}
	if _, _, cached := cache.Get("1.1.1.1"); !cached {
		t.Fatal("expected recently used entry to stay cached")
	}
	if _, _, cached := cache.Get("3.3.3.3"); !cached {
		t.Fatal("expected newest entry to stay cached")
	}
}
