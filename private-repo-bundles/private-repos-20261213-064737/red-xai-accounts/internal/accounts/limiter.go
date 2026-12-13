package accounts

import (
	"sync"
	"time"
)

// limiter counts events per key in a sliding window (in memory, one process; same as Rotten Apple).
type limiter struct {
	mu     sync.Mutex
	clock  func() time.Time
	limit  int
	window time.Duration
	hits   map[string][]time.Time
}

func newLimiter(clock func() time.Time, limit int, window time.Duration) *limiter {
	return &limiter{clock: clock, limit: limit, window: window, hits: map[string][]time.Time{}}
}

func (l *limiter) prune(key string) []time.Time {
	cut := l.clock().Add(-l.window)
	f := l.hits[key]
	i := 0
	for i < len(f) && !f[i].After(cut) {
		i++
	}
	f = f[i:]
	if len(f) == 0 {
		delete(l.hits, key)
		return nil
	}
	l.hits[key] = f
	return f
}

// Blocked reports whether key reached the limit and the wait until it frees up.
func (l *limiter) Blocked(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f := l.prune(key)
	if len(f) < l.limit {
		return false, 0
	}
	return true, f[0].Add(l.window).Sub(l.clock())
}

// Hit records one event.
func (l *limiter) Hit(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prune(key)
	l.hits[key] = append(l.hits[key], l.clock())
}

// Take records an event unless the key is blocked; false when blocked.
func (l *limiter) Take(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f := l.prune(key)
	if len(f) >= l.limit {
		return false, f[0].Add(l.window).Sub(l.clock())
	}
	l.hits[key] = append(l.hits[key], l.clock())
	return true, 0
}

// Reset clears key.
func (l *limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.hits, key)
}

// RateError is a 429 with the wait in seconds.
type RateError struct {
	*Error
	RetryAfter time.Duration
}

func rateErr(wait time.Duration) *Error {
	e := aerr(429, "rate_limited", "Too many attempts. Wait a little and try again.")
	sec := int(wait.Seconds()) + 1
	e.Field = ""
	retryAfter.Store(e, sec)
	return e
}

// retryAfter remembers Retry-After seconds per error value (read by the HTTP layer).
var retryAfter sync.Map

// RetryAfter returns the Retry-After seconds attached to a rate-limit error.
func RetryAfter(e *Error) int {
	if v, ok := retryAfter.LoadAndDelete(e); ok {
		return v.(int)
	}
	return 60
}
