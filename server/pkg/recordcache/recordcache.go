// Package recordcache is a caching layer for compose record reads (lists,
// reports, charts; reads by ID come later) with generation-based invalidation.
//
// Every module has a monotonically increasing generation counter. Any
// successful write to the module (create/update/delete/undelete, bulk,
// iterator, synthetic) bumps it. Cached entries store the generation at
// the time of the read and are valid only while Entry.Gen equals the
// module's current generation, so stale entries expire on their own -
// there is no key enumeration on invalidation and read-your-writes holds
// as long as writes bump the counter after the DAL update succeeds.
//
// Counters live in the cache backend (in-process map for the memory
// backend, INCR in Redis for the redis backend) rather than in the
// database: DAL writes and store.Tx run on separate connections, and a
// backend-side counter keeps generation checks free of extra SQL in
// single-pod deployments. A missed bump (crash between the write and the
// bump) is bounded by the entry TTL, which is why TTLs are mandatory.
//
// A memory backend must only be used with a single API pod; with multiple
// pods the redis backend is required so every pod sees the others' bumps.
package recordcache

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sync/singleflight"
)

const (
	BackendMemory = "memory"
	BackendRedis  = "redis"

	KindList   = "list"
	KindReport = "report"
	KindChart  = "chart"
	KindRecord = "record"
)

type (
	// Config controls the cache; zero value disables it.
	Config struct {
		Enabled bool
		Backend string // BackendMemory or BackendRedis

		ListTTL   time.Duration // safety net for missed bumps, not a freshness mechanism
		ReportTTL time.Duration
		DefsTTL   time.Duration
	}

	// Key identifies a cached read. RolesHash isolates permission-filtered
	// results between users; QueryHash is the canonical serialization of
	// the query (filter, sort, paging, prefilter context).
	Key struct {
		Kind      string
		ModuleID  uint64
		RolesHash string
		QueryHash string
	}

	Entry struct {
		Gen      uint64 // module generation at read time; entry is valid only while equal to the current one
		Payload  []byte
		CachedAt time.Time
	}

	// Backend stores entries and module generation counters.
	Backend interface {
		Get(key string) (Entry, bool)
		Put(key string, e Entry, ttl time.Duration)
		ModuleGeneration(moduleID uint64) uint64
		BumpModule(moduleID uint64)
	}

	Cache struct {
		cfg Config
		b   Backend
		sf  singleflight.Group
	}
)

func (k Key) String() string {
	return strings.Join([]string{
		k.Kind,
		strconv.FormatUint(k.ModuleID, 10),
		k.RolesHash,
		k.QueryHash,
	}, "|")
}

// NewKey builds a key for the given query; roles must be the caller's
// role IDs, query is serialized canonically (JSON map keys are sorted by
// encoding/json, so semantically identical queries hash equally).
func NewKey(kind string, moduleID uint64, roles []uint64, query any) Key {
	return Key{
		Kind:      kind,
		ModuleID:  moduleID,
		RolesHash: rolesHash(roles),
		QueryHash: queryHash(query),
	}
}

func rolesHash(roles []uint64) string {
	sorted := make([]uint64, len(roles))
	copy(sorted, roles)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })

	parts := make([]string, len(sorted))
	for i, r := range sorted {
		parts[i] = strconv.FormatUint(r, 10)
	}

	sum := sha1.Sum([]byte(strings.Join(parts, ",")))
	return hex.EncodeToString(sum[:])
}

func queryHash(query any) string {
	// encoding/json sorts map keys, giving a canonical form;
	// slices (sort expressions, query AST) keep their order, which is semantic
	buf, err := json.Marshal(query)
	if err != nil {
		// unserializable query: make the hash unique per value rather than panicking
		sum := sha1.Sum([]byte(fmt.Sprintf("%#v", query)))
		return hex.EncodeToString(sum[:])
	}

	sum := sha1.Sum(buf)
	return hex.EncodeToString(sum[:])
}

// New builds a cache from cfg. Fail-safe: an unsupported backend
// (redis before its implementation lands) yields a disabled cache,
// never a silently weaker one.
func New(cfg Config) *Cache {
	if !cfg.Enabled {
		return &Cache{cfg: cfg}
	}

	switch cfg.Backend {
	case "", BackendMemory:
		cfg.Backend = BackendMemory
		return &Cache{cfg: cfg, b: NewMemoryBackend()}
	case BackendRedis:
		log.Printf("recordcache: backend %q is not implemented yet; caching disabled", BackendRedis)
		return &Cache{cfg: Config{}}
	default:
		log.Printf("recordcache: unknown backend %q; caching disabled", cfg.Backend)
		return &Cache{cfg: Config{}}
	}
}

func (c *Cache) Enabled() bool {
	return c.cfg.Enabled && c.b != nil
}

func (c *Cache) Config() Config {
	return c.cfg
}

// Get returns the entry stored under key together with the module's
// current generation. The caller must treat the entry as a hit only when
// entry.Gen == gen.
func (c *Cache) Get(key Key) (Entry, uint64, bool) {
	if !c.Enabled() {
		return Entry{}, 0, false
	}

	e, ok := c.b.Get(key.String())
	if !ok {
		return Entry{}, 0, false
	}

	return e, c.b.ModuleGeneration(key.ModuleID), true
}

// Put stores payload under key, stamped with the module's current
// generation. Prefer Do, which avoids gen/time-of-read races.
func (c *Cache) Put(key Key, payload []byte, ttl time.Duration) {
	if !c.Enabled() {
		return
	}

	c.b.Put(key.String(), Entry{
		Gen:      c.b.ModuleGeneration(key.ModuleID),
		Payload:  payload,
		CachedAt: time.Now(),
	}, ttl)
}

// Do returns the cached payload for key, running fn to produce (and
// store) it on a miss. Concurrent calls with the same key collapse into a
// single fn execution. The generation is captured before fn runs and the
// entry is stamped with it, so an entry never claims to include writes
// that landed while the query was executing.
func (c *Cache) Do(key Key, ttl time.Duration, fn func() ([]byte, error)) ([]byte, error) {
	if !c.Enabled() {
		return fn()
	}

	gen := c.b.ModuleGeneration(key.ModuleID)

	if e, ok := c.b.Get(key.String()); ok && e.Gen == gen {
		return e.Payload, nil
	}

	out, err, _ := c.sf.Do(key.String(), func() (any, error) {
		// double-check inside the flight slot: another goroutine may have filled it
		if e, ok := c.b.Get(key.String()); ok && e.Gen == gen {
			return e.Payload, nil
		}

		payload, err := fn()
		if err != nil {
			return nil, err
		}

		c.b.Put(key.String(), Entry{
			Gen:      gen,
			Payload:  payload,
			CachedAt: time.Now(),
		}, ttl)

		return payload, nil
	})
	if err != nil {
		return nil, err
	}

	return out.([]byte), nil
}

// BumpModule invalidates cached reads of the module after a successful
// write. Best-effort by contract: a missed bump only extends staleness
// until the entry TTL expires.
func (c *Cache) BumpModule(moduleID uint64) {
	if !c.Enabled() {
		return
	}

	c.b.BumpModule(moduleID)
}

func (c *Cache) ModuleGeneration(moduleID uint64) uint64 {
	if !c.Enabled() {
		return 0
	}

	return c.b.ModuleGeneration(moduleID)
}

// ConfigFromEnv reads configuration from the environment.
//
//	RECORD_CACHE_ENABLED    - master switch, default false
//	RECORD_CACHE_BACKEND    - memory (default) | redis (multi-pod)
//	RECORD_CACHE_LIST_TTL   - default 60s
//	RECORD_CACHE_REPORT_TTL - default 5m
//	RECORD_CACHE_DEFS_TTL   - default 5m
func ConfigFromEnv() Config {
	enabled, _ := strconv.ParseBool(os.Getenv("RECORD_CACHE_ENABLED"))

	backend := os.Getenv("RECORD_CACHE_BACKEND")
	if backend == "" {
		backend = BackendMemory
	}

	return Config{
		Enabled:   enabled,
		Backend:   backend,
		ListTTL:   envDuration("RECORD_CACHE_LIST_TTL", time.Minute),
		ReportTTL: envDuration("RECORD_CACHE_REPORT_TTL", 5*time.Minute),
		DefsTTL:   envDuration("RECORD_CACHE_DEFS_TTL", 5*time.Minute),
	}
}

func envDuration(name string, def time.Duration) time.Duration {
	if v := os.Getenv(name); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}

	return def
}
