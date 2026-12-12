# Testing your code

Code that calls NewsMAN should be tested without the network. Package
`github.com/Newsman/newsman-sdk-go/newsmantest` has a stand-in for the API: a `MockAPI` answers
from a queue and records what was sent. Nothing leaves the computer.

```go
// signUp is your code. It takes the client, so a test can give it another one.
func signUp(ctx context.Context, client *newsman.Client, email string) (string, error) {
	id, err := client.Subscriber.SaveSubscribe(ctx, newsman.SubscriberSaveSubscribeParams{
		ListID: 12345, Email: email, IP: "0.0.0.0",
	})
	return id.String(), err
}

func TestSignUp(t *testing.T) {
	api := newsmantest.New()
	client := api.Client() // a real client that talks to the mock, never to the network

	api.Reply("98765") // what the next call returns

	id, err := signUp(context.Background(), client, "john@example.org")
	if err != nil || id != "98765" {
		t.Fatalf("got %q, %v", id, err)
	}
	sent, _ := api.LastRequest()
	if sent.Method != "POST" || sent.Operation != "subscriber.saveSubscribe" {
		t.Errorf("sent %s %s", sent.Method, sent.Operation)
	}
	if sent.Params["email"] != "john@example.org" {
		t.Errorf("sent %v", sent.Params)
	}
	if api.Queued() != 0 {
		t.Error("an answer was not used") // every prepared answer was used
	}
}
```

`api.Client()` gives a real `*newsman.Client` with the test token `newsmantest.Token`. Only its
transport is replaced, so everything else of the SDK runs as in production: the parameters are
checked and encoded, the answers decoded, the errors built, the calls retried. It takes the same
options as `newsman.New`: `api.Client(newsman.WithMaxRetries(0))`.

## Preparing answers

| Method                             | The next call...                                                 |
| ---------------------------------- | ---------------------------------------------------------------- |
| `Reply(result)`                    | returns `result`, written as JSON                                |
| `ReplyError(code, message)`        | fails with the `*newsman.APIError` NewsMAN's error code maps to  |
| `ReplyErrorStatus(status, code, message)` | the same, with another HTTP status than 400               |
| `Fail()`                           | fails with an `*newsman.TransportError` (no answer arrived)      |
| `FailWith(err)`                    | fails with the `*newsman.TransportError` you give                |
| `ReplyCSV(text)`                   | returns this CSV text (for the `...CSV` methods and `CallCSV`)   |
| `ReplyRaw(status, body, header)`   | gets this exact HTTP response                                    |
| `ReplyWith(handler)`               | gets what the function works out from the request                |

`Always(handler)` is not queued: its function answers every call that finds the queue empty.

Each method returns the mock itself, so they can be chained: `api.Reply([]any{}).Reply(3)`.

- Answers are handed out in the order they were queued, one per HTTP call. A paged read takes
  one per page, and a call that is retried takes one per try.
- An answer nobody asked for stays in the queue and goes to the NEXT call. `api.Queued()` says
  how many are left: check it is 0 when a step is done.
- A call that finds the queue empty, with no `Always` function set, panics with the message
  "MockAPI has no queued response left", which names the request. The test fails, and it
  cannot reach the network by accident.

`Always` suits code that makes many calls in an order the test does not care about:

```go
api := newsmantest.New()
api.Always(func(request newsmantest.RecordedRequest) any {
	if request.Operation == "list.count" {
		return 42
	}
	return []any{}
})
client := api.Client()

count, err := client.List.Count(ctx, newsman.ListCountParams{ListID: 12345})
if err != nil {
	return err
}
fmt.Println(count.String()) // 42
```

A handler may also return an `*newsman.HTTPResponse`, to answer with it as it is, or an error,
for the call to fail with.

## What was sent

`api.Requests()` holds every request, oldest first; `api.LastRequest()` is the last one (false
when nothing was sent). A `newsmantest.RecordedRequest` has:

| Field       | What it holds                                                      |
| ----------- | ------------------------------------------------------------------ |
| `Method`    | `"GET"` or `"POST"`                                                |
| `URL`       | the whole URL, with the query string of a GET                      |
| `Operation` | the operation id worked out from the URL, for example `"list.all"` |
| `Header`    | the headers, an `http.Header`                                      |
| `Body`      | the JSON text of a POST; nil for a GET                             |
| `Params`    | the parameters as the server would read them                       |
| `Timeout`   | how long the call was allowed to take                              |

Three things to know about `Params`:

- For a POST it is the decoded JSON body, with numbers as `json.Number`. For a GET it is the
  query string, where every value is text: `"12345"`, not `12345`, and `"null"` for a null.
- Parameters NewsMAN requires but accepts empty are there as nil even when your code left
  them unset (`firstname`, `lastname` and `props` of `subscriber.saveSubscribe`).
- A text that looks like a number, `true`, `false` or `null` shows inside double quotes: the
  first name `1e3` is recorded as `"1e3"` with the quotes in the text. That is the text
  protection of the SDK at work; see [Configuration](configuration.md).

```go
api := newsmantest.New()
client := api.Client()

api.Reply(3)
if _, err := client.List.Count(ctx, newsman.ListCountParams{ListID: 12345}); err != nil {
	return err
}
sent, _ := api.LastRequest()
fmt.Println(sent.Method)                      // GET
fmt.Println(sent.URL)                         // https://api.newsman.app/v2/list/count?list_id=12345
fmt.Println(sent.Params)                      // map[list_id:12345]
fmt.Println(sent.Header.Get("Authorization")) // Bearer 1-testkey: the test token
```

## Failures

```go
api := newsmantest.New()
client := api.Client(newsman.WithMaxRetries(0))

api.ReplyError(15, "Too many requests")
_, err := client.List.All(ctx)
fmt.Println(errors.Is(err, newsman.ErrRateLimit)) // true

api.Fail()
_, err = client.List.All(ctx)
var transportErr *newsman.TransportError
fmt.Println(errors.As(err, &transportErr)) // true
```

`ReplyError` answers the way NewsMAN does: HTTP 400 with the code and the message. The SDK
then returns the same error as in production (see [Errors](errors.md)).

The kind of network failure decides whether a write is tried again:

- `Fail()`: the connection broke after the request left. A read is retried, a write is not.
- `FailWith(&newsman.TransportError{Message: "No route.", ConnectionFailed: true})`: the
  connection was never made, nothing was sent. Reads and writes are both retried.
- `FailWith(&newsman.TransportError{Message: "Too slow.", TimedOut: true, Code: "TIMEOUT"})`:
  the call ran out of time. A read is retried, a write is not.

By default a read that got no answer or the internal error of NewsMAN (code 500) is retried
twice, and each retry takes one more queued answer. An error NewsMAN answers with - a rate limit
included - is not retried. In tests either queue the answers of the retries too, or switch
retries off with `api.Client(newsman.WithMaxRetries(0))`.

```go
api := newsmantest.New()
client := api.Client()

api.Fail().Fail().Reply([]map[string]any{{"list_id": "12345", "list_name": "Main", "list_type": "newsletter"}})

lists, err := client.List.All(ctx) // two failures, then the answer
if err != nil {
	return err
}
fmt.Println(len(lists.List()), len(api.Requests())) // 1 3
```

The client of `api.Client()` does not wait between retries, so such a test is fast.

## Paged reads

`client.Paginate` makes one call per page: queue one answer per page. The loop ends at the
first page shorter than the page size.

```go
api := newsmantest.New()
client := api.Client()

api.Reply([]map[string]any{{"email": "a@example.org"}, {"email": "b@example.org"}}) // a full page
api.Reply([]map[string]any{{"email": "c@example.org"}})                             // a shorter one: the last

var emails []any
for row, err := range client.Paginate(ctx, "subscriber.search", newsman.Params{
	"list_id": 12345, "keywords": "", "status": "subscribed",
}, newsman.PageSize(2)) {
	if err != nil {
		return err
	}
	emails = append(emails, row.Map()["email"])
}
fmt.Println(emails, len(api.Requests())) // [a@example.org b@example.org c@example.org] 2
```

## A client you make yourself

When your code makes its own client, give it the mock as its transport:

```go
api := newsmantest.New()
client, err := newsman.New(newsmantest.Token, newsman.WithTransport(api), newsman.WithMaxRetries(0))
```

Such a client waits between retries as in production (half a second, then a second). Switch the
retries off as above, set `newsman.WithRetryDelay(0)`, or give it
`newsman.WithSleep(func(context.Context, time.Duration) error { return nil })`.

A client takes its transport when it is made, so pass the mock in, as above. Code that makes
its client deep inside, where a test cannot reach, is easier to test once it takes the client
as an argument.

## The other helpers

What to queue for them:

- `SubscriberImporter.Import` takes one answer per call, the import id as text
  (`api.Reply("imp-1")`); `Wait` one answer per status call
  (`api.Reply(map[string]any{"status": "finished"})`).
- `OrderSync.SaveOrder` takes the purchase id as text; `SaveOrders` takes an object, order
  number to `{"saved": true, "errors": []}`.
- `TransactionalMailer.Send` takes a list with one `{"email", "send_id", "status"}` for every
  recipient.
- `newsman describe <operation>` shows the answer of any operation.

`ReadCSVRows` and `SaveCSVFile` do not go through the client: give them
`newsman.WithDownloadTransport(t)`, a `newsman.DownloadTransport` of your own that answers with
the file.

## A dry run on the command line

The command line tool can show a request without sending it:

```sh
newsman api subscriber.getByEmail --list_id=12345 --email=john@example.org --dry-run
```

It prints the request the SDK would send (HTTP method, URL, body) and sends nothing. It is a
quick way to see what a call looks like. See [The command line tool](cli.md).

Next: [Concurrency](concurrency.md)
