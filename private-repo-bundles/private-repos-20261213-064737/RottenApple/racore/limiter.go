package racore

import (
	"sync"
	"time"
)

// limiter counts failures per key in a sliding window. It is in memory (one ra-core process);
// SPEC §20 puts rate counters in a hot RedX file, which is the multi-node follow-up.
type limiter struct {
	mu     sync.Mutex
	clock  func() time.Time
	limit  int
	window time.Duration
	fails  map[string][]time.Time
}

func newLimiter(clock func() time.Time, limit int, window time.Duration) *limiter {
	return &limiter{clock: clock, limit: limit, window: window, fails: map[string][]time.Time{}}
}

func (l *limiter) prune(key string) []time.Time {
	now := l.clock()
	cut := now.Add(-l.window)
	f := l.fails[key]
	i := 0
	for i < len(f) && !f[i].After(cut) {
		i++
	}
	f = f[i:]
	if len(f) == 0 {
		delete(l.fails, key)
		return nil
	}
	l.fails[key] = f
	return f
}

// Blocked reports whether key has reached the limit, and how long until it is free.
func (l *limiter) Blocked(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f := l.prune(key)
	if len(f) < l.limit {
		return false, 0
	}
	return true, f[0].Add(l.window).Sub(l.clock())
}

// Fail records a failure.
func (l *limiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prune(key)
	l.fails[key] = append(l.fails[key], l.clock())
}

// Reset clears key.
func (l *limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, key)
}
