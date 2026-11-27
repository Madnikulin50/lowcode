package recordcache

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestKeyStability(t *testing.T) {
	// map key order must not affect the hash
	q1 := map[string]any{"query": "a = 1", "sort": "id ASC", "limit": 10}
	q2 := map[string]any{"limit": 10, "sort": "id ASC", "query": "a = 1"}

	k1 := NewKey(KindList, 42, []uint64{3, 1, 2}, q1)
	k2 := NewKey(KindList, 42, []uint64{2, 3, 1}, q2)

	if k1.String() != k2.String() {
		t.Fatalf("same query in different order produced different keys: %q vs %q", k1, k2)
	}

	// role order must not matter, role set must
	k3 := NewKey(KindList, 42, []uint64{2, 1, 3}, q1)
	k4 := NewKey(KindList, 42, []uint64{1, 2, 9}, q1)
	if k1.RolesHash == k4.RolesHash {
		t.Fatal("different role sets produced equal RolesHash")
	}
	if k1.RolesHash != k3.RolesHash {
		t.Fatal("same role set in different order produced different RolesHash")
	}

	// kind, module and query all participate
	if NewKey(KindList, 42, nil, q1).String() == NewKey(KindReport, 42, nil, q1).String() {
		t.Fatal("different kinds produced equal keys")
	}
	if NewKey(KindList, 42, nil, q1).String() == NewKey(KindList, 43, nil, q1).String() {
		t.Fatal("different modules produced equal keys")
	}
	if NewKey(KindList, 42, nil, q1).String() == NewKey(KindList, 42, nil, map[string]any{"query": "a = 2"}).String() {
		t.Fatal("different queries produced equal keys")
	}
}

func TestMemoryBackendExpiry(t *testing.T) {
	b := NewMemoryBackend()
	defer b.(*memoryBackend).Stop()

	b.Put("k", Entry{Gen: 1, Payload: []byte("v")}, 50*time.Millisecond)
	if e, ok := b.Get("k"); !ok || string(e.Payload) != "v" {
		t.Fatal("expected hit right after put")
	}

	time.Sleep(80 * time.Millisecond)
	if _, ok := b.Get("k"); ok {
		t.Fatal("expected entry to expire")
	}

	// no ttl -> no expiry
	b.Put("k2", Entry{Gen: 1}, 0)
	time.Sleep(20 * time.Millisecond)
	if _, ok := b.Get("k2"); !ok {
		t.Fatal("entry without ttl must not expire")
	}
}

func TestGenerationInvalidates(t *testing.T) {
	c := New(Config{Enabled: true, Backend: BackendMemory})

	key := NewKey(KindList, 7, []uint64{1}, map[string]any{"q": 1})

	out, err := c.Do(key, time.Minute, func() ([]byte, error) { return []byte("first"), nil })
	if err != nil || string(out) != "first" {
		t.Fatalf("unexpected first result: %s, %v", out, err)
	}

	// hit before the bump
	out, err = c.Do(key, time.Minute, func() ([]byte, error) { return []byte("second"), nil })
	if err != nil || string(out) != "first" {
		t.Fatalf("expected cached value before bump, got %s", out)
	}

	c.BumpModule(7)

	// miss after the bump
	out, err = c.Do(key, time.Minute, func() ([]byte, error) { return []byte("second"), nil })
	if err != nil || string(out) != "second" {
		t.Fatalf("expected fresh value after bump, got %s", out)
	}
}

func TestDoSingleflight(t *testing.T) {
	c := New(Config{Enabled: true, Backend: BackendMemory})

	key := NewKey(KindList, 7, nil, map[string]any{"q": 1})
	var calls int32

	const n = 20
	wg := sync.WaitGroup{}
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func() {
			defer wg.Done()
			out, err := c.Do(key, time.Minute, func() ([]byte, error) {
				atomic.AddInt32(&calls, 1)
				time.Sleep(30 * time.Millisecond)
				return []byte("v"), nil
			})
			if err != nil || string(out) != "v" {
				t.Errorf("unexpected result: %s, %v", out, err)
			}
		}()
	}
	wg.Wait()

	if calls != 1 {
		t.Fatalf("expected fn to run once, ran %d times", calls)
	}

	// second wave: fully cached, fn must not run
	if _, err := c.Do(key, time.Minute, func() ([]byte, error) {
		atomic.AddInt32(&calls, 1)
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("cached call re-ran fn (calls=%d)", calls)
	}
}

func TestDoErrorNotCached(t *testing.T) {
	c := New(Config{Enabled: true, Backend: BackendMemory})
	key := NewKey(KindList, 7, nil, map[string]any{"q": 1})

	sentinel := errors.New("boom")
	if _, err := c.Do(key, time.Minute, func() ([]byte, error) { return nil, sentinel }); err != sentinel {
		t.Fatalf("expected sentinel error, got %v", err)
	}

	// error results must not populate the cache
	var calls int32
	if _, err := c.Do(key, time.Minute, func() ([]byte, error) {
		atomic.AddInt32(&calls, 1)
		return []byte("ok"), nil
	}); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("fn should have run after failed attempt, ran %d times", calls)
	}
}

func TestGetPut(t *testing.T) {
	c := New(Config{Enabled: true, Backend: BackendMemory})
	key := NewKey(KindList, 7, nil, map[string]any{"q": 1})

	if _, _, ok := c.Get(key); ok {
		t.Fatal("expected miss on empty cache")
	}

	c.Put(key, []byte("v"), time.Minute)

	e, gen, ok := c.Get(key)
	if !ok || string(e.Payload) != "v" {
		t.Fatalf("expected hit after put, got ok=%v payload=%q", ok, e.Payload)
	}
	if e.Gen != gen {
		t.Fatalf("fresh entry must carry current generation (entry=%d current=%d)", e.Gen, gen)
	}

	c.BumpModule(7)
	if _, gen2, ok := c.Get(key); !ok || gen2 == gen {
		t.Fatalf("bump must change the module generation (ok=%v gen before=%d after=%d)", ok, gen, gen2)
	}
}

func TestDisabled(t *testing.T) {
	c := New(Config{Enabled: false})

	if c.Enabled() {
		t.Fatal("cache with Enabled=false must be disabled")
	}

	key := NewKey(KindList, 7, nil, map[string]any{"q": 1})
	var calls int32
	for i := 0; i < 3; i++ {
		if _, err := c.Do(key, time.Minute, func() ([]byte, error) {
			atomic.AddInt32(&calls, 1)
			return []byte("v"), nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 3 {
		t.Fatalf("disabled cache must not memoize, fn ran %d times", calls)
	}

	// must not panic
	c.BumpModule(7)
	c.Put(key, []byte("v"), time.Minute)
	if _, _, ok := c.Get(key); ok {
		t.Fatal("disabled cache must not store")
	}
}

func TestNewUnsupportedBackendFailsSafe(t *testing.T) {
	c := New(Config{Enabled: true, Backend: BackendRedis})
	if c.Enabled() {
		t.Fatal("redis backend before its implementation must fail safe to disabled")
	}

	c = New(Config{Enabled: true, Backend: "bogus"})
	if c.Enabled() {
		t.Fatal("unknown backend must fail safe to disabled")
	}
}

func TestConfigFromEnv(t *testing.T) {
	t.Setenv("RECORD_CACHE_ENABLED", "true")
	t.Setenv("RECORD_CACHE_BACKEND", "memory")
	t.Setenv("RECORD_CACHE_LIST_TTL", "30s")

	cfg := ConfigFromEnv()
	if !cfg.Enabled || cfg.Backend != BackendMemory || cfg.ListTTL != 30*time.Second {
		t.Fatalf("unexpected config from env: %+v", cfg)
	}
	if cfg.ReportTTL != 5*time.Minute || cfg.DefsTTL != 5*time.Minute {
		t.Fatalf("unexpected default TTLs: %+v", cfg)
	}
}
