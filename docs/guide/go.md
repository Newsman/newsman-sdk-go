# Where it runs

Which versions of Go the SDK runs on, how its API reads, how it reaches the network, and what
to know when a program runs as several processes.

## Go versions

- **Go 1.23 or newer.** 1.23 is the first Go with iterators (`for row, err := range ...`), which
  the paged reads, the imports and the CSV downloads use. The tests of the SDK run on Go 1.23
  and on the newest Go.
- **No dependencies.** The module uses only Go's standard library (`net/http`,
  `encoding/json`, `log/slog`), so it cannot clash with the versions of other modules in your
  project.

The client names itself in the `User-Agent` header of its calls:
`newsman-sdk-go/<version> go/<Go version>`, followed by your `WithUserAgentSuffix` when you set
one. `newsman.Version` holds the version of the SDK.

## The packages of the module

| Import path                                     | What is there                                                       |
| ----------------------------------------------- | ------------------------------------------------------------------- |
| `github.com/Newsman/newsman-sdk-go`             | The client, the helpers, the errors, the constants (package `newsman`) |
| `github.com/Newsman/newsman-sdk-go/webhook`     | The events NewsMAN posts to a webhook; an `http.Handler`            |
| `github.com/Newsman/newsman-sdk-go/oauth`       | The OAuth flow; see [OAuth](oauth.md)                               |
| `github.com/Newsman/newsman-sdk-go/tracking`    | The remarketing script for server-made pages                        |
| `github.com/Newsman/newsman-sdk-go/newsmantest` | `MockAPI`; see [Testing your code](testing.md)                      |
| `github.com/Newsman/newsman-sdk-go/reference`   | `Describe()`: the texts of the whole API                            |
| `github.com/Newsman/newsman-sdk-go/agent`       | The four tools for an AI agent; see [AI agents](ai-agents.md)       |
| `github.com/Newsman/newsman-sdk-go/mcp`         | The MCP server over the standard streams                            |
| `github.com/Newsman/newsman-sdk-go/cmd/newsman` | The `newsman` command; see [The command line tool](cli.md)          |

The packages under `internal/` are not part of the API: Go does not let other modules import
them.

## How the API reads

- **A context first.** Every method that may touch the network takes a `context.Context` as its
  first argument: it cancels the call or gives it a deadline. See [Concurrency](concurrency.md).
- **Options.** Settings are functional options: `newsman.New(token, newsman.WithTimeout(...))`.
  The helpers take theirs the same way (`newsman.ImportSegments(...)`,
  `newsman.WithOrdersPerCall(...)`).
- **`newsman.Opt[T]` for optional parameters.** The zero value is "not sent";
  `newsman.Value(v)`, `newsman.Null[T]()` and `newsman.Any(v)` set one. `Get()`, `IsSet()` and
  `IsNull()` read it back.
- **`newsman.Result` for answers.** The JSON NewsMAN sent, read with `Decode`, `Map`, `List`,
  `String`, `Int`. Numbers stay exact (`json.Number`).
- **Errors.** Every failure is a returned error: `*newsman.APIError`, `*TransportError`,
  `*InvalidResponseError`, `*InvalidArgumentError`, `*ImportInterruptedError`, checked with
  `errors.As`; the kinds of `*APIError` also with `errors.Is` and the sentinels
  (`newsman.ErrRateLimit`, ...). See [Errors](errors.md).
- **Iterators.** `client.Paginate` and `newsman.ReadCSVRows` are `iter.Seq2[..., error]`: one
  item and one error per round of the loop; the error, when there is one, is the last pair.
  `SubscriberImporter.ImportSeq` takes an `iter.Seq2[map[string]any, error]` and
  `OrderSync.SaveOrders` an `iter.Seq[newsman.Order]`; `slices.Values` makes one from a slice.
- **Durations** are `time.Duration`: `30 * time.Second`, never a bare number of seconds.

## How the client reaches the network

The client uses Go's `net/http`. What it does:

- **It checks the certificate of the server, always**, against the certificate store of the
  system, as `net/http` does.
- **It never follows a redirect.** NewsMAN does not redirect, and a followed redirect could
  carry the token to another host. This holds for an `*http.Client` you give it too: the SDK
  works on a copy with the redirects switched off.
- **It keeps connections open** for the next call, as `net/http` does, and shares them between
  goroutines.
- **The timeout covers the whole call**: making the connection, sending, and reading the
  answer. It is set on each call, through the context; the `Timeout` of an `*http.Client` you
  give is not used.
- **It takes a proxy from the environment** (below).

To change any of this, give the client an `*http.Client` of your own:

```go
pool := x509.NewCertPool()
pem, err := os.ReadFile("/etc/ssl/company-ca.pem")
if err != nil {
	return err
}
pool.AppendCertsFromPEM(pem)

// A company network that re-signs TLS traffic with a certificate authority of its own:
hc := &http.Client{Transport: &http.Transport{
	Proxy:           http.ProxyFromEnvironment,
	TLSClientConfig: &tls.Config{RootCAs: pool},
}}
client, err := newsman.New(os.Getenv("NEWSMAN_API_TOKEN"), newsman.WithHTTPClient(hc))
```

## Proxies

A proxy is a server your calls are sent through, usual on company networks.

- **From the environment.** The client reads the variables `HTTPS_PROXY` and `NO_PROXY`, as
  most command line programs do. Nothing to write in code.
- **In code**, when the environment must not decide: an `*http.Client` whose `Transport` has
  `Proxy: http.ProxyURL(...)`, given with `newsman.WithHTTPClient` (see
  [Configuration](configuration.md)). `Proxy: nil` uses no proxy at all.
- The CSV downloads and the OAuth client make calls of their own. Each reads the proxy of the
  environment the same way, and each takes an `*http.Client` of its own:
  `newsman.WithDownloadTransport(newsman.NewHTTPDownloadTransport(hc))` and
  `oauth.WithHTTPClient(hc)`.

## Processes

A process is one running copy of your program, with its own memory. A program that runs on
several servers, or a queue with several workers, runs several.

- **Make the client in the process that uses it.** Do not put it in a message of a queue: pass
  the data, and make the client where the work runs. This also keeps the API key out of queues
  and logs.
- **`newsman.MemoryRateLimiter` counts the calls of its own process only.** Give each process a
  share of the limits (below 1), or write a `newsman.RateLimiter` over a shared store. See
  [Configuration](configuration.md).
- **A `download.*` link works only from the IP address that asked for it.** Open it from the
  same machine that made the API call.

## Short-lived hosts

On a host that starts your code for each event (AWS Lambda, a cloud function), make the client
outside the function that handles the event, in a package variable or in `main`. The host keeps
the process for a while, and the next event finds the client, and often its connections, ready:

```go
var shared = mustClient()

func mustClient() *newsman.Client {
	client, err := newsman.New(os.Getenv("NEWSMAN_API_TOKEN"), newsman.WithTimeout(10*time.Second))
	if err != nil {
		panic(err)
	}
	return client
}

func handle(ctx context.Context, listID string) (string, error) {
	count, err := shared.List.Count(ctx, newsman.ListCountParams{ListID: listID})
	return count.String(), err
}
```

Give such code a timeout shorter than the time the host allows it, so that a slow call ends as
an `*newsman.TransportError` you can handle, not as a function the host stopped. The context the
host gives the handler carries its deadline: pass it to the calls.

Back to the [documentation index](../README.md).
