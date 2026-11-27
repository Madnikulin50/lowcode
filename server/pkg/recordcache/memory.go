package recordcache

import (
	"sync"
	"time"
)

type (
	memoryEntry struct {
		entry     Entry
		expiresAt time.Time // zero means no expiry
	}

	// memoryBackend is a single-process Backend: entries and generation
	// counters live in process memory. Must not be used with more than
	// one API pod - pods would not see each other's bumps.
	memoryBackend struct {
		mu      sync.RWMutex
		entries map[string]memoryEntry
		gens    map[uint64]uint64
		stop    chan struct{}
	}
)

func NewMemoryBackend() Backend {
	b := &memoryBackend{
		entries: make(map[string]memoryEntry),
		gens:    make(map[uint64]uint64),
		stop:    make(chan struct{}),
	}

	go b.cleanupLoop(time.Minute)

	return b
}

// Stop terminates the cleanup goroutine; cache stays usable.
func (b *memoryBackend) Stop() {
	select {
	case <-b.stop:
	default:
		close(b.stop)
	}
}

func (b *memoryBackend) Get(key string) (Entry, bool) {
	b.mu.RLock()
	e, ok := b.entries[key]
	b.mu.RUnlock()

	if !ok {
		return Entry{}, false
	}

	if !e.expiresAt.IsZero() && time.Now().After(e.expiresAt) {
		b.mu.Lock()
		delete(b.entries, key)
		b.mu.Unlock()
		return Entry{}, false
	}

	return e.entry, true
}

func (b *memoryBackend) Put(key string, e Entry, ttl time.Duration) {
	me := memoryEntry{entry: e}
	if ttl > 0 {
		me.expiresAt = time.Now().Add(ttl)
	}

	b.mu.Lock()
	b.entries[key] = me
	b.mu.Unlock()
}

func (b *memoryBackend) ModuleGeneration(moduleID uint64) uint64 {
	b.mu.RLock()
	defer b.mu.RUnlock()

	return b.gens[moduleID]
}

func (b *memoryBackend) BumpModule(moduleID uint64) {
	b.mu.Lock()
	b.gens[moduleID]++
	b.mu.Unlock()
}

func (b *memoryBackend) cleanupLoop(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			b.deleteExpired()
		case <-b.stop:
			return
		}
	}
}

func (b *memoryBackend) deleteExpired() {
	now := time.Now()

	b.mu.Lock()
	for k, e := range b.entries {
		if !e.expiresAt.IsZero() && now.After(e.expiresAt) {
			delete(b.entries, k)
		}
	}
	b.mu.Unlock()
}
