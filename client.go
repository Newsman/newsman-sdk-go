package newsman

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// Defaults of a client.
const (
	DefaultEndpoint   = "https://api.newsman.app/v2/"
	DefaultTimeout    = 30 * time.Second
	DefaultMaxRetries = 2
	DefaultRetryDelay = 500 * time.Millisecond
)

// rateLimitWait is how long NewsMAN refuses an account after its rate limit was hit, plus a
// margin.
const rateLimitWait = 61 * time.Second

// Client calls the NewsMAN API V2. Make one with New and share it: it is safe for use by many
// goroutines at once.
//
//	client, err := newsman.New(os.Getenv("NEWSMAN_API_TOKEN")) // "<user id>-<api key>"
//	lists, err := client.List.All(ctx)
//
// Every API namespace is a field (client.Subscriber, client.Transactional, ...) with one method
// per operation. Call, CallCSV and Paginate take the API's own operation names.
type Client struct {
	namespaces
	cfg config
}

type config struct {
	token           secret
	endpoint        string
	timeout         time.Duration
	userAgentSuffix string
	textProtection  bool
	maxRetries      int
	retryDelay      time.Duration
	waitOnRateLimit bool
	rateLimiter     RateLimiter
	transport       Transport
	logger          *slog.Logger
	sleep           func(ctx context.Context, d time.Duration) error
	random          func() float64
}

// secret holds the token; its text form is masked so it never reaches a log or an error.
type secret string

func (s secret) userID() string {
	id, _, _ := strings.Cut(string(s), "-")
	return id
}
func (s secret) String() string   { return s.userID() + "-***" }
func (s secret) GoString() string { return `"` + s.String() + `"` }

// LogValue keeps the token out of log/slog output.
func (s secret) LogValue() slog.Value { return slog.StringValue(s.String()) }

// Option changes a setting of New.
type Option func(*config) error

// WithEndpoint sets the API endpoint (default https://api.newsman.app/v2/). It must be https;
// plain http is accepted for localhost only.
func WithEndpoint(endpoint string) Option {
	return func(c *config) error {
		e, err := readEndpoint(endpoint)
		c.endpoint = e
		return err
	}
}

// WithTimeout sets how long one HTTP call may take (default 30s). The context of a call can
// end it sooner.
func WithTimeout(d time.Duration) Option {
	return func(c *config) error {
		if d <= 0 {
			return invalidArgument("The timeout must be greater than zero.")
		}
		c.timeout = d
		return nil
	}
}

// WithUserAgentSuffix adds text to the User-Agent header, for example "my-shop/2.1".
func WithUserAgentSuffix(suffix string) Option {
	return func(c *config) error {
		suffix = strings.TrimSpace(suffix)
		for _, r := range suffix {
			if r < 0x20 || r == 0x7f {
				return invalidArgument("The User-Agent suffix must not contain control characters.")
			}
			if r > 0x7e {
				return invalidArgument("The User-Agent suffix must be plain ASCII text.")
			}
		}
		c.userAgentSuffix = suffix
		return nil
	}
}

// WithoutTextProtection turns off the protection of text values that NewsMAN would read as
// JSON ("1e3", "true", "null"). Leave it on unless the API changes.
func WithoutTextProtection() Option {
	return func(c *config) error { c.textProtection = false; return nil }
}

// WithMaxRetries sets how many times a failed call that is safe to repeat is tried again
// (default 2; 0 turns retries off). Reads are retried after a network failure, a server error
// or an unreadable 5xx answer; writes only when the connection could not be made at all.
func WithMaxRetries(n int) Option {
	return func(c *config) error {
		if n < 0 {
			return invalidArgument("The number of retries must be zero or more.")
		}
		c.maxRetries = n
		return nil
	}
}

// WithRetryDelay sets the wait before the first retry (default 500ms); it doubles for each
// next one, plus up to a quarter at random.
func WithRetryDelay(d time.Duration) Option {
	return func(c *config) error {
		if d < 0 {
			return invalidArgument("The retry delay cannot be negative.")
		}
		c.retryDelay = d
		return nil
	}
}

// WithWaitOnRateLimit makes a call that hit the account-wide rate limit wait 61 seconds (the
// time NewsMAN refuses the account) and try once more. The context still ends the wait.
func WithWaitOnRateLimit() Option {
	return func(c *config) error { c.waitOnRateLimit = true; return nil }
}

// WithRateLimiter sets a client-side rate limiter (see NewMemoryRateLimiter).
func WithRateLimiter(l RateLimiter) Option {
	return func(c *config) error { c.rateLimiter = l; return nil }
}

// WithHTTPClient makes the calls with this *http.Client (proxies, TLS settings, tracing). The
// client is copied and the copy never follows a redirect, which would carry the API key to
// another host.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *config) error {
		if hc == nil {
			return invalidArgument("The HTTP client is nil.")
		}
		c.transport = newHTTPTransport(hc)
		return nil
	}
}

// WithTransport makes the calls through another Transport (the mock of package newsmantest).
func WithTransport(t Transport) Option {
	return func(c *config) error {
		if t == nil {
			return invalidArgument("The transport is nil.")
		}
		c.transport = t
		return nil
	}
}

// WithLogger logs every call (operation, HTTP method and status, duration, error code; never
// the token, the parameters or the answer). The default logs nothing.
func WithLogger(l *slog.Logger) Option {
	return func(c *config) error { c.logger = l; return nil }
}

// WithSleep replaces the wait between retries. Tests use it to run without waiting; the
// function must return ctx.Err() when the context ends first.
func WithSleep(sleep func(ctx context.Context, d time.Duration) error) Option {
	return func(c *config) error { c.sleep = sleep; return nil }
}

var tokenPattern = regexp.MustCompile(`^[0-9]+-[A-Za-z0-9]+$`)

// New makes a client from the authorization token, "<user_id>-<api_key>".
func New(token string, opts ...Option) (*Client, error) {
	token = strings.TrimSpace(token)
	if !tokenPattern.MatchString(token) {
		return nil, invalidArgument("The NewsMAN authorization token must be the numeric user id and the API key joined by a dash: \"<user_id>-<api_key>\".")
	}
	c := &Client{cfg: config{
		token:          secret(token),
		endpoint:       DefaultEndpoint,
		timeout:        DefaultTimeout,
		textProtection: true,
		maxRetries:     DefaultMaxRetries,
		retryDelay:     DefaultRetryDelay,
		sleep:          sleepContext,
	}}
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		if err := opt(&c.cfg); err != nil {
			return nil, err
		}
	}
	if c.cfg.transport == nil {
		c.cfg.transport = newHTTPTransport(nil)
	}
	if c.cfg.logger == nil {
		c.cfg.logger = slog.New(discardHandler{})
	}
	c.namespaces.init(c)
	return c, nil
}

// With is a copy of the client with some settings changed; the copy shares the transport, the
// rate limiter and the logger unless the options replace them. The client itself is not
// changed.
//
//	noRetry, err := client.With(newsman.WithMaxRetries(0))
func (c *Client) With(opts ...Option) (*Client, error) {
	cp := &Client{cfg: c.cfg}
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		if err := opt(&cp.cfg); err != nil {
			return nil, err
		}
	}
	cp.namespaces.init(cp)
	return cp, nil
}

// NewWithKey makes a client from the user id and the API key.
func NewWithKey(userID, apiKey string, opts ...Option) (*Client, error) {
	return New(strings.TrimSpace(userID)+"-"+strings.TrimSpace(apiKey), opts...)
}

// UserID is the numeric user id, the part of the token before the dash.
func (c *Client) UserID() string { return c.cfg.token.userID() }

// Endpoint is the API endpoint the client calls.
func (c *Client) Endpoint() string { return c.cfg.endpoint }

// UserAgent is the User-Agent header the client sends.
func (c *Client) UserAgent() string {
	ua := "newsman-sdk-go/" + Version + " go/" + strings.TrimPrefix(runtime.Version(), "go")
	if c.cfg.userAgentSuffix != "" {
		ua += " " + c.cfg.userAgentSuffix
	}
	return ua
}

// String keeps the API key out of fmt output.
func (c *Client) String() string {
	return "newsman.Client{token: " + c.cfg.token.String() + ", endpoint: " + c.cfg.endpoint + "}"
}

// GoString keeps the API key out of %#v.
func (c *Client) GoString() string { return c.String() }

// LogValue keeps the API key out of log/slog output.
func (c *Client) LogValue() slog.Value { return slog.StringValue(c.String()) }

// Call calls an operation by its API name, with the parameters by their API names, and returns
// the answer.
//
//	result, err := client.Call(ctx, "subscriber.saveSubscribe", newsman.Params{
//		"list_id": 12345, "email": "ana@example.org", "ip": "203.0.113.7",
//	})
func (c *Client) Call(ctx context.Context, operation string, params Params) (Result, error) {
	return c.call(ctx, operation, params)
}

// CallCSV calls one of the operations that can answer with CSV text (OperationInfo(id).CSV)
// and returns the text.
func (c *Client) CallCSV(ctx context.Context, operation string, params Params) (string, error) {
	return c.callCSV(ctx, operation, params)
}

func (c *Client) call(ctx context.Context, operation string, params Params) (Result, error) {
	body, err := c.execute(ctx, operation, params, false)
	if err != nil {
		return Result{}, err
	}
	return Result{raw: body}, nil
}

func (c *Client) callCSV(ctx context.Context, operation string, params Params) (string, error) {
	body, err := c.execute(ctx, operation, params, true)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func readEndpoint(value string) (string, error) {
	const bad = "The NewsMAN API endpoint must be an absolute https URL."
	endpoint := strings.TrimSpace(value)
	for _, r := range endpoint {
		if r <= 0x20 || r == 0x7f {
			return "", invalidArgument(bad)
		}
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", invalidArgument(bad)
	}
	if u.Port() != "" {
		if _, err := url.Parse("http://x:" + u.Port()); err != nil {
			return "", invalidArgument(bad)
		}
	}
	host := u.Hostname()
	if u.Scheme == "http" && host != "localhost" && host != "127.0.0.1" && host != "::1" {
		return "", invalidArgument("The NewsMAN API endpoint must use https: the authorization token would travel unencrypted over http.")
	}
	if u.User != nil || strings.ContainsAny(endpoint, "?#") {
		return "", invalidArgument("The NewsMAN API endpoint must not carry credentials, a query string or a fragment.")
	}
	return strings.TrimRight(endpoint, "/") + "/", nil
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

type discardHandler struct{}

func (discardHandler) Enabled(context.Context, slog.Level) bool  { return false }
func (discardHandler) Handle(context.Context, slog.Record) error { return nil }
func (d discardHandler) WithAttrs([]slog.Attr) slog.Handler      { return d }
func (d discardHandler) WithGroup(string) slog.Handler           { return d }
