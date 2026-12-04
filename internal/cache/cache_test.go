package cache

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestMountCacheRefreshDiscardsInFlightResult(t *testing.T) {
	cache := Cache[string, string]{ttl: time.Minute, limit: 2}
	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = cache.Load("directory", func() (string, error) {
			close(started)
			<-release
			return "old listing", nil
		})
	}()
	<-started
	cache.Clear()
	close(release)
	<-done

	got, err := cache.Load("directory", func() (string, error) {
		return "new listing", nil
	})
	if err != nil || got != "new listing" {
		t.Fatalf("load after refresh = %q, %v", got, err)
	}
}

func TestMountCacheReusesOnlyUnexpiredEntries(t *testing.T) {
	cache := Cache[string, int]{ttl: time.Minute, limit: 2}
	calls := 0
	fetch := func() (int, error) {
		calls++
		return calls, nil
	}
	_, _ = cache.Load("key", fetch)
	if got, _ := cache.Load("key", fetch); got != 1 || calls != 1 {
		t.Fatalf("warm load = %d with %d fetches", got, calls)
	}
	cache.entries["key"] = cacheEntry[int]{value: 1, until: time.Now().Add(-time.Second)}
	if got, _ := cache.Load("key", fetch); got != 2 || calls != 2 {
		t.Fatalf("expired load = %d with %d fetches", got, calls)
	}

	disabled := Cache[string, int]{}
	_, _ = disabled.Load("key", fetch)
	if got, _ := disabled.Load("key", fetch); got != 4 || calls != 4 {
		t.Fatalf("disabled cache load = %d with %d fetches", got, calls)
	}
}

func TestMountCacheEvictsLeastRecentlyUsedEntry(t *testing.T) {
	cache := New[string, int](time.Minute, 2)
	calls := 0
	fetch := func() (int, error) {
		calls++
		return calls, nil
	}
	_, _ = cache.Load("first", fetch)
	_, _ = cache.Load("second", fetch)
	_, _ = cache.Load("first", fetch)
	_, _ = cache.Load("third", fetch)
	if got, _ := cache.Load("first", fetch); got != 1 {
		t.Fatalf("recently accessed entry = %d, want 1", got)
	}
	if got, _ := cache.Load("second", fetch); got != 4 {
		t.Fatalf("evicted entry after reload = %d, want 4", got)
	}
}

func TestMountCacheCoalescesConcurrentDirectoryLoad(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache := New[string, string](time.Minute, 2)
		release := make(chan struct{})
		fetch := func() (string, error) {
			<-release
			return "listing", nil
		}
		var first, second string
		go func() {
			first, _ = cache.LoadCoalesced(t.Context(), "dir", fetch)
		}()
		synctest.Wait()
		go func() {
			second, _ = cache.LoadCoalesced(t.Context(), "dir", func() (string, error) {
				t.Error("duplicate fetch for the same directory")
				return "", nil
			})
		}()
		synctest.Wait()
		close(release)
		synctest.Wait()
		if first != "listing" || second != first {
			t.Fatalf("concurrent loads returned %q and %q", first, second)
		}

		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := cache.LoadCoalesced(ctx, "dir", fetch); err != context.Canceled {
			t.Fatalf("canceled load returned %v", err)
		}
	})
}
