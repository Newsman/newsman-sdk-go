package newsman

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeClock struct {
	mu    sync.Mutex
	now   time.Time
	waits []time.Duration
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *fakeClock) Sleep(_ context.Context, d time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.waits = append(c.waits, d)
	c.now = c.now.Add(d)
	return nil
}

func limiter(t *testing.T, share float64, maxWait time.Duration) (*MemoryRateLimiter, *fakeClock) {
	t.Helper()
	l, err := NewMemoryRateLimiter(share, maxWait)
	if err != nil {
		t.Fatal(err)
	}
	clock := &fakeClock{now: time.Unix(1_000_000, 0)}
	return l.WithClock(clock.Now, clock.Sleep), clock
}

func TestLetsTheCallsOfALimitedMethodThroughThenWaitsForTheWindow(t *testing.T) {
	l, clock := limiter(t, 1, 2*time.Hour)
	for i := 0; i < 30; i++ {
		if err := l.Acquire(bg, "import.jsonl"); err != nil || len(clock.waits) != 0 {
			t.Fatal(i, err)
		}
	}
	// import.csvfile shares the bucket of the imports.
	if err := l.Acquire(bg, "import.csvfile"); err != nil || len(clock.waits) != 1 || clock.waits[0] != time.Hour {
		t.Fatal(err, clock.waits)
	}
}

func TestDoesNotWaitForExemptOperationsOrOtherBuckets(t *testing.T) {
	l, clock := limiter(t, 1, time.Hour)
	for i := 0; i < 30; i++ {
		l.Acquire(bg, "import.jsonl")
	}
	for i := 0; i < 2000; i++ {
		if err := l.Acquire(bg, "remarketing.clearCart"); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Acquire(bg, "list.all"); err != nil || len(clock.waits) != 0 {
		t.Fatal(err, clock.waits)
	}
	if OperationRateLimit("remarketing.clearCart") != nil {
		t.Fatal("exempt")
	}
	if r := OperationRateLimit("foo.unknown"); r == nil || *r != accountRateLimit {
		t.Fatal(r)
	}
}

func TestTheOrderBatchesShareALimitOfThirtyCallsAMinute(t *testing.T) {
	want := RateLimit{Bucket: "remarketing.saveOrders,remarketing.saveOrdersFromXML", Calls: 30, Seconds: 60}
	for _, id := range []string{"remarketing.saveOrders", "remarketing.saveOrdersFromXML"} {
		if r := OperationRateLimit(id); r == nil || *r != want {
			t.Fatal(id, r)
		}
	}
}

func TestRefusesAWaitLongerThanTheLongestItAcceptsAndDoesNotCountIt(t *testing.T) {
	l, clock := limiter(t, 0.5, time.Minute)
	for i := 0; i < 15; i++ {
		l.Acquire(bg, "import.jsonl")
	}
	err := l.Acquire(bg, "import.jsonl")
	var ae *APIError
	if !errors.As(err, &ae) || !ae.IsClientSide() || !strings.Contains(ae.Message, "import.jsonl allows 15 calls per 3600 seconds here; the next call is possible in 3600 seconds") {
		t.Fatal(err)
	}
	clock.now = clock.now.Add(time.Hour)
	if err := l.Acquire(bg, "import.jsonl"); err != nil {
		t.Fatal("the refused call was counted", err)
	}
	l2, _ := limiter(t, 0.001, 0)
	l2.Acquire(bg, "list.all")
	err = l2.Acquire(bg, "list.all")
	if !errors.As(err, &ae) || !strings.Contains(ae.Message, "the account allows 1 calls per 60 seconds") {
		t.Fatal("at least one call, and the account named", err)
	}
}

func TestBooksALaterTurnForEachCallThatComesWhileOthersWait(t *testing.T) {
	w, _ := NewSlidingWindow(1, time.Hour)
	limit := RateLimit{Bucket: "b", Calls: 2, Seconds: 10}
	now := time.Unix(100, 0)
	var calls []time.Time
	var waits []time.Duration
	for i := 0; i < 5; i++ {
		var wait time.Duration
		var err error
		calls, wait, err = w.Reserve(calls, limit, "x.y", now)
		if err != nil {
			t.Fatal(err)
		}
		waits = append(waits, wait)
	}
	want := []time.Duration{0, 0, 10 * time.Second, 10 * time.Second, 20 * time.Second}
	for i := range want {
		if waits[i] != want[i] {
			t.Fatal(waits)
		}
	}
	// The window forgets calls older than itself and does not change the list it is given.
	old := []time.Time{time.Unix(0, 0), time.Unix(1, 0)}
	kept, wait, _ := w.Reserve(old, limit, "x.y", now)
	if wait != 0 || len(kept) != 1 || len(old) != 2 || !old[0].Equal(time.Unix(0, 0)) {
		t.Fatal(kept, old)
	}
}

func TestIsSafeToShareBetweenGoroutines(t *testing.T) {
	l, clock := limiter(t, 1, 10*time.Hour)
	// Time stands still here: every call after the thirtieth has to wait.
	var mu sync.Mutex
	var waits []time.Duration
	l.WithClock(nil, func(_ context.Context, d time.Duration) error {
		mu.Lock()
		defer mu.Unlock()
		waits = append(waits, d)
		return nil
	})
	var wg sync.WaitGroup
	for i := 0; i < 60; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); l.Acquire(bg, "import.jsonl") }()
	}
	wg.Wait()
	if len(waits) != 30 || len(clock.waits) != 0 {
		t.Fatal(len(waits))
	}
}

func TestRefusesTheShareAndANegativeWait(t *testing.T) {
	for _, s := range []float64{0, -1, 1.01} {
		if _, err := NewMemoryRateLimiter(s, time.Minute); err == nil {
			t.Fatal(s)
		}
	}
	if _, err := NewMemoryRateLimiter(1, -1); err == nil {
		t.Fatal("negative wait")
	}
}

func TestIsAskedBeforeEveryAttemptAndAClientSendsNothingWhenItRefuses(t *testing.T) {
	var asked []string
	refuse := false
	l := rateLimiterFunc(func(_ context.Context, op string) error {
		asked = append(asked, op)
		if refuse {
			return &APIError{Message: "no", Code: 15, Operation: op, Kind: KindRateLimit}
		}
		return nil
	})
	c, api := newTestClient(t, WithRateLimiter(l))
	api.fail(broken).reply(200, "1")
	c.List.All(bg)
	if len(asked) != 2 || api.count() != 2 {
		t.Fatal(asked)
	}
	refuse = true
	if _, err := c.List.All(bg); err == nil || api.count() != 2 {
		t.Fatal("sent")
	}
}

type rateLimiterFunc func(context.Context, string) error

func (f rateLimiterFunc) Acquire(ctx context.Context, op string) error { return f(ctx, op) }
