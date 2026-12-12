# Data work

Moving a lot of data between your systems and NewsMAN: a whole customer table in, a whole list
out, years of orders, the history of a list. This page is for the programs and the scheduled
jobs that do it.

The rule behind all of it: **never hold everything in memory, and never make one API call per
row.** The SDK reads your rows one at a time, sends them in large calls, and hands the answers
back one row at a time.

The examples use `ctx`, a `context.Context`, and `client`, a `*newsman.Client`: see
[Getting started](getting-started.md). The list id is 12345.

## Large imports

`newsman.SubscriberImporter` takes any number of rows and cuts them into calls that fit the
limits of NewsMAN. [Subscribers](subscribers.md) has the basics; here are the usual sources.

### From a CSV file

`encoding/csv`, from Go's standard library, reads a CSV file one record at a time. The first
record names the columns; the function below turns every other record into a map keyed by those
names, the shape the importer wants, and hands it over when the importer asks for it:

```go
// csvRows reads a CSV file with a header line, one row at a time.
func csvRows(path string) iter.Seq2[map[string]any, error] {
	return func(yield func(map[string]any, error) bool) {
		file, err := os.Open(path)
		if err != nil {
			yield(nil, err)
			return
		}
		defer file.Close()
		reader := csv.NewReader(file)
		header, err := reader.Read()
		if err != nil {
			yield(nil, err)
			return
		}
		for {
			record, err := reader.Read()
			if err == io.EOF {
				return
			}
			if err != nil {
				yield(nil, err)
				return
			}
			row := make(map[string]any, len(header))
			for i, name := range header {
				if i < len(record) {
					row[name] = record[i]
				}
			}
			if !yield(row, nil) {
				return
			}
		}
	}
}

func importFile(ctx context.Context, client *newsman.Client) ([]string, error) {
	importer, err := newsman.NewSubscriberImporter(client)
	if err != nil {
		return nil, err
	}
	return importer.ImportSeq(ctx, 12345, csvRows("subscribers.csv"))
}
```

The column `email` is required. `firstname`, `lastname` and `ip` are the standard ones, and any
other column is saved as a property of the subscriber. A file that cannot be read stops the
import with the error of the file.

### From a database

The rows of `database/sql` come one at a time. Turn each into a map inside an iterator, and the
table is never whole in memory:

```go
func customers(ctx context.Context, db *sql.DB) iter.Seq2[map[string]any, error] {
	return func(yield func(map[string]any, error) bool) {
		rows, err := db.QueryContext(ctx,
			"SELECT email, first_name, city FROM customers WHERE newsletter = 1 ORDER BY id")
		if err != nil {
			yield(nil, err)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var email, firstName, city string
			err := rows.Scan(&email, &firstName, &city)
			if !yield(map[string]any{"email": email, "firstname": firstName, "city": city}, err) || err != nil {
				return
			}
		}
		if err := rows.Err(); err != nil {
			yield(nil, err)
		}
	}
}

func importCustomers(ctx context.Context, client *newsman.Client, db *sql.DB, segmentID int) ([]string, error) {
	importer, err := newsman.NewSubscriberImporter(client)
	if err != nil {
		return nil, err
	}
	return importer.ImportSeq(ctx, 12345, customers(ctx, db), newsman.ImportSegments(segmentID))
}
```

Any driver of `database/sql` (PostgreSQL, MySQL, SQLite) is read the same way.

### How much fits, and how fast

- One call carries at most 50000 rows and 15 MB by default; NewsMAN accepts up to 100000 rows
  and 20 MB (`newsman.NewSubscriberImporter(client, newsman.ImportLinesPerCall(100_000))`).
- NewsMAN accepts 30 import calls an hour for an account. So an hour moves 1.5 million rows at
  the default size, 3 million at the largest.
- Past the limit, the call fails with a rate limit error, and the import stops with an
  `*newsman.ImportInterruptedError` that says how far it got. To make the SDK wait instead,
  give the client a rate limiter that is allowed to wait that long:

  ```go
  limiter, err := newsman.NewMemoryRateLimiter(1, time.Hour) // may wait up to an hour before a call
  if err != nil {
  	return err
  }
  patient, err := client.With(newsman.WithRateLimiter(limiter))
  if err != nil {
  	return err
  }
  importer, err := newsman.NewSubscriberImporter(patient)
  ```

- NewsMAN imports in the background: `Import` returns when the data is handed over, not when
  it is imported. `Wait` waits for the result.

### Picking up after a failure

When an import stops part-way, the error says how many rows, counted from the start, NewsMAN
already has. Skip that many, and send only the rest again:

```go
importer, err := newsman.NewSubscriberImporter(client)
if err != nil {
	return err
}
rows := []map[string]any{{"email": "john@example.org"}, {"email": "ana@example.org"}}

ids, err := importer.Import(ctx, 12345, rows)
var stopped *newsman.ImportInterruptedError
if errors.As(err, &stopped) {
	ids = stopped.ImportIDs
	// Later, once the cause is gone:
	more, err := importer.Import(ctx, 12345, rows[stopped.SubscribersSent:])
	if err != nil {
		return err
	}
	ids = append(ids, more...)
} else if err != nil {
	return err
}
```

The rows must come in the same order both times. With a database, sort the query.

### An import that starts later

`newsman.ImportDelay` hands the data over now and lets NewsMAN start the work later, for
example at night:

```go
importer, err := newsman.NewSubscriberImporter(client)
if err != nil {
	return err
}
ids, err := importer.Import(ctx, 12345, []map[string]any{{"email": "john@example.org"}},
	newsman.ImportDelay(6*time.Hour))
```

## Exports and CSV downloads

For a full copy of a list, an export is faster and lighter than paging through it. A
`download.*` operation gives a link, and NewsMAN builds the CSV file when the link is opened.
The link works from the IP address that asked for it, for one hour.

Row by row, with nothing kept:

```go
link, err := client.Download.Subscribed(ctx, newsman.DownloadSubscribedParams{ListID: 12345})
if err != nil {
	return err
}
domains := map[string]int{}
for row, err := range newsman.ReadCSVRows(ctx, link.String()) {
	if err != nil {
		return err
	}
	_, domain, _ := strings.Cut(row["email"], "@")
	domains[domain]++
}
fmt.Println(domains)
```

Into a file, for another program:

```go
link, err := client.Download.UnsubscribedAll(ctx, newsman.DownloadUnsubscribedAllParams{ListID: 12345})
if err != nil {
	return err
}
size, err := newsman.SaveCSVFile(ctx, link.String(), "unsubscribed.csv")
```

- Every value of a row is text, as it is in the file.
- NewsMAN needs time to build a large file. Both functions accept ten minutes of silence from
  it; `newsman.DownloadTimeout(d)` changes that:
  `newsman.SaveCSVFile(ctx, link, path, newsman.DownloadTimeout(30*time.Minute))`.
- A download that breaks gives an error in the middle of the loop. `SaveCSVFile` leaves a file
  that was already at that path as it was.
- Open the link from the machine that made the API call. From another IP address it answers
  404, which comes as an `*newsman.InvalidResponseError`. When your API client goes through a
  proxy, give the download the same `*http.Client`:
  `newsman.WithDownloadTransport(newsman.NewHTTPDownloadTransport(hc))`.

The download operations are listed in [Subscribers](subscribers.md).

### Reports as CSV

Three operations can answer with CSV text directly, with no link: the statistics of automations,
the evolution of a list, and the newsletters of a list. The text is small enough to read at
once:

```go
csvText, err := client.Newsletter.AllCSV(ctx, newsman.NewsletterAllParams{ListID: 12345})
if err != nil {
	return err
}
records, err := csv.NewReader(strings.NewReader(csvText)).ReadAll()
if err != nil {
	return err
}
for _, record := range records {
	fmt.Println(record)
}
```

The other two are `client.Automation.StatsCSV` and `client.List.SubscribersEvolutionCSV`.

## Paging iterators

Thirteen operations return one page at a time. `client.Paginate` reads them all the same way:
it is an iterator, an `iter.Seq2[newsman.Result, error]` that a `for ... range` loop asks for one
item after another. It fetches a page only when the loop reaches it.

```go
var firstTen []newsman.Result
for row, err := range client.Paginate(ctx, "subscriber.search", newsman.Params{
	"list_id": 12345, "keywords": "", "status": "subscribed",
}) {
	if err != nil {
		return err
	}
	firstTen = append(firstTen, row)
	if len(firstTen) == 10 {
		break // reads one page, and stops there
	}
}
```

- Give `newsman.PageSize` the largest value the operation takes when you read everything: fewer
  calls. `newsman.PagingInfo(operation)` says what it is.

  ```go
  how, ok := newsman.PagingInfo("subscriber.search")
  if ok {
  	fmt.Println(how.DefaultSize, how.MaxSize) // 1000 1000
  }
  fmt.Println(newsman.PagedOperations()) // the thirteen paged operations
  ```

- A page that fails after earlier ones were read gives its error at that point of the loop;
  the items before it were already handed over. A read is retried like any other read first.
- Each item is a `newsman.Result`: `row.Map()` for its fields, or `row.Decode(&v)` into a type
  of your own.

### Histories

Four operations return a history, newest entry first, and page by time: what happened on a
list (`list.subscribersHistory`), to the recipients of a newsletter
(`newsletter.subscribersHistory`), and to transactional emails (`transactional.emailHistory`,
`transactional.accountHistory`). Their paging has corners (timestamps with decimals, entries
that share a moment), and `Paginate` knows them: use it, and do not page by hand.

```go
actions := map[string]int{}
for entry, err := range client.Paginate(ctx, "list.subscribersHistory", newsman.Params{
	"list_id": 12345,
}, newsman.PageSize(5000)) {
	if err != nil {
		return err
	}
	action, _ := entry.Map()["action"].(string)
	actions[action]++
}
fmt.Println(actions) // map[subscribe:1840 unsubscribe:95 view:22010 ...]
```

- To read only what is new since the last run, stop the loop at the first entry you already
  have: the entries come newest first.
- NewsMAN keeps the history of a list only for a list that has it switched on, a setting
  NewsMAN sets on request. Without it the answer is empty: do not read an empty history as
  "nothing happened".

## Order history

When a shop is first connected, NewsMAN needs its past orders. `OrderSync.SaveOrders` takes any
number of them, from an iterator, and sends 1000 in a call:

```go
// pastOrders reads the orders of the shop one at a time. An order that cannot be sent is
// written down in refused and left out.
func pastOrders(ctx context.Context, db *sql.DB, refused map[any]error) iter.Seq[newsman.Order] {
	return func(yield func(newsman.Order) bool) {
		rows, err := db.QueryContext(ctx, "SELECT id, email, total, created FROM orders ORDER BY id")
		if err != nil {
			refused["query"] = err
			return
		}
		defer rows.Close()
		for rows.Next() {
			var id int
			var email, total, created string
			if err := rows.Scan(&id, &email, &total, &created); err != nil {
				refused["scan"] = err
				return
			}
			order, err := newsman.CreateOrder(newsman.OrderData{
				OrderNo:   id,
				Email:     email,
				Total:     json.Number(total), // the exact decimal of the database
				Currency:  "EUR",
				CreatedAt: newsman.Any(created),
				Products:  linesOf(ctx, db, id),
			})
			if err != nil {
				refused[id] = err // no email, no products...: go on with the next order
				continue
			}
			if !yield(order) {
				return
			}
		}
	}
}

func linesOf(ctx context.Context, db *sql.DB, orderID int) []newsman.OrderProduct {
	rows, err := db.QueryContext(ctx, "SELECT sku, quantity, price FROM lines WHERE order_id = ?", orderID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var products []newsman.OrderProduct
	for rows.Next() {
		var sku, price string
		var quantity int
		if rows.Scan(&sku, &quantity, &price) == nil {
			products = append(products, newsman.OrderProduct{ID: sku, Quantity: quantity, Price: json.Number(price)})
		}
	}
	return products
}

func sendPastOrders(ctx context.Context, client *newsman.Client, db *sql.DB) error {
	sync, err := newsman.NewOrderSync(client, newsman.WithOrdersPerCall(5000)) // the most NewsMAN takes
	if err != nil {
		return err
	}
	refused := map[any]error{}
	results, err := sync.SaveOrders(ctx, 12345, pastOrders(ctx, db, refused))
	if err != nil {
		return err // the orders of the earlier calls are already with NewsMAN
	}
	notSaved := 0
	for _, result := range results {
		if !result.Saved {
			notSaved++
		}
	}
	fmt.Println(len(results), "orders sent,", notSaved, "not saved,", len(refused), "not sent")
	return nil
}
```

- A price column read as text goes in as a `json.Number`: it is sent with its own digits. A date
  column read as a `time.Time` or as text goes in `CreatedAt` as it is. See
  [Ecommerce](ecommerce.md).
- `newsman.CreateOrder` returns an `*newsman.InvalidArgumentError` for an order it cannot send
  (no email, no products). In a long load, write the order number down and go on to the next
  order, as above.
- The calls that save orders do not count against the rate limit of the account.
- NewsMAN saves the orders in the background, and knows an order by its order number.

## A scheduled job

A job that runs every night from cron or a scheduler, complete: it reads the token from the
environment, logs what it does, and ends with an exit code the scheduler can read (0 when it
worked).

```go
package main

import (
	"context"
	"fmt"
	"iter"
	"log/slog"
	"os"
	"os/signal"
	"time"

	newsman "github.com/Newsman/newsman-sdk-go"
)

// newCustomers reads the customers who signed up since the last run, from your own database.
func newCustomers() iter.Seq2[map[string]any, error] {
	return func(yield func(map[string]any, error) bool) {
		yield(map[string]any{"email": "john@example.org", "firstname": "John", "city": "Cluj"}, nil)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	limiter, err := newsman.NewMemoryRateLimiter(1, 2*time.Minute)
	if err != nil {
		return err
	}
	client, err := newsman.New(os.Getenv("NEWSMAN_API_TOKEN"),
		newsman.WithTimeout(2*time.Minute),
		newsman.WithRateLimiter(limiter),
		newsman.WithUserAgentSuffix("nightly-sync/1.0"),
		newsman.WithLogger(logger),
	)
	if err != nil {
		return err
	}
	importer, err := newsman.NewSubscriberImporter(client)
	if err != nil {
		return err
	}
	ids, err := importer.ImportSeq(ctx, 12345, newCustomers())
	if err != nil {
		return err
	}
	statuses, err := importer.Wait(ctx, ids, newsman.ImportWaitTimeout(30*time.Minute))
	if err != nil {
		return err
	}
	if !newsman.ImportsFinished(statuses) {
		return fmt.Errorf("not every import finished: %v", statuses)
	}
	logger.Info("Imported", "imports", ids)
	return nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(ctx, logger); err != nil {
		logger.Error("The import failed", "error", err)
		stop()
		os.Exit(1)
	}
}
```

- Give a job a longer timeout than a web page would get: nobody is waiting, and a large call
  takes time.
- `WithUserAgentSuffix` names the job in the calls NewsMAN receives, which helps when you ask
  NewsMAN's support about one.
- The same import from the command line, with nothing to write:
  `newsman import 12345 subscribers.csv --wait`. See [The command line tool](cli.md).

Next: [Where it runs](go.md)
