# NewsMAN SDK for Go

The Go SDK of the [NewsMAN API V2](https://api.newsman.app/docs/en): email, SMS and WhatsApp
marketing - lists, subscribers, segments, newsletters, transactional messages, imports,
ecommerce remarketing and webhooks.

- One method per API operation (218 operations, 17 namespaces), generated from the API
  description. The doc comment of each has the parameters, the answer and the error codes.
- No dependencies: only Go's standard library. Go 1.23 or newer.
- A `context.Context` on every call, iterators for the paged reads, `errors.Is` and `errors.As`
  for the errors.
- Safe retries, a client-side rate limiter, `log/slog` logging that never shows the API key.
- Helpers for the larger jobs: bulk imports, exports, order history, transactional email,
  webhooks, OAuth, the remarketing script.
- A command line tool (`newsman`) and an MCP server for AI agents.

## Install

```sh
go get github.com/Newsman/newsman-sdk-go
```

The package is named `newsman`. The command line tool:

```sh
go install github.com/Newsman/newsman-sdk-go/cmd/newsman@latest
```

## First call

The token is on the NewsMAN account page, under API: the user id and the API key joined by a
dash.

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"

	newsman "github.com/Newsman/newsman-sdk-go"
)

func main() {
	ctx := context.Background()
	client, err := newsman.New(os.Getenv("NEWSMAN_API_TOKEN")) // "<user id>-<api key>"
	if err != nil {
		log.Fatal(err)
	}

	lists, err := client.List.All(ctx)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(lists.List())

	id, err := client.Subscriber.SaveSubscribe(ctx, newsman.SubscriberSaveSubscribeParams{
		ListID:    12345,
		Email:     "ana@example.org",
		Firstname: newsman.Value("Ana"),
		IP:        "203.0.113.7", // the address of the visitor who subscribed
	})
	var apiErr *newsman.APIError
	switch {
	case errors.As(err, &apiErr):
		fmt.Println("NewsMAN refused:", apiErr.Code, apiErr.Message)
	case err != nil:
		log.Fatal(err)
	default:
		fmt.Println("subscriber", id.String())
	}
}
```

Every call is `client.<Namespace>.<Method>(ctx, newsman.<Namespace><Method>Params{...})`. The
fields of the params struct have the API names in Go's spelling (`list_id` is `ListID`).
Optional parameters are `newsman.Opt[T]`: left unset they are not sent, `newsman.Value(v)`
sends a value, `newsman.Null[T]()` sends null. The same call by the API's own names:

```go
result, err := client.Call(ctx, "subscriber.saveSubscribe", newsman.Params{
	"list_id": 12345, "email": "ana@example.org", "ip": "203.0.113.7",
})
```

Every answer is a `newsman.Result`, the JSON NewsMAN sent: read it with `Decode(&v)`, `Map()`,
`List()`, `String()` or `Int()`.

## What is in it

The examples below use `ctx`, a `context.Context`, and `client`, a `*newsman.Client`.

### Paged operations

```go
for subscriber, err := range client.Paginate(ctx, "subscriber.search", newsman.Params{
	"list_id": 12345, "keywords": "", "status": "subscribed",
}) {
	if err != nil {
		return err
	}
	fmt.Println(subscriber.Map()["email"])
}
```

### Errors

Every failure is a returned error, and each kind has a type.

```go
_, err := client.Subscriber.GetByEmail(ctx, newsman.SubscriberGetByEmailParams{
	ListID: 12345, Email: "nobody@example.org",
})
var apiErr *newsman.APIError
var transportErr *newsman.TransportError
switch {
case errors.Is(err, newsman.ErrRateLimit):
	// too many calls: try again in a minute
case errors.As(err, &apiErr):
	fmt.Println(apiErr.Code, apiErr.Message, apiErr.Operation)
case errors.As(err, &transportErr):
	// no answer: network, DNS, timeout, the context ended
}
```

### Settings

```go
client, err := newsman.New(os.Getenv("NEWSMAN_API_TOKEN"),
	newsman.WithTimeout(10*time.Second), // one HTTP call (default 30 seconds)
	newsman.WithMaxRetries(2),           // safe calls are tried again (default 2)
	newsman.WithUserAgentSuffix("MyShop/2.1"),
	newsman.WithLogger(slog.Default()),
)
```

One client is safe for use by many goroutines at once: make it once and share it.

### Transactional email

```go
mailer, err := newsman.NewTransactionalMailer(client, 12345)
if err != nil {
	return err
}
results, err := mailer.Send(ctx, newsman.Email{
	From:    newsman.Address{Email: "shop@example.org", Name: "My Shop"},
	To:      []newsman.Recipient{{Email: "john@example.org"}},
	Subject: "Your order",
	HTML:    "<p>Thank you for your order.</p>",
})
if err != nil {
	return err
}
status, err := mailer.StatusOf(ctx, results[0]) // later: sent, viewed, bounced, rejected...
```

A message that is already MIME is sent as it is with `mailer.SendRaw(ctx, mime)`.

### Many subscribers at once

```go
importer, err := newsman.NewSubscriberImporter(client)
if err != nil {
	return err
}
ids, err := importer.Import(ctx, 12345, []map[string]any{
	{"email": "john@example.org", "firstname": "John", "city": "Cluj"},
	{"email": "ana@example.org", "firstname": "Ana", "city": "Iasi"},
}) // ImportSeq takes an iterator: a file, a database cursor
if err != nil {
	return err
}
statuses, err := importer.Wait(ctx, ids)
```

### Exports

```go
link, err := client.Download.Subscribed(ctx, newsman.DownloadSubscribedParams{ListID: 12345})
if err != nil {
	return err
}
for row, err := range newsman.ReadCSVRows(ctx, link.String()) { // never the whole file in memory
	if err != nil {
		return err
	}
	fmt.Println(row["email"])
}
```

### Orders

```go
order, err := newsman.CreateOrder(newsman.OrderData{
	OrderNo:  1042,
	Email:    "john@example.org",
	Products: []newsman.OrderProduct{{ID: "S-003", Quantity: 3, Price: json.Number("24.99")}},
	Total:    json.Number("74.97"),
	Currency: "EUR",
})
if err != nil {
	return err
}
sync, err := newsman.NewOrderSync(client)
if err != nil {
	return err
}
purchaseID, saved, err := sync.SaveOrder(ctx, 12345, order)
```

### Webhooks

```go
http.Handle("POST /newsman/webhook", &webhook.Handler{
	Secret: os.Getenv("NEWSMAN_WEBHOOK_SECRET"), // the URL carries ?secret=...
	Handle: func(ctx context.Context, event webhook.Event) error {
		if event.ShouldStopSending() {
			fmt.Println("stop writing to", event.Email())
		}
		return nil
	},
})
```

### Tests of your own code

```go
api := newsmantest.New()
api.Reply([]map[string]any{{"list_id": "12345", "list_name": "Main", "list_type": "newsletter"}})

lists, err := api.Client().List.All(ctx)
if err != nil {
	return err
}
sent, _ := api.LastRequest()
fmt.Println(sent.Operation, len(lists.List())) // list.all 1
```

## Command line tool

The `newsman` command has the same commands, options and exit codes as the tools of the
NewsMAN SDKs for PHP, Node.js, Python and Ruby, and the same profile file, so a login made
with one works in the others:

```sh
newsman help
newsman login                      # checks a token and saves it as a profile on this computer
newsman lists
newsman list-methods subscriber    # the operations of a namespace
newsman describe subscriber.saveSubscribe
newsman api subscriber.getByEmail --list_id=12345 --email=john@example.org
newsman api subscriber.search --list_id=12345 --keywords= --status=subscribed --all --jsonl
newsman import 12345 subscribers.csv --wait
```

It reads the token from `NEWSMAN_API_TOKEN` or from a saved profile. `--read-only` refuses
every change, `--dry-run` shows the request and sends nothing, and an operation that sends
messages or deletes asks first (or needs `--yes`). The exit code says how a command ended:
0 done, 1 unexpected failure, 2 wrong command line, 3 token missing or refused, 4 NewsMAN
answered with an error, 5 rate limit, 6 NewsMAN not reachable, 7 refused.

## AI agents

`newsman mcp` is an MCP server: an AI application starts it and gets four tools (list the
operations, describe one, read, write), read-only unless you allow more. Package `agent` gives
the same four tools to an agent written in Go, and package `mcp` runs the server in a program
of your own. [AGENTS.md](AGENTS.md) has the notes for agents that write code with the SDK.

## Documentation

- [The guide](docs/README.md): subscribers, messages, ecommerce, webhooks, OAuth, concurrency,
  data work, the command line tool, AI agents, testing.
- [The reference](docs/reference/README.md): one page per API namespace, every operation with
  its call, parameters, answer and errors.
- [The package documentation](https://pkg.go.dev/github.com/Newsman/newsman-sdk-go), also with
  `go doc`.
- [Notes for AI agents](AGENTS.md) that write code with the SDK.

## Versions

The module follows [Semantic Versioning](https://semver.org); its versions are the Git tags
(`v1.0.0`). What counts as its public interface: the exported names of its packages (not of
`internal/`); the commands, options and exit codes of the `newsman` tool; the names and inputs
of the MCP tools. The first release is 1.0.0; the [changelog](CHANGELOG.md) says what each
version changes.

The methods and params structs are generated from NewsMAN's API description. When NewsMAN adds
an optional parameter, a params struct gets a new `Opt` field; when it adds an operation, a
method appears.

Security: see [SECURITY.md](SECURITY.md).

## License

MIT
