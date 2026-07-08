package worktree

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestListCache_MemoizesWithinTTL(t *testing.T) {
	t.Parallel()
	var loads int32
	c := NewListCache[int](time.Minute, nil)
	load := func() (int, error) { atomic.AddInt32(&loads, 1); return 42, nil }

	for i := 0; i < 5; i++ {
		v, err := c.Get("repo", load)
		if err != nil || v != 42 {
			t.Fatalf("get: %v %v", v, err)
		}
	}
	if loads != 1 {
		t.Fatalf("expected 1 load within TTL, got %d", loads)
	}
}

func TestListCache_TTLExpiry(t *testing.T) {
	t.Parallel()
	now := time.Unix(1000, 0)
	c := NewListCache[int](10*time.Second, func() time.Time { return now })
	var loads int32
	load := func() (int, error) { atomic.AddInt32(&loads, 1); return 1, nil }

	_, _ = c.Get("r", load)
	now = now.Add(5 * time.Second) // within TTL
	_, _ = c.Get("r", load)
	if loads != 1 {
		t.Fatalf("within TTL should not reload, loads=%d", loads)
	}
	now = now.Add(20 * time.Second) // past TTL
	_, _ = c.Get("r", load)
	if loads != 2 {
		t.Fatalf("past TTL should reload, loads=%d", loads)
	}
}

func TestListCache_InvalidateForcesReload(t *testing.T) {
	t.Parallel()
	c := NewListCache[int](time.Minute, nil)
	var loads int32
	load := func() (int, error) { atomic.AddInt32(&loads, 1); return 1, nil }
	_, _ = c.Get("r", load)
	c.Invalidate("r")
	_, _ = c.Get("r", load)
	if loads != 2 {
		t.Fatalf("invalidate should force reload, loads=%d", loads)
	}
}

func TestListCache_ErrorNotCached(t *testing.T) {
	t.Parallel()
	c := NewListCache[int](time.Minute, nil)
	boom := errors.New("boom")
	if _, err := c.Get("r", func() (int, error) { return 0, boom }); !errors.Is(err, boom) {
		t.Fatalf("error should propagate, got %v", err)
	}
	// A subsequent successful load should populate (error wasn't cached).
	v, err := c.Get("r", func() (int, error) { return 7, nil })
	if err != nil || v != 7 {
		t.Fatalf("error must not be cached: %v %v", v, err)
	}
}

func TestListCache_Concurrent(t *testing.T) {
	t.Parallel()
	c := NewListCache[int](time.Minute, nil)
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = c.Get("r", func() (int, error) { return 1, nil }) }()
	}
	wg.Wait()
}
