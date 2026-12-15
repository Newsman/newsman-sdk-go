# Configuration

The settings of a client are options given to `newsman.New` after the token. Only the token is
needed; every setting has a default.

```go
client, err := newsman.New(os.Getenv("NEWSMAN_API_TOKEN"),
	newsman.WithTimeout(15*time.Second),
	newsman.WithMaxRetries(3),
	newsman.WithUserAgentSuffix("my-app/2.1"),
)
if err != nil {
	log.Fatal(err)
}
```

`os.Getenv("NEWSMAN_API_TOKEN")` reads the token from an environment variable: a named value the
operating system hands to the program when it starts.

The token can also be given in two parts, with `newsman.NewWithKey(userID, apiKey, options...)`.

| Option                         | Default                       | What it does                                            |
| ------------------------------ | ----------------------------- | ------------------------------------------------------- |
| `WithEndpoint(url)`            | `https://api.newsman.app/v2/` | The API base URL (below).                               |
| `WithTimeout(d)`               | 30 seconds                    | The longest one HTTP call may take.                     |
| `WithMaxRetries(n)`            | 2                             | How many times a failed call is tried again. 0: never.  |
| `WithRetryDelay(d)`            | 500 milliseconds              | The wait before the first retry; it doubles after each. |
| `WithWaitOnRateLimit()`        | off                           | On the account-wide rate limit, wait and try once more. |
| `WithRateLimiter(l)`           | none                          | Stay under the rate limits on your side (below).        |
| `WithoutTextProtection()`      | protection on                 | Keep text values that look like JSON as text (below).   |
| `WithUserAgentSuffix(s)`       | none                          | Adds the name of your application to the User-Agent.    |
| `WithHTTPClient(hc)`           | Go's default transport        | The `*http.Client` the calls are made with (below).     |
| `WithTransport(t)`             | `net/http`                    | Your own transport (below).                             |
| `WithLogger(l)`                | logs nothing                  | A `*slog.Logger` that gets a line about every call.     |
| `WithSleep(f)`                 | waits for real                | The wait between retries; for tests.                    |

Durations are `time.Duration` values, as everywhere in Go: `30 * time.Second`,
`500 * time.Millisecond`.

`newsman.New` checks the options and returns an `*newsman.InvalidArgumentError` for a value it
cannot use (a timeout of zero, a negative number of retries, an endpoint that is not https).
The defaults are constants: `newsman.DefaultEndpoint`, `DefaultTimeout`, `DefaultMaxRetries`,
`DefaultRetryDelay`.

A client cannot be changed once it is made. `client.Endpoint()`, `client.UserID()` and
`client.UserAgent()` say what it uses; the API key is not shown anywhere.

## Settings for some calls

`client.With(options...)` gives a copy of the client with other settings. The copy is cheap: it
shares the transport, the rate limiter and the logger of the client it was made from, unless
the options replace them. The client itself is not changed.

```go
quick, err := client.With(newsman.WithTimeout(5*time.Second), newsman.WithMaxRetries(0))
if err != nil {
	log.Fatal(err)
}
lists, err := quick.List.All(ctx) // a part of the program that must not wait long
```

The methods themselves take the parameters of the API only. For one call, the context is the
other way to set a limit: `context.WithTimeout` ends the call sooner than the timeout of the
client. See [Concurrency](concurrency.md).

## Timeout

The time covers one HTTP call, from sending the request to reading the whole answer: 30 seconds
unless you say otherwise. A call that is tried again gets the full time again. The context of
the call can end it sooner.

A call that runs out of time fails with an `*newsman.TransportError` whose `TimedOut` is true
and whose `Code` is `"TIMEOUT"`.

## Retries

A call is tried again only when doing so cannot repeat an action:

- an operation that **reads** (one NewsMAN documents as GET) is retried after a network failure,
  a timeout, the internal error of NewsMAN (code 500) or an HTTP answer of 500 and above that is
  not a NewsMAN error;
- an operation that **writes** is retried only when the connection could not be made at all (the
  host was not found or refused the connection), so NewsMAN cannot have received it.

Any other error NewsMAN answers with (a wrong parameter, a missing subscriber) is never retried.

The wait before the first retry is the retry delay; it doubles with each retry, and up to a
quarter is added by chance, so that many clients do not all come back in the same instant. The
context ends the wait.

## Rate limits

NewsMAN allows 1000 calls a minute per account, and less for a few operations (`import.*`: 30
an hour together; `segment.all`: 20 a minute; `subscriber.initSubscribe`: 100 an hour;
`remarketing.saveOrders` and `remarketing.saveOrdersFromXML`: 30 a minute together). Past a
limit the call fails with an `*newsman.APIError` for which `errors.Is(err, newsman.ErrRateLimit)`
is true. Such a call is not retried.

With `newsman.WithWaitOnRateLimit()` the client waits 61 seconds when the account-wide limit is
hit (NewsMAN refuses the account for 60), then tries once more. It is meant for scripts and
background jobs, not for code that answers a web request. The limit of one operation is never
waited for.

For a long-running job, let the SDK pace the calls so the limit is never reached:

```go
limiter, err := newsman.NewMemoryRateLimiter(1, 2*time.Minute)
if err != nil {
	log.Fatal(err)
}
client, err := newsman.New(os.Getenv("NEWSMAN_API_TOKEN"), newsman.WithRateLimiter(limiter))
if err != nil {
	log.Fatal(err)
}
```

The limiter knows the limits above and waits before a call that would pass one of them. It can
be shared by several clients and by all the goroutines of a program. Its two settings:

- `share` (the first argument): the part of every limit this process may use, above 0 and up
  to 1. The limiter counts the calls of the current process only. When several processes share
  the account (several servers, several workers of a queue), give each a share:
  `newsman.NewMemoryRateLimiter(0.25, 2*time.Minute)` uses a quarter of every limit.
- `maxWait` (the second): the longest it waits before one call. When the wait would be longer,
  the call fails with an `*newsman.APIError` of the kind `KindRateLimit` whose `IsClientSide()`
  is true, and nothing is sent. The hourly limit of `import.*` can ask for such a wait.

For a limit shared through Redis or a database, write a limiter of your own. It is a
`newsman.RateLimiter`: one method, `Acquire(ctx, operation)`, called before every HTTP call,
retries included. It returns nil when the call may go, and may wait first.

```go
// sharedLimiter keeps its counts in a store all the processes see.
type sharedLimiter struct{}

func (sharedLimiter) Acquire(ctx context.Context, operation string) error {
	limit := newsman.OperationRateLimit(operation) // Bucket, Calls, Seconds; nil for none
	if limit == nil {
		return nil
	}
	// Ask the shared store here, and wait until the call fits the limit (or ctx ends).
	return nil
}

func newClient() (*newsman.Client, error) {
	return newsman.New(os.Getenv("NEWSMAN_API_TOKEN"), newsman.WithRateLimiter(sharedLimiter{}))
}
```

`newsman.OperationRateLimit(operation)` gives the limit a call counts against. Operations that
share a limit have the same `Bucket`. It gives nil for the few operations that count against
none. The arithmetic of the built-in limiter is available as `newsman.SlidingWindow`
(`NewSlidingWindow`, `Allowed`, `Reserve`), for a limiter that keeps its counts somewhere else.

## Logging

The SDK logs through `log/slog`, Go's standard logger, and logs nothing until you give it a
logger:

```go
logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
client, err := newsman.New(os.Getenv("NEWSMAN_API_TOKEN"), newsman.WithLogger(logger))
if err != nil {
	log.Fatal(err)
}
```

`slog.Default()` sends the lines where the rest of your program logs.

| Level   | When                                                           |
| ------- | -------------------------------------------------------------- |
| `DEBUG` | A call succeeded.                                              |
| `INFO`  | A call is about to be tried again.                             |
| `WARN`  | NewsMAN answered with an error.                                |
| `ERROR` | No answer arrived, or the answer is not one the API documents. |

Each line carries attributes, for handlers that write structured logs: `operation`, and where
known `http_method`, `http_status`, `duration_ms`, `error_code` (the error code of NewsMAN) and
`error` (the error message). The line about a retry has `delay_ms` and `retry`, the number of
the retry.

```go
// slowCalls keeps only the lines of calls that took more than two seconds.
type slowCalls struct{ slog.Handler }

func (h slowCalls) Handle(ctx context.Context, record slog.Record) error {
	slow := false
	record.Attrs(func(a slog.Attr) bool {
		if a.Key == "duration_ms" && a.Value.Int64() > 2000 {
			slow = true
		}
		return true
	})
	if !slow {
		return nil
	}
	return h.Handler.Handle(ctx, record)
}

func newLoggedClient() (*newsman.Client, error) {
	logger := slog.New(slowCalls{slog.NewTextHandler(os.Stderr, nil)})
	return newsman.New(os.Getenv("NEWSMAN_API_TOKEN"), newsman.WithLogger(logger))
}
```

The token, the parameters and the answers are never logged. One thing to know: the error
message of NewsMAN is logged, and NewsMAN may quote in it a value you sent (an email address it
refused).

## Your own HTTP client

The client makes its calls with Go's `net/http`. A proxy is taken from the environment
(`HTTPS_PROXY`, `NO_PROXY`), as Go's default client does. To set a proxy in code, other
certificates or tracing, give it an `*http.Client` of your own:

```go
proxy, _ := url.Parse("http://proxy.example.org:3128")
hc := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}

client, err := newsman.New(os.Getenv("NEWSMAN_API_TOKEN"), newsman.WithHTTPClient(hc))
if err != nil {
	log.Fatal(err)
}
```

The `*http.Client` is copied. The copy never follows a redirect, because a followed redirect
could hand the API key to another host, and its own `Timeout` is not used: the timeout of the
SDK is set on each call.

## Your own transport

To send the calls another way (with your own measuring, through another HTTP library) write a
`newsman.Transport`: one method, `Do(ctx, request, timeout)`.

```go
// measured prints the time of every call made through next.
type measured struct{ next newsman.Transport }

func (m measured) Do(ctx context.Context, req *newsman.HTTPRequest, timeout time.Duration) (*newsman.HTTPResponse, error) {
	started := time.Now()
	resp, err := m.next.Do(ctx, req, timeout)
	if err == nil {
		fmt.Println(req, resp.Status, time.Since(started).Milliseconds(), "ms") // req prints without its query
	}
	return resp, err
}
```

- `req` has `Method`, `URL`, `Header` (an `http.Header`) and `Body` (nil for a GET). `timeout`
  is how long the whole call may take. `fmt` prints a request without its query string and its
  headers.
- Return an `*newsman.HTTPResponse` (`Status`, `Header`, `Body`) whatever its status; the SDK
  reads the errors of NewsMAN from it.
- Do not follow redirects. NewsMAN never redirects, and a followed redirect could hand the
  token to another host.
- The token is in the `Authorization` header. Do not log `req.Header`.
- When the call cannot be made, return an `*newsman.TransportError`. Set `ConnectionFailed`
  only when nothing was sent, and `TimedOut` (with `Code: "TIMEOUT"`) when the time ran out:
  the retries depend on them.

For tests there is a ready-made transport: [Testing your code](testing.md). More about the
network and where the SDK runs: [Where it runs](go.md).

## Endpoint

`WithEndpoint` sets the base URL of the API. Leave it alone unless NewsMAN gave you another one,
for example the API endpoint an OAuth exchange returns; see [OAuth](oauth.md).

It must be an https URL. Plain http is accepted only for the computer itself (`localhost`),
because the token would travel unencrypted.

## Several accounts

A client is made for one account and cannot change it. For several NewsMAN accounts (a shop
platform that runs several stores, each with its own account) make one client per account and
keep them, for example in a map keyed by the store.

## Text protection

NewsMAN reads a text parameter as JSON when it can: the text `1e3` would be saved as `1000`, and
the text `null` as nothing. So that what you send is what is saved, the SDK sends such values in
a form that survives that step, for the parameters the API types as text only. You do not need
to do anything, and you must not add your own escaping. Switch it off with
`newsman.WithoutTextProtection()` only if you rely on the API's own behaviour.

## Dates

Where the API wants a date and a time as text, you may pass a `time.Time`: it is written as
`YYYY-MM-DD HH:MM:SS`, from its own wall clock, with no change of time zone.

```go
since := time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)
sent, err := client.Newsletter.All(ctx, newsman.NewsletterAllParams{
	ListID:    12345,
	StartDate: newsman.Any(since), // sent as "2026-12-01 00:00:00"
})
```

Next: [Errors](errors.md)
