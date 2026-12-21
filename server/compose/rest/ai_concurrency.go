package rest

import (
	"context"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/madnikulin50/lowcode/server/pkg/llmpool"
)

// aiLimiter — динамический ограничитель одновременных генераций на процесс.
//
// В отличие от фиксированного chan semaphore, ёмкость вычисляется при каждом
// захвате слота: если AI_RESPONSES_CONCURRENCY задан явно — берётся он, иначе
// ёмкость подстраивается под сумму MaxInFlight активного пула (для серверов
// без лимита учитывается по 2 слота, минимум 2). Поэтому изменения пула через
// UI/БД применяются без перезапуска процесса.
type aiLimiter struct {
	mu       sync.Mutex
	inUse    int
	notifyCh chan struct{}
}

var defaultAILimiter = newAILimiter()

func newAILimiter() *aiLimiter {
	return &aiLimiter{notifyCh: make(chan struct{})}
}

func aiResponsesConcurrencyCapacity() int {
	if v := strings.TrimSpace(os.Getenv("AI_RESPONSES_CONCURRENCY")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	if llmpool.Default.HasEnabledServers() {
		sum := 0
		for _, s := range llmpool.Default.Snapshot().Servers {
			if !s.Enabled {
				continue
			}
			if s.MaxInFlight > 0 {
				sum += s.MaxInFlight
			} else {
				sum += 2
			}
		}
		if sum > 0 {
			return sum
		}
	}
	return 2
}

func (l *aiLimiter) Capacity() int {
	return aiResponsesConcurrencyCapacity()
}

func (l *aiLimiter) Stats() (inUse, capacity int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.inUse, l.Capacity()
}

func (l *aiLimiter) Acquire(ctx context.Context) error {
	for {
		l.mu.Lock()
		if l.inUse < l.Capacity() {
			l.inUse++
			l.mu.Unlock()
			return nil
		}
		ch := l.notifyCh
		l.mu.Unlock()

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
		}
	}
}

func (l *aiLimiter) Release() {
	l.mu.Lock()
	if l.inUse > 0 {
		l.inUse--
	}
	close(l.notifyCh)
	l.notifyCh = make(chan struct{})
	l.mu.Unlock()
}
