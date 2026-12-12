# Concurrency

Go has one way to wait for the network: a call blocks its goroutine until the answer comes, and
other goroutines run meanwhile. So the SDK has one client, and no separate "async" one.

## One client for the whole program

Make the client once, when the program starts, and share it. A `*newsman.Client` is safe for
use by many goroutines at once, and so are the helpers made from it (`TransactionalMailer`,
`SubscriberImporter`, `OrderSync`, the `MemoryRateLimiter`, the tools of package `agent`, the
`oauth.Client`). The one exception is `tracking.Script`: it is made for one page view.

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"sync"

	newsman "github.com/Newsman/newsman-sdk-go"
)

func main() {
	ctx := context.Background()
	client, err := newsman.New(os.Getenv("NEWSMAN_API_TOKEN"))
	if err != nil {
		log.Fatal(err)
	}

	listIDs := []int{12345, 12346}
	counts := make([]string, len(listIDs))
	var wg sync.WaitGroup
	for i, id := range listIDs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			count, err := client.List.Count(ctx, newsman.ListCountParams{ListID: id})
			if err != nil {
				counts[i] = err.Error()
				return
			}
			counts[i] = count.String()
		}()
	}
	wg.Wait()
	fmt.Println(counts)
}
```

- The client uses Go's `net/http`, which keeps connections open and shares them between the
  goroutines.
- Every call counts against the rate limits of the account, whichever goroutine makes it. Keep
  the number of goroutines that call NewsMAN small (a handful), or give the client a
  `newsman.MemoryRateLimiter`, which counts the calls of all of them; see
  [Configuration](configuration.md).
- For many subscribers or many orders, do not start a goroutine per item: the
  `SubscriberImporter` and the `OrderSync` send them in large calls.
- The SDK starts no goroutine that outlives a call.

## Contexts

Every method that may touch the network takes a `context.Context` first. The context is how a
call is stopped from outside:

- **A deadline.** `context.WithTimeout` gives the call (and its retries, and the waits between
  them) a time limit of your own, shorter than the timeout of the client.
- **Cancel.** `context.WithCancel` gives a function that stops the call at once; so does the
  context of an `*http.Request` when the visitor goes away.
- **A whole job.** One context for a job that makes many calls stops them all: an import, the
  pages of a `Paginate` loop, a CSV download.

```go
func countWithin(ctx context.Context, client *newsman.Client, listID int) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	count, err := client.List.Count(ctx, newsman.ListCountParams{ListID: listID})
	if errors.Is(err, context.DeadlineExceeded) {
		return "", fmt.Errorf("NewsMAN did not answer within 3 seconds: %w", err)
	}
	return count.String(), err
}
```

In a web handler, pass the context of the request: when the visitor goes away, the call stops.

```go
func subscribeHandler(client *newsman.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, err := client.Subscriber.SaveSubscribe(r.Context(), newsman.SubscriberSaveSubscribeParams{
			ListID: 12345, Email: r.FormValue("email"), IP: "0.0.0.0",
		})
		if err != nil {
			http.Error(w, "Please try again later.", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
```

A call stopped by its context returns an `*newsman.TransportError` with `Code` `"CANCELED"`,
or the error of the context itself when it ended during a wait (between two retries, in the
rate limiter). Both match `errors.Is(err, context.Canceled)` or
`errors.Is(err, context.DeadlineExceeded)`. See [Errors](errors.md).

Stopping a call does not undo what NewsMAN already received: a write that reached NewsMAN before
the cancel may be done.

## Stopping a program cleanly

`signal.NotifyContext` gives a context that ends on Ctrl+C. A job that passes it to its calls
stops between two calls and returns:

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"

	newsman "github.com/Newsman/newsman-sdk-go"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	client, err := newsman.New(os.Getenv("NEWSMAN_API_TOKEN"))
	if err != nil {
		log.Fatal(err)
	}
	n := 0
	for _, err := range client.Paginate(ctx, "subscriber.search", newsman.Params{
		"list_id": 12345, "keywords": "", "status": "subscribed",
	}) {
		if err != nil {
			log.Fatal(err) // a NewsMAN error, or the context ended (Ctrl+C)
		}
		n++
	}
	fmt.Println(n, "subscribers")
}
```

Next: [Data work](data-work.md)
