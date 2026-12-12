# Getting started

## Requirements

Go 1.23 or newer.

The SDK has no dependencies: it uses only Go's standard library, so adding it brings in no
other module.

## Install

In the folder of your Go module (the one with `go.mod`):

```sh
go get github.com/Newsman/newsman-sdk-go
```

The package is named `newsman`. Import it under that name:

```go no-check
import newsman "github.com/Newsman/newsman-sdk-go"
```

The other packages of the module are imported by their path when you need them:
`github.com/Newsman/newsman-sdk-go/webhook`, `.../oauth`, `.../tracking`, `.../newsmantest`,
`.../reference`, `.../agent` and `.../mcp`.

## Credentials

Every call is made for one NewsMAN account. You need its **user id** and an **API key**; both
are in the NewsMAN account under Account > API. Together they form the token the API expects:
the user id, a dash, the API key.

```go
// The token:
client, err := newsman.New(os.Getenv("NEWSMAN_API_TOKEN"))
if err != nil {
	log.Fatal(err)
}

// Or the two parts:
sameAccount, err := newsman.NewWithKey(os.Getenv("NEWSMAN_USER_ID"), os.Getenv("NEWSMAN_API_KEY"))
if err != nil {
	log.Fatal(err)
}
```

Keep the key out of the code. The examples read it from an environment variable: a named value
the operating system hands to a program when it starts. Go gives them with `os.Getenv`. On
Linux and macOS you can set one for a single run, in the terminal:

```sh
NEWSMAN_API_TOKEN="<user id>-<api key>" go run .
```

When the token is missing, or is not the numeric user id, a dash and the key, `newsman.New`
returns an `*newsman.InvalidArgumentError` at once, before any call.

The SDK does not print the key: `fmt.Println(client)` shows the user id and the endpoint only,
`log/slog` gets the same, and the errors and the log lines of the SDK never hold it.

## The first call

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	newsman "github.com/Newsman/newsman-sdk-go"
)

func main() {
	ctx := context.Background()
	client, err := newsman.New(os.Getenv("NEWSMAN_API_TOKEN"))
	if err != nil {
		log.Fatal(err)
	}

	lists, err := client.List.All(ctx)
	if err != nil {
		log.Fatal(err)
	}
	for _, item := range lists.List() {
		list := item.(map[string]any)
		fmt.Println(list["list_id"], list["list_name"], list["list_type"])
	}
}
```

Save it as `main.go` in a module and run it with the command above.

Most operations work on a list, so the list id from this answer is what you pass next. For
example this gives the number of subscribers on one:

```go
count, err := client.List.Count(ctx, newsman.ListCountParams{ListID: 12345})
```

There is nothing to close. The client keeps its connections open for the next call, as Go's
`net/http` does. Make one client when the program starts and share it: it is safe for use by
many goroutines at once.

## How calls look

The API has 212 operations in 17 namespaces; an operation is named `namespace.method`, for
example `subscriber.saveSubscribe`. Each namespace is a field of the client, with one method per
operation: `client.<Namespace>.<Method>(ctx, newsman.<Namespace><Method>Params{...})`.

```go
id, err := client.Subscriber.SaveSubscribe(ctx, newsman.SubscriberSaveSubscribeParams{
	ListID:    12345,
	Email:     "john@example.org",
	Firstname: newsman.Value("John"),                       // may be left unset
	Lastname:  newsman.Value("Doe"),                        // may be left unset
	IP:        "203.0.113.10",                              // the IP address the person subscribed from
	Props:     newsman.Any(map[string]any{"city": "Cluj"}), // properties, may be left unset
})
```

- **Names are in Go's spelling.** `subscriber.saveSubscribe` is
  `client.Subscriber.SaveSubscribe`, and its parameters are the fields of
  `newsman.SubscriberSaveSubscribeParams`. A field has the API name in its tag and in its doc
  comment: `ListID` is `list_id`, `IP` is `ip`.
- **The first argument is a `context.Context`.** It cancels the call or gives it a deadline;
  see [Concurrency](concurrency.md).
- **A required parameter is a plain field.** When the API takes several types for it (most
  ids are "integer or string"), the field is `any`: `ListID: 12345` and `ListID: "12345"` both
  work. A nil `any` is refused before anything is sent.
- **An optional parameter is a `newsman.Opt[T]`.** Left unset, it is not sent.
  `newsman.Value(v)` sends a value and `newsman.Null[T]()` sends null; for an `Opt[any]` write
  `newsman.Any(v)`. NewsMAN requires a few parameters even when they are empty (`firstname`,
  `lastname` and `props` of `subscriber.saveSubscribe`): these are `Opt` fields too, and the
  SDK sends null for the ones you leave unset.
- **GET or POST** is chosen by the SDK, as NewsMAN documents the operation. Do not build URLs
  by hand.
- **Settings for some calls only** (a shorter timeout, no retries) are made with
  `client.With(...)`, a copy of the client. See [Configuration](configuration.md).

  ```go
  quick, err := client.With(newsman.WithTimeout(5 * time.Second))
  if err != nil {
  	log.Fatal(err)
  }
  lists, err := quick.List.All(ctx) // 5 seconds for this call
  ```

### Answers

Every method returns a `newsman.Result`: the JSON NewsMAN sent, not decoded yet. Read it the
way that suits the answer:

| Method              | Gives                                                                  |
| ------------------- | ---------------------------------------------------------------------- |
| `Decode(&v)`        | The answer decoded into your own type, as `json.Unmarshal` does        |
| `Map()`, `List()`   | An object as `map[string]any`, a list as `[]any`; nil when it is not one |
| `String()`          | A JSON text as its text (an id, a link); other JSON as it is           |
| `Int()`             | A whole number; NewsMAN sends ids as numbers or as text, both are read |
| `Bool()`, `IsNull()` | A yes or no; an empty answer                                          |
| `Value()`, `Raw()`  | The decoded value; the JSON text                                       |

Numbers stay exact: inside `Map()`, `List()` and `Value()` they are `json.Number` values.
Decoding into a struct of your own is the usual way for an answer you read often:

```go
type mailingList struct {
	ID   json.Number `json:"list_id"`
	Name string      `json:"list_name"`
	Type string      `json:"list_type"` // "newsletter" or "sms"
}

func listsOf(ctx context.Context, client *newsman.Client) ([]mailingList, error) {
	result, err := client.List.All(ctx)
	if err != nil {
		return nil, err
	}
	var lists []mailingList
	err = result.Decode(&lists)
	return lists, err
}
```

NewsMAN sends some fields as a number in one answer and as text in another (`"list_id": 1` or
`"1"`). In a struct of your own, give such a field the type `json.Number`: it takes both. A
`string` field takes only the text, an `int` field only the number.

The reference has the answer of every operation, with an example: see
[Finding an operation](#finding-an-operation).

### A call by name

The same call can be made by the name of the API, which is handy when the operation comes from
configuration. The parameters are a `newsman.Params` (a `map[string]any`) under their API
names; a nil value is sent as null:

```go
subscriber, err := client.Call(ctx, "subscriber.getByEmail", newsman.Params{
	"list_id": 12345, "email": "john@example.org",
})
```

`Call` also sends an operation this version of the SDK does not know yet; it goes as POST.

### Answers as CSV

Three operations can answer with a CSV text in place of JSON. Each has a second method whose
name ends in `CSV` and returns the text: `client.Automation.StatsCSV`,
`client.List.SubscribersEvolutionCSV` and `client.Newsletter.AllCSV`. By name it is
`client.CallCSV(ctx, operation, params)`.

```go
csvText, err := client.Newsletter.AllCSV(ctx, newsman.NewsletterAllParams{ListID: 12345})
```

## Reading every page

Thirteen operations answer one page at a time, and they do not page the same way.
`client.Paginate` hides the difference: it is an iterator that asks for the pages as they are
needed and hands the items over one by one, to a plain `for ... range` loop.

```go
for subscriber, err := range client.Paginate(ctx, "subscriber.search", newsman.Params{
	"list_id": 12345, "keywords": "", "status": "subscribed",
}, newsman.PageSize(500)) {
	if err != nil {
		return err
	}
	fmt.Println(subscriber.Map()["email"])
}
```

- The operation is named as the API names it (`"subscriber.search"`), and the parameters by
  their API names.
- Pass the parameters of the operation without the paging ones (`limit`, `count` and the
  like): the SDK sets them. The position parameter (`start`, `before_timestamp`) may be given
  to begin further on.
- `newsman.PageSize(n)` is the number of items asked per call. Each operation has its own
  default and its own largest size; a size outside the range is an
  `*newsman.InvalidArgumentError`.
- Each item comes with an error. The error, when there is one, is the last pair: check it and
  stop.
- Nothing is sent until the loop starts. The loop ends at the first page that comes back
  shorter than the page size. Leaving the loop early (`break`) asks for no more pages.
- `newsman.PagedOperations()` lists the paged operations, and `newsman.PagingInfo(operation)`
  says how one of them pages. `Paginate` with any other operation gives an
  `*newsman.InvalidArgumentError`.

More about reading large amounts of data: [Data work](data-work.md).

## Finding an operation

- Your editor completes `client.` with the namespaces and their methods; the doc comment of each
  method has the description of the API, the answer and the error codes, and the doc comment of
  each field the parameter. `go doc` prints the same:

  ```sh
  go doc github.com/Newsman/newsman-sdk-go SubscriberAPI.SaveSubscribe
  go doc github.com/Newsman/newsman-sdk-go SubscriberSaveSubscribeParams
  ```

- On the command line, with the `newsman` tool (see [The command line tool](cli.md)):

  ```sh
  newsman list-methods subscriber
  newsman describe subscriber.saveSubscribe
  ```

- In code:

  ```go
  fmt.Println(newsman.Operations()) // every operation id

  info, ok := newsman.OperationInfo("subscriber.saveSubscribe")
  if ok {
  	fmt.Println(info.GoName, info.HTTPMethod, info.Risk) // Subscriber.SaveSubscribe POST write
  }

  op, ok := reference.Describe("subscriber.saveSubscribe") // package reference: the texts
  if ok {
  	fmt.Println(op.Summary)
  }
  ```

- [The reference](../reference/README.md) has a page per namespace: every operation with its
  call, its parameters, its answer, its error codes and what was seen in practice.
- [The NewsMAN API documentation](https://api.newsman.app/docs/en) has every operation, by
  namespace.

## When a call fails

Every call returns an error next to its answer; see [Errors](errors.md).

```go
subscriber, err := client.Subscriber.GetByEmail(ctx, newsman.SubscriberGetByEmailParams{
	ListID: 12345, Email: "john@example.org",
})
var apiErr *newsman.APIError
switch {
case errors.As(err, &apiErr):
	fmt.Println(apiErr.Code, apiErr.Message) // NewsMAN answered with an error
case err != nil:
	fmt.Println(err) // NewsMAN could not be reached, or its answer could not be read
default:
	fmt.Println(subscriber.Map()["status"])
}
```

Next: [Configuration](configuration.md)
