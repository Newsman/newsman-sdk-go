package newsman

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"
)

// RateLimiter paces the API calls on the client side, so that NewsMAN's limits are not hit.
//
// Acquire is called before every API call, retries included. It returns when the call may be
// sent (it may wait first), the context's error when the context ends while it waits, or an
// *APIError of kind KindRateLimit with Status 0 when the call would have to wait longer than
// the limiter accepts.
type RateLimiter interface {
	Acquire(ctx context.Context, operation string) error
}

// SlidingWindow is the arithmetic of a limiter, without the waiting: who writes a limiter over a
// shared store (Redis, a database) can reuse the messages and the limits.
type SlidingWindow struct {
	// Share is the part of every limit this limiter may use, above 0 and up to 1.
	Share float64
	// MaxWait is the longest wait before one call; a longer one is refused.
	MaxWait time.Duration
}

// NewSlidingWindow checks the share and the longest wait.
func NewSlidingWindow(share float64, maxWait time.Duration) (SlidingWindow, error) {
	if !(share > 0 && share <= 1) {
		return SlidingWindow{}, invalidArgument("The share of the rate limits must be above 0 and at most 1.")
	}
	if maxWait < 0 {
		return SlidingWindow{}, invalidArgument("The longest wait cannot be negative.")
	}
	return SlidingWindow{Share: share, MaxWait: maxWait}, nil
}

// Allowed is how many calls per window this limiter lets through.
func (w SlidingWindow) Allowed(limit RateLimit) int {
	return max(1, int(math.Floor(float64(limit.Calls)*w.Share)))
}

// Reserve books the next call. calls are the times of the calls already booked for the bucket,
// oldest first. It returns the calls to store for the bucket and how long to wait before
// sending, or an *APIError when the wait would be longer than MaxWait.
func (w SlidingWindow) Reserve(calls []time.Time, limit RateLimit, operation string, now time.Time) ([]time.Time, time.Duration, error) {
	allowed := w.Allowed(limit)
	window := time.Duration(limit.Seconds) * time.Second
	kept := calls[:0:0]
	for _, moment := range calls {
		if moment.After(now.Add(-window)) {
			kept = append(kept, moment)
		}
	}
	var wait time.Duration
	if len(kept) >= allowed {
		// The oldest call that still has to leave the window before one more fits.
		wait = max(kept[len(kept)-allowed].Add(window).Sub(now), 0)
		if wait > w.MaxWait {
			who := operation
			if limit.Bucket == "account" {
				who = "the account"
			}
			return calls, 0, &APIError{
				Message: fmt.Sprintf("Client-side rate limit: %s allows %d calls per %d seconds here; the next call is possible in %d seconds.",
					who, allowed, limit.Seconds, int(math.Ceil(wait.Seconds()))),
				Code: CodeRateLimit, Operation: operation, Status: 0, Kind: KindRateLimit,
			}
		}
	}
	return append(kept, now.Add(wait)), wait, nil
}

// MemoryRateLimiter is a rate limiter that lives in the memory of the current process.
//
// It knows the account limit and the per-operation limits of the NewsMAN spec and waits before
// a call that would pass one of them. It suits a long-running job that makes all the calls of
// the account, and is safe for use by many goroutines. It knows nothing of the calls other
// processes make (several servers, queue workers): give it a share below 1 then, or write a
// RateLimiter over a shared store with SlidingWindow.
//
//	limiter, _ := newsman.NewMemoryRateLimiter(0.8, 2*time.Minute)
//	client, err := newsman.New(token, newsman.WithRateLimiter(limiter))
type MemoryRateLimiter struct {
	window SlidingWindow
	mu     sync.Mutex
	calls  map[string][]time.Time
	now    func() time.Time
	sleep  func(ctx context.Context, d time.Duration) error
}

// NewMemoryRateLimiter makes an in-memory limiter. share is the part of every limit this
// process may use (above 0, up to 1); maxWait the longest wait before one call (default
// choice: 2 minutes), a longer one is refused.
func NewMemoryRateLimiter(share float64, maxWait time.Duration) (*MemoryRateLimiter, error) {
	w, err := NewSlidingWindow(share, maxWait)
	if err != nil {
		return nil, err
	}
	return &MemoryRateLimiter{window: w, calls: map[string][]time.Time{}, now: time.Now, sleep: sleepContext}, nil
}

// WithClock replaces the clock and the wait, for tests. It returns the limiter.
func (l *MemoryRateLimiter) WithClock(now func() time.Time, sleep func(ctx context.Context, d time.Duration) error) *MemoryRateLimiter {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now != nil {
		l.now = now
	}
	if sleep != nil {
		l.sleep = sleep
	}
	return l
}

// Acquire implements RateLimiter.
func (l *MemoryRateLimiter) Acquire(ctx context.Context, operation string) error {
	limit := OperationRateLimit(operation)
	if limit == nil {
		return nil
	}
	l.mu.Lock()
	calls, wait, err := l.window.Reserve(l.calls[limit.Bucket], *limit, operation, l.now())
	l.calls[limit.Bucket] = calls
	sleep := l.sleep
	l.mu.Unlock()
	if err != nil {
		return err
	}
	if wait > 0 {
		return sleep(ctx, wait)
	}
	return nil
}
