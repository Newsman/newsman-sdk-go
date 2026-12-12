# NewsMAN Go SDK - notes for AI agents

This file is for an AI agent that writes Go code with this SDK, runs its command line tool, or
changes the SDK itself. NewsMAN is an email, SMS and WhatsApp marketing service; the SDK calls
its API V2 (212 operations in 17 namespaces). Module: `github.com/Newsman/newsman-sdk-go`,
package `newsman`.

## The four ways in

| You want to                             | Use                                                   |
| --------------------------------------- | ----------------------------------------------------- |
| Write Go that calls NewsMAN             | `newsman.New(token)` (below)                          |
| Look something up or run one call       | the `newsman` command (`cmd/newsman`)                 |
| Work as an agent with tools             | the MCP server: `newsman mcp`                         |
| Give tools to an agent you write        | `agent.New(client)` (package `agent`)                 |

## Find an operation before you write a call

Do not guess operation names, method names or fields. Look them up:

```sh
newsman list-methods subscriber             # the operations of a namespace
newsman list-methods --search=unsubscribe
newsman describe subscriber.saveSubscribe   # parameters, answer, errors; add --json
go doc github.com/Newsman/newsman-sdk-go SubscriberAPI.SaveSubscribe
go doc github.com/Newsman/newsman-sdk-go SubscriberSaveSubscribeParams
```

`describe` also prints notes on what the API was seen to do where NewsMAN's reference is silent
or wrong. Read them: they are the traps others already hit.

The same data is available in code: `newsman.Operations()`, `newsman.OperationInfo(id)` (Go
name, HTTP method, parameters, risk, rate limit), `newsman.OperationRisk(id)`,
`newsman.PagedOperations()`, and `reference.Describe(id)` (texts, examples, errors, notes) from
package `reference`.

The same reference as pages, one per namespace: `docs/reference/<namespace>.md`. The guide, one
page per subject (subscribers, messages, ecommerce, webhooks, OAuth, concurrency, data work,
testing...), is in `docs/guide/`.

## Calling the API from Go

```go
client, err := newsman.New(os.Getenv("NEWSMAN_API_TOKEN")) // "<user id>-<api key>"
if err != nil {
	return err
}

// Generated methods: client.<Namespace>.<Method>(ctx, newsman.<Namespace><Method>Params{...})
lists, err := client.List.All(ctx)
if err != nil {
	return err
}
id, err := client.Subscriber.SaveSubscribe(ctx, newsman.SubscriberSaveSubscribeParams{
	ListID:    listID,
	Email:     "john@example.org",
	Firstname: newsman.Value("John"),
	Lastname:  newsman.Value("Doe"),
	IP:        "203.0.113.7", // the address of the visitor who subscribed
	Props:     newsman.Any(map[string]any{"city": "Cluj"}),
})
if err != nil {
	return err
}
sent, err := client.Newsletter.All(ctx, newsman.NewsletterAllParams{
	ListID: listID, Status: newsman.Any(5), Limit: newsman.Any(5), // 5: sent
})

// The same call by the name of the API:
sameID, err := client.Call(ctx, "subscriber.saveSubscribe", newsman.Params{
	"list_id": listID, "email": "john@example.org", "ip": "203.0.113.7",
})
```

- **Names**: the API calls an operation `subscriber.saveSubscribe`; the Go method is
  `client.Subscriber.SaveSubscribe` and its parameters are the struct
  `newsman.SubscriberSaveSubscribeParams`. Fields use Go initialisms: `ListID`, `IP`, `URL`,
  `HTML`. The namespace `sms` is `client.SMS`, `whatsapp` is `client.Whatsapp`. A method of an
  operation without parameters takes only the context (`client.List.All(ctx)`).
  `client.Call`, `client.CallCSV`, `client.Paginate`, the command line tool and the MCP tools
  take the API names.
- **The first argument is always a `context.Context`.** It cancels the call or sets a
  deadline.
- **Required parameters are plain fields**; one the API takes in several JSON types (most ids)
  is `any`, and a nil `any` is refused before any call.
- **Optional parameters are `newsman.Opt[T]`.** Unset (the zero value) is not sent;
  `newsman.Value(v)` sends v; `newsman.Null[T]()` sends null; `newsman.Any(v)` for an
  `Opt[any]`. A parameter NewsMAN requires but accepts as null is an `Opt` too, and is sent as
  null when unset. In `newsman.Params` (for `Call`) a nil value is sent as null and a missing
  key is not sent.
- **Go 1.23 or above. No dependencies.**
- **Answers are `newsman.Result`**: the raw JSON. `Decode(&v)` into your own type, or `Map()`,
  `List()`, `String()`, `Int()`, `Bool()`. Numbers inside `Map()` and `List()` are
  `json.Number`. NewsMAN sends ids as numbers in one answer and as text in another: decode them
  into `json.Number` (it takes both), not into `int` or `string`.
- **Durations are `time.Duration`** (`newsman.WithTimeout(30*time.Second)`). There are no
  settings per call: `client.With(newsman.WithTimeout(5*time.Second))` makes a copy of the
  client with other settings, or give the call a context with a deadline.
- A transactional send answers "queued", which is not "delivered". Ask
  `mailer.Status(ctx, sendID, email)` (or `mailer.StatusOf(ctx, result)`) a moment later: it
  reads the history and gives a `*newsman.SendStatus` (`State()`: pending, sent, viewed,
  clicked, bounced, rejected, with `Reason()`).
- **Errors are returned, never panicked.** `*newsman.APIError` carries `Code` (NewsMAN's code),
  `Operation`, `Message` and `Kind`; `errors.Is(err, newsman.ErrRateLimit)` (also
  `ErrAuthentication`, `ErrAccessDenied`, `ErrMissingParameter`, `ErrUnknownOperation`,
  `ErrServer`). No HTTP answer at all is an `*newsman.TransportError` (`TimedOut`,
  `ConnectionFailed`, `Code`). A value the SDK refuses before any call is an
  `*newsman.InvalidArgumentError`. Use `errors.As`, not a type switch on the bare error.
- A client is safe for use by many goroutines: make one and share it.

### Helpers worth knowing

| Job                                  | Use                                                                         |
| ------------------------------------ | --------------------------------------------------------------------------- |
| Read every page of a paged operation | `for item, err := range client.Paginate(ctx, "subscriber.search", params)` |
| Import many subscribers              | `newsman.NewSubscriberImporter(client)`: `Import`, `ImportSeq`, `Wait`      |
| Send shop orders                     | `newsman.NewOrderSync(client)` with `newsman.CreateOrder(...)`              |
| Read a `download.*` CSV              | `newsman.ReadCSVRows(ctx, link)`; to a file: `newsman.SaveCSVFile(ctx, link, path)` |
| Send a transactional email           | `newsman.NewTransactionalMailer(client, listID)`, `Send(ctx, newsman.Email{...})` |
| Send a message that is already MIME  | `mailer.SendRaw(ctx, mime)`                                                 |
| Connect a customer account (OAuth)   | `oauth.New(clientID, redirectURI, oauth.WithClientSecret(...))`             |
| Read the events NewsMAN posts to you | `&webhook.Handler{Secret: ..., Handle: ...}`; or `webhook.FromRequest(r, 0)` |
| Print the tracking script on a page  | `tracking.New(remarketingID)` (server side)                                 |
| Stay under the rate limits           | `newsman.WithRateLimiter(limiter)`, `newsman.NewMemoryRateLimiter(1, 2*time.Minute)` |
| Use a proxy or other certificates    | `newsman.WithHTTPClient(hc)`; your own `newsman.Transport`: `WithTransport` |
| Give API tools to a model            | `agent.New(client)`: `Definitions()`, `Call(ctx, name, arguments)`          |
| Test code without the network        | `newsmantest.New()`, `api.Client()`                                         |

### Sending a transactional email

```go
mailer, err := newsman.NewTransactionalMailer(client, listID) // newsman.WithSMTPAccount(id): optional
if err != nil {
	return err
}
results, err := mailer.Send(ctx, newsman.Email{
	From:    newsman.Address{Email: "news@example.org", Name: "News"},
	To:      []newsman.Recipient{{Email: "anna@example.org", Params: map[string]any{"name": "Anna"}}},
	Subject: "Hello",
	HTML:    "<p>Hello</p>", // and / or Text; Attachments: []newsman.Attachment{{Name, Content}}
})
if err != nil {
	return err
}
// One result per recipient: Email, Status ("queued"), SendID, Reason
status, err := mailer.StatusOf(ctx, results[0]) // status.State(), status.Reason()
```

The fields of `newsman.Email`: `From`, `To`, `Subject`, `HTML`, `Text`, `Template`,
`HTMLTemplate`, `TextTemplate`, `TemplateEngine`, `Params`, `Headers`, `ReplyTo`, `Cc`, `Bcc`,
`Attachments`, `Images`. `email.Build()` checks it and shows what would be sent, without
sending.

### Orders

```go
order, err := newsman.CreateOrder(newsman.OrderData{
	OrderNo:  1042,
	Email:    "john@example.org",
	Products: []newsman.OrderProduct{{ID: "S-003", Quantity: 3, Price: json.Number("24.99")}},
	Total:    json.Number("74.97"), // json.Number (exact), int, float64 or string
	Currency: "EUR",
})
if err != nil {
	return err
}
sync, err := newsman.NewOrderSync(client)
if err != nil {
	return err
}
purchaseID, saved, err := sync.SaveOrder(ctx, listID, order) // many: sync.SaveOrders(ctx, listID, slices.Values(orders))
```

### Bulk imports

```go
importer, err := newsman.NewSubscriberImporter(client)
if err != nil {
	return err
}
ids, err := importer.Import(ctx, listID, []map[string]any{
	{"email": "ana@example.org", "firstname": "Ana", "city": "Cluj"}, // other keys: properties
	{"email": "ion@example.org"},
}, newsman.ImportSegments(segmentID))
```

It sends the rows in as many `import.jsonl` calls as their size needs and returns the import
ids. `ImportSeq` takes an `iter.Seq2[map[string]any, error]` for rows read one at a time.
NewsMAN imports in the background: `importer.Wait(ctx, ids)` waits for the end, and
`newsman.ImportsFinished(statuses)` says whether all finished.

### The tracking script

```go
script, err := tracking.New("12345-12345-000000000000000000000000-0123456789abcdef")
if err != nil {
	return err
}
script.Identify("john@example.org", "John", "Doe")
err = script.Purchase(
	map[string]any{"id": "1042", "revenue": "74.97"},
	[]map[string]any{{"id": "S-003", "name": "Shirt", "price": "24.99", "quantity": 3}},
)
if err != nil {
	return err
}
html := script.HTML() // a template.HTML <script> element, for the page shown right after the purchase
```

The remarketing id has four parts joined by dashes. Other events: `ViewProduct`, `ViewList`,
`AddToCart`, `RemoveFromCart`, `Track`, `Run`; `SetNonce` for a page with a Content Security
Policy. A `Script` is for one page view; it is not safe for many goroutines.

### Webhooks

```go
events, err := webhook.Parse([]byte(`[{"type":"unsub","data":{"email":"john@example.org"}}]`))
if err != nil {
	return err
}
for _, event := range events {
	if event.ShouldStopSending() { // unsubscribe, spam complaint, hard bounce
		fmt.Println(event.Type(), event.Email())
	}
}
```

NewsMAN posts a form with one field, `newsman_events`, holding JSON; a JSON body is read too.
`webhook.Handler` is a ready `http.Handler`; `webhook.FromRequest`, `FromForm` and `FromBody`
read a request in a handler of your own. NewsMAN does not sign its calls: put a long random
secret in the URL and check it (`Handler.Secret`, or `webhook.IsSecretValid(expected, given)`).

### Testing code that uses the SDK

```go
api := newsmantest.New()
client := api.Client() // a *newsman.Client that talks to the mock, never to the network

api.Reply([]map[string]any{{"list_id": "1", "list_name": "Main", "list_type": "newsletter"}}) // the next answer
api.ReplyError(123, "Invalid email address")                                                  // then an API error
api.ReplyCSV("email\na@example.org\n")                                                        // a CSV answer
api.FailWith(&newsman.TransportError{Message: "No route.", ConnectionFailed: true})           // a network failure
api.Always(func(request newsmantest.RecordedRequest) any { return []any{} })                  // when the queue is empty
```

Answers are handed out in the order they were queued, one per HTTP call (a paged read takes
one per page, a retried call one per try), and a queued answer nobody asked for goes to the
NEXT call: check `api.Queued()` is 0 when a step is done. `api.Requests()` holds every request,
`api.LastRequest()` the last one, with `Method`, `URL`, `Operation`, `Header`, `Body`, `Params`
and `Timeout`, where `Params` is what the server would read (for a GET every value is text:
`"12345"`, `"null"`). A call that finds the queue empty panics. `newsman.WithTransport(api)`
puts the mock in a client you make yourself.

What to queue for the helpers: `SubscriberImporter.Import` takes one answer per call, the import
id as text (`api.Reply("imp-1")`); `OrderSync.SaveOrder` takes the purchase id as text;
`SaveOrders` takes an object, order number to `{"saved": true, "errors": []}`;
`TransactionalMailer.Send` takes a list with one `{"email", "send_id", "status"}` for every
recipient. `newsman describe <operation>` shows the answer of any operation.

## Traps

- **A required parameter that may be null**: `subscriber.saveSubscribe` needs `firstname`,
  `lastname` and `props` even when they are null. The SDK sends null for the ones you leave
  unset (generated methods, `Call`, the command line tool and the agent tools all do).
- **`Opt` fields need `newsman.Value` / `newsman.Any`**: `Firstname: "Ana"` does not compile;
  write `Firstname: newsman.Value("Ana")`, and `newsman.Any(5)` for an `Opt[any]`.
- **Every API error is HTTP 400** with `{"err": true, "message": ..., "code": ...}`. Branch on
  `errors.Is` / `errors.As` or on `apiErr.Code`, never on the HTTP status.
- **Subscriber IP**: an empty value and `127.0.0.1` are refused (code 122). When the person's
  address is not known, send `0.0.0.0`.
- **Test addresses**: addresses at `example.com` are refused (code 123). Use a domain you own.
- **Text that looks like JSON**: NewsMAN decodes top-level text values once (`"1e3"` would become
  `1000`, `"null"` would become empty). The SDK protects such values by default; do not add your
  own escaping.
- **Rate limits**: 1000 calls a minute per account; `import.*` 30 calls an hour together;
  `segment.all` 20 a minute; `subscriber.initSubscribe` 100 an hour. For many subscribers use
  `SubscriberImporter`, never a loop of `SaveSubscribe`, and never one goroutine per row.
- **Imports and order batches run in the background.** The call returns an id; follow it with
  `client.Import.Status(ctx, newsman.ImportStatusParams{ImportID: id})` or `importer.Wait`.
- **Paging differs per operation** (page from 0, page from 1, offset, cursor). Use
  `client.Paginate(ctx, operation, params, newsman.PageSize(n))`: it sets the size parameter
  itself (a `limit` or `count` you pass is replaced) and stops at the first page that comes back
  shorter than the page size. Check the error of every round of the loop.
- **Subscriber status when reading** (`subscriber.search`, `list.getSubscribers`): required, one
  of `subscribed`, `unsubscribed`, `bounced`, `inactivated`. There is no "all", and a misspelt
  status is silently read as `subscribed`. To read a whole list, loop over the statuses.
- **Webhook events** are `{"type": ..., "data": {"email": ...}}` inside the form field
  `newsman_events`; build test payloads in that shape.
- **To see a request without sending it**: `newsman api <operation> ... --dry-run`, or in code a
  `newsmantest.MockAPI` and its `LastRequest()`.
- **GET and POST are chosen for you** from the API description. Do not build URLs by hand.
- **Never log or print the token.** The client keeps it out of `fmt`, `%#v`, `log/slog` and the
  error messages.

## Safety: this acts on real people

`newsman.OperationRisk(id)` gives the effect of an operation: `RiskRead`, `RiskWrite`,
`RiskSend` (NewsMAN delivers email, SMS or WhatsApp messages) or `RiskDelete` (removes data,
unsubscribes, anonymises, cancels a send).

- Run a `send` or `delete` operation only when the user asked for exactly that action, on
  exactly that list. Never "to test".
- Prefer a dry run first: `newsman api <operation> ... --dry-run` prints the request and sends
  nothing.
- Never change the webhook of a list (`webhook.setListWebhook`) or the settings of an
  integration without being asked: a live shop may depend on them.

## The command line tool

```sh
newsman api subscriber.getByEmail --list_id=12345 --email=john@example.org
newsman api subscriber.search --list_id=12345 --keywords=example.org --status=subscribed --all --jsonl
newsman api subscriber.saveSubscribe --list_id=12345 --email=john@example.org --ip=203.0.113.10 \
    --props='{"city":"Cluj"}'
```

- Install it with `go install github.com/Newsman/newsman-sdk-go/cmd/newsman@latest`, or run it
  once with `go run github.com/Newsman/newsman-sdk-go/cmd/newsman@latest`.
- Parameters are `--name=value` with the API names. `--name:json=VALUE` passes exact JSON
  (`--firstname:json=null`), `--name:file=PATH` passes the content of a file, `--data=JSON` (or
  `--data=@file`, `--data=-`) passes all parameters as one object.
- The answer is JSON on the standard output. Add `--json` to get errors as JSON on the standard
  error: `{"error": {"type", "message", "exit_code", "code", "operation"}}`.
- The token comes from `--token`, then `--profile`, then `NEWSMAN_API_TOKEN` (or
  `NEWSMAN_USER_ID` with `NEWSMAN_API_KEY`), then the saved default profile (`newsman login`).
- `--read-only` (or `NEWSMAN_READ_ONLY=1`) refuses every operation that is not a read.
- `--dry-run` prints what would be sent and sends nothing. It needs no token and no `--yes`.
- A `send` or `delete` operation needs `--yes` when no person is at the keyboard. Do not add
  `--yes` on your own initiative.

Exit codes: 0 done, 1 unexpected failure, 2 wrong command line, 3 token missing or refused,
4 NewsMAN answered with an error, 5 rate limit, 6 NewsMAN not reachable, 7 refused (read-only
mode, or not confirmed).

The tool, its options, its exit codes and its profile file are the same as in the NewsMAN SDKs
for PHP, Node.js, Python and Ruby: what you know of one holds for the others.

## The MCP server

`newsman mcp` speaks the Model Context Protocol on the standard input and output, one JSON-RPC
message per line. Example client configuration, with the full path of the installed command:

```json
{
    "mcpServers": {
        "newsman": {
            "command": "/home/me/go/bin/newsman",
            "args": ["mcp"],
            "env": { "NEWSMAN_API_TOKEN": "<user id>-<api key>" }
        }
    }
}
```

An MCP client starts the server with an almost empty environment: a token exported in your
shell is not seen. Give it in `"env"` as above, or save a profile once with `newsman login`
(then no token is needed in the configuration).

Tools: `newsman_list_operations`, `newsman_describe_operation`, `newsman_read`, and
`newsman_write` only when the server is started with `--allow-writes`. `newsman_write` runs a
`send` or `delete` operation only with `"confirm": true`, and has `"dry_run": true`.
`--allow='subscriber.*'` narrows the operations offered; it may be repeated. A program can run
the same server on its own streams: `mcp.Serve(ctx, tools, os.Stdin, os.Stdout)`.

## The same tools in Go

For an agent written in Go, with no MCP client in between:

```go
tools, err := agent.New(client) // agent.AllowWrites() adds newsman_write; agent.Allow("subscriber.*")
if err != nil {
	return err
}
definitions := tools.Definitions() // []agent.Definition: name, description, input_schema, for the model

answer, err := tools.Call(ctx, agent.ToolRead, json.RawMessage(`{"operation": "list.all"}`))
var refused *agent.ToolError
if errors.As(err, &refused) {
	answer = map[string]string{"error": refused.Message} // a refusal the model can read and correct
} else if err != nil {
	return err // the context ended, or the rate limiter failed
}
text, err := json.Marshal(answer) // hand it back to the model
```

An error of NewsMAN is not returned as an error: the answer is an `agent.Failure` for the model
to read. `tools.Instructions()` is the text for the system prompt.

## Changing the SDK itself

- Go 1.23 is the floor: nothing newer from the language or the standard library.
- No dependencies. Do not add one: only Go's standard library.
- Every call that may touch the network takes `ctx context.Context` first; durations are
  `time.Duration`; no goroutine is left running.
- Do not edit `zz_api.go` or `zz_registry.go`: they are made from the API description by
  `go generate` (`go run ./internal/generate`).
- Do not edit `docs/reference/*`: it is made by `go run ./internal/genref`.
- The `go` examples of `README.md`, of this file and of `docs/guide/` are compiled and vetted
  by `docs_test.go`; mark a block that cannot be checked as "go no-check". The `Example`
  functions of the `example_test.go` files run as tests.
- Before finishing: `tools/check.sh` (generated files and reference up to date, gofmt,
  `go vet`, staticcheck, the tests with the race detector). Every change in behaviour comes
  with a test.
