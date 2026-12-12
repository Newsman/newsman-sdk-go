package newsman

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// sleeps records the waits of a client instead of waiting.
type sleeps struct{ waits []time.Duration }

func (s *sleeps) sleep(ctx context.Context, d time.Duration) error {
	s.waits = append(s.waits, d)
	return ctx.Err()
}

func retryClient(t *testing.T, opts ...Option) (*Client, *fakeAPI, *sleeps) {
	t.Helper()
	s := &sleeps{}
	c, api := newTestClient(t, append([]Option{WithSleep(s.sleep)}, opts...)...)
	c.cfg.random = func() float64 { return 0 }
	return c, api, s
}

var (
	refused = &TransportError{Message: "refused", Code: "CONNECT", ConnectionFailed: true}
	broken  = &TransportError{Message: "connection reset"}
	slow    = &TransportError{Message: "no answer", Code: "TIMEOUT", TimedOut: true}
)

const serverError = `{"err":true,"code":500,"message":"Internal error"}`

func TestTriesAReadAgainTwiceThenSucceedsWaitingLongerEachTime(t *testing.T) {
	c, api, s := retryClient(t)
	api.fail(broken).reply(200, serverError).reply(200, "[1]")
	r, err := c.List.All(bg)
	if err != nil || string(r.Raw()) != "[1]" || api.count() != 3 {
		t.Fatal(err, api.count())
	}
	if len(s.waits) != 2 || s.waits[0] != 500*time.Millisecond || s.waits[1] != time.Second {
		t.Fatal(s.waits)
	}
}

func TestWaitsUpToAQuarterMoreByChance(t *testing.T) {
	c, api, s := retryClient(t, WithRetryDelay(time.Second))
	c.cfg.random = func() float64 { return 0.999 }
	api.fail(broken).reply(200, "1")
	c.List.All(bg)
	if s.waits[0] < time.Second || s.waits[0] > 1250*time.Millisecond {
		t.Fatal(s.waits)
	}
}

func TestGivesUpAReadAfterTheMaximumOfRetriesWithTheLastFailure(t *testing.T) {
	c, api, _ := retryClient(t)
	api.fail(broken).fail(broken).fail(slow)
	_, err := c.List.All(bg)
	if err != slow || api.count() != 3 {
		t.Fatal(err, api.count())
	}
	c, api, _ = retryClient(t, WithMaxRetries(5))
	api.fail(broken)
	c.List.All(bg)
	if api.count() != 6 {
		t.Fatal(api.count())
	}
}

func TestTriesAReadAgainAfterA5xxAnswerThatIsNotJSON(t *testing.T) {
	c, api, _ := retryClient(t)
	api.reply(502, "<html>Bad gateway</html>").reply(200, "1")
	if _, err := c.List.All(bg); err != nil || api.count() != 2 {
		t.Fatal(err)
	}
	// A 4xx page is a mistake of the caller: not asked for again, even for a read.
	c, api, _ = retryClient(t)
	api.reply(404, "<html>Not found</html>")
	_, err := c.List.All(bg)
	var ie *InvalidResponseError
	if !errors.As(err, &ie) || ie.Status != 404 || api.count() != 1 {
		t.Fatal(err)
	}
}

func TestSendsTheSameRequestAgain(t *testing.T) {
	c, api, _ := retryClient(t)
	api.fail(broken).reply(200, "1")
	c.Call(bg, "subscriber.getByEmail", Params{"list_id": 1, "email": "a@b.c"})
	if api.requests[0] != api.requests[1] {
		t.Fatal("a new request was built")
	}
}

func TestAWriteIsTriedAgainOnlyWhenNothingWasSent(t *testing.T) {
	for _, failure := range []error{broken, slow} {
		c, api, _ := retryClient(t)
		api.fail(failure)
		if _, err := c.Call(bg, "subscriber.saveSubscribe", Params{"list_id": 1}); err != failure || api.count() != 1 {
			t.Fatalf("%v retried", failure)
		}
	}
	c, api, _ := retryClient(t)
	api.reply(200, serverError)
	if c.Call(bg, "subscriber.saveSubscribe", Params{"list_id": 1}); api.count() != 1 {
		t.Fatal("a server error of a write was retried")
	}
	notInTime := &TransportError{Message: "no connection", Code: "TIMEOUT", TimedOut: true, ConnectionFailed: true}
	for _, failure := range []error{refused, notInTime} {
		c, api, _ = retryClient(t)
		api.fail(failure).reply(200, "1")
		if _, err := c.Call(bg, "subscriber.saveSubscribe", Params{"list_id": 1}); err != nil || api.count() != 2 {
			t.Fatalf("%v: %v", failure, err)
		}
	}
	// An operation it does not know is not a read.
	c, api, _ = retryClient(t)
	api.fail(broken)
	if c.Call(bg, "foo.getBar", nil); api.count() != 1 {
		t.Fatal("unknown operation retried")
	}
}

func TestDoesNotTryAgainAfterAnAPIErrorOrBadInput(t *testing.T) {
	c, api, _ := retryClient(t)
	api.reply(400, `{"err":true,"code":404,"message":"Unknown method"}`)
	c.List.All(bg)
	if api.count() != 1 {
		t.Fatal(api.count())
	}
	c, api, _ = retryClient(t, WithMaxRetries(0))
	api.fail(broken)
	c.List.All(bg)
	if api.count() != 1 {
		t.Fatal("retries off")
	}
}

const accountLimit = `{"err":true,"code":15,"message":"Api usage limit exceeded. Max 1000 calls / 60 seconds allowed."}`
const methodLimit = `{"err":true,"code":15,"message":"Api usage limit exceeded. For method import.csv max 30 calls / hour are allowed."}`

func TestTheRateLimitWait(t *testing.T) {
	c, api, s := retryClient(t)
	api.reply(400, accountLimit)
	_, err := c.List.All(bg)
	if !errors.Is(err, ErrRateLimit) || api.count() != 1 || len(s.waits) != 0 {
		t.Fatal("waited unasked", err)
	}

	c, api, s = retryClient(t, WithWaitOnRateLimit())
	api.reply(400, accountLimit).fail(broken).fail(broken).reply(200, "1")
	if _, err := c.List.All(bg); err != nil || api.count() != 4 {
		t.Fatal("the wait used up the retries", err)
	}
	if s.waits[0] != 61*time.Second {
		t.Fatal(s.waits)
	}

	c, api, _ = retryClient(t, WithWaitOnRateLimit())
	api.reply(400, accountLimit)
	if c.List.All(bg); api.count() != 2 {
		t.Fatal("waits more than once", api.count())
	}

	c, api, _ = retryClient(t, WithWaitOnRateLimit())
	api.reply(400, methodLimit)
	_, err = c.Call(bg, "import.csvfile", Params{})
	var ae *APIError
	if !errors.As(err, &ae) || !ae.IsMethodLimit() || api.count() != 1 {
		t.Fatal("waited for a method limit")
	}
}

func TestNeverWaitsForACallItsOwnRateLimiterRefused(t *testing.T) {
	limiter, _ := NewMemoryRateLimiter(1, 0)
	c, api, s := retryClient(t, WithWaitOnRateLimit(), WithRateLimiter(limiter))
	for i := 0; i < 30; i++ {
		if _, err := c.Call(bg, "import.csvfile", Params{}); err != nil {
			t.Fatal(i, err)
		}
	}
	_, err := c.Call(bg, "import.csvfile", Params{})
	var ae *APIError
	if !errors.As(err, &ae) || !ae.IsClientSide() || api.count() != 30 || len(s.waits) != 0 {
		t.Fatal(err, api.count())
	}
	if !strings.Contains(ae.Message, "import.csvfile allows 30 calls per 3600 seconds here") {
		t.Fatal(ae.Message)
	}
}

func TestTriesACSVReadAgain(t *testing.T) {
	c, api, _ := retryClient(t)
	api.fail(broken).replyCSV("a\n")
	text, err := c.CallCSV(bg, "download.subscribed", Params{"list_id": 1})
	if err != nil || text != "a\n" || api.count() != 2 {
		t.Fatal(err)
	}
}

func TestACancelledContextIsNotSentAgainAndStopsTheWait(t *testing.T) {
	ctx, cancel := context.WithCancel(bg)
	c, api := newTestClient(t, WithSleep(sleepContext), WithRetryDelay(time.Hour))
	api.replies = append(api.replies, func(*HTTPRequest) (*HTTPResponse, error) {
		cancel()
		return nil, &TransportError{Message: "stopped", Code: "CANCELED", Err: context.Canceled}
	})
	_, err := c.List.All(ctx)
	if !errors.Is(err, context.Canceled) || api.count() != 1 {
		t.Fatal(err, api.count())
	}

	ctx, cancel = context.WithTimeout(bg, 20*time.Millisecond)
	defer cancel()
	c, api = newTestClient(t, WithSleep(sleepContext), WithRetryDelay(time.Hour))
	api.fail(broken)
	started := time.Now()
	_, err = c.List.All(ctx)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 5*time.Second {
		t.Fatal(err)
	}
}

func TestTheLog(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	c, api, _ := retryClient(t, WithLogger(logger))
	api.reply(200, `"secret answer"`).
		reply(400, `{"err":true,"code":404,"message":"Unknown method"}`).
		fail(broken).reply(200, "1").
		reply(200, "not json")
	c.Call(bg, "subscriber.getByEmail", Params{"list_id": 1, "email": "hidden@newsman.dev"})
	c.Call(bg, "subscriber.getByEmail", Params{"list_id": 1, "email": "hidden@newsman.dev"})
	c.List.All(bg)
	c.List.All(bg)
	out := buf.String()
	for _, want := range []string{
		`"level":"DEBUG","msg":"NewsMAN API call subscriber.getByEmail succeeded","operation":"subscriber.getByEmail","http_method":"GET","http_status":200,"duration_ms":`,
		`"level":"WARN","msg":"NewsMAN API call subscriber.getByEmail failed with code 404: Unknown method"`, `"error_code":404`,
		`"level":"ERROR","msg":"NewsMAN API call list.all got no response: connection reset"`,
		`"level":"INFO","msg":"NewsMAN API call list.all is tried again in 500 ms","operation":"list.all","delay_ms":500,"retry":1`,
		`"level":"ERROR","msg":"NewsMAN API call list.all returned an unexpected response: newsman: NewsMAN answered list.all with HTTP 200 and a body that is not JSON."`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s\nin %s", want, out)
		}
	}
	for _, never := range []string{"0123456789abcdef", "hidden", "secret answer"} {
		if strings.Contains(out, never) {
			t.Errorf("the log holds %q", never)
		}
	}
}
