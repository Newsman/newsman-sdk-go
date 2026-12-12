# Subscribers

The examples on this page use `ctx`, a `context.Context`, `client`, a `*newsman.Client`, and
the list id 12345: see [Getting started](getting-started.md).

## Subscribe

```go
id, err := client.Subscriber.SaveSubscribe(ctx, newsman.SubscriberSaveSubscribeParams{
	ListID:    12345,
	Email:     "john@example.org",
	Firstname: newsman.Value("John"),
	Lastname:  newsman.Value("Doe"),
	IP:        "203.0.113.7", // the address the person subscribed from
	Props:     newsman.Any(map[string]any{"city": "Cluj", "tag_vip": "1"}),
})
if err != nil {
	return err
}
fmt.Println("subscriber", id.String())
```

- The call subscribes the person directly. For a subscription that waits for a click in a
  confirmation email, see the next section.
- An address that is already on the list is updated: the names and props given replace the
  stored ones, and an address that had unsubscribed is subscribed again. So call it only when
  the person asked for it.
- `Firstname`, `Lastname` and `Props` may be left unset. NewsMAN wants them present, so the SDK
  sends null for the ones you leave unset.
- `Props` are the custom properties of the subscriber; a key that starts with `tag_` sets a tag.
- `IP` is the address the person subscribed from. On a server it is the address the request of
  the visitor came from. NewsMAN refuses an empty value, `127.0.0.1` and text that is not an IP
  address (error code 122). When the address is not known, send `0.0.0.0`.
- Addresses at `example.com` are refused (error code 123). For your own tests use a domain you
  own.
- The answer is the id of the subscriber.

### With a confirmation email (double opt-in)

```go
_, err := client.Subscriber.InitSubscribe(ctx, newsman.SubscriberInitSubscribeParams{
	ListID:    12345,
	Email:     "john@example.org",
	Firstname: newsman.Value("John"),
	Lastname:  newsman.Value("Doe"),
	IP:        "203.0.113.7",
	Options:   newsman.Any(map[string]any{"segments": []any{segmentID}}), // may be left unset
})
```

NewsMAN sends the confirmation email; the person is subscribed only after the click. `Options`
may hold `form_id` (the NewsMAN form whose confirmation email and settings are used),
`template_id`, `segments` and `check_already_subscribed`. Leave `form_id` out when you have
none: an unknown form id makes the call fail. At most 100 calls an hour.

## Unsubscribe

```go
_, err := client.Subscriber.SaveUnsubscribe(ctx, newsman.SubscriberSaveUnsubscribeParams{
	ListID: 12345,
	Email:  "john@example.org",
	IP:     "203.0.113.7", // "0.0.0.0" when the address of the person is not known
})
```

An address that is not on the list is an error (code 121). `client.Subscriber.SaveUnsubscribeByID`
does the same from a subscriber id, and `client.Subscriber.InitUnsubscribe` sends the person an
email with a link that confirms the unsubscribe.

## Look up

```go
type subscriber struct {
	ID     json.Number       `json:"subscriber_id"`
	Email  string            `json:"email"`
	Status string            `json:"status"` // "subscribed", "unsubscribed"...
	Props  map[string]string `json:"props"`
}

func lookUp(ctx context.Context, client *newsman.Client, email string) (*subscriber, error) {
	result, err := client.Subscriber.GetByEmail(ctx, newsman.SubscriberGetByEmailParams{
		ListID: 12345, Email: email,
	})
	var apiErr *newsman.APIError
	if errors.As(err, &apiErr) && apiErr.Code == 121 {
		return nil, nil // there is no such subscriber on the list
	}
	if err != nil {
		return nil, err
	}
	var s subscriber
	if err := result.Decode(&s); err != nil {
		return nil, err
	}
	return &s, nil
}
```

The answer is the JSON object NewsMAN returns: `subscriber_id`, `list_id`, `email`, `status`,
`subscribe_date`, `firstname`, `lastname`, `ip`, `tags` and `props`. Every value in `props`
comes back as text. `client.Subscriber.Get` gives the same from a subscriber id.

The API names the same fields differently from one operation to the next: `subscriber_id` or
`abonat_id`, `status` or `subscription_status`, `subscribe_date` or `subscription_date`. Decode
each answer into a type made for it, or read the fields through `result.Map()`.

## Properties, tags, segments

```go
_, err := client.Subscriber.UpdateProp(ctx, newsman.SubscriberUpdatePropParams{
	SubscriberID: 98765, PropName: "city", PropValue: "Iasi",
})
if err != nil {
	return err
}
_, err = client.Subscriber.AddTag(ctx, newsman.SubscriberAddTagParams{SubscriberID: 98765, Tag: "vip"})
if err != nil {
	return err
}
_, err = client.Subscriber.AddToSegment(ctx, newsman.SubscriberAddToSegmentParams{
	SubscriberID: 98765, SegmentID: segmentID,
})
if err != nil {
	return err
}

segments, err := client.Segment.All(ctx, newsman.SegmentAllParams{ListID: 12345}) // at most 20 calls a minute
```

A segment has `segment_id` and `segment_name`.

## Many subscribers: import

Never loop over `SaveSubscribe` for more than a handful of people: use an import. NewsMAN does
the work in the background, and the SDK cuts the data into calls that stay under the limits of
the API (100000 lines and 20 MB per call; 30 import calls an hour).

```go
importer, err := newsman.NewSubscriberImporter(client)
if err != nil {
	return err
}
ids, err := importer.Import(ctx, 12345, []map[string]any{
	{"email": "john@example.org", "firstname": "John", "city": "Cluj"},
	{"email": "ana@example.org", "firstname": "Ana", "city": "Iasi"},
}, newsman.ImportSegments(segmentID))
if err != nil {
	return err
}

statuses, err := importer.Wait(ctx, ids) // optional: wait for NewsMAN
if err != nil {
	return err
}
if !newsman.ImportsFinished(statuses) {
	fmt.Println(statuses) // an import failed, or the time ran out
}
```

`email` is required in every row; `firstname`, `lastname` and `ip` are the usual others; any
other key is saved as a property. A value that is an unset `newsman.Opt` is left out.

`Import` takes more options:

- `newsman.ImportSegments(ids...)`: the segments the subscribers are added to, by id. A tag is
  set with the `tag_` prefix, for example `"tag_vip"`.
- `newsman.ImportDelay(d)`: NewsMAN starts the imports after this long (whole seconds).

By default one call carries at most 50000 rows and 15 MB.
`newsman.NewSubscriberImporter(client, newsman.ImportLinesPerCall(n), newsman.ImportBytesPerCall(n))`
changes that, up to the limits of NewsMAN (`newsman.MaxImportLinesPerCall`,
`MaxImportBytesPerCall`). For another timeout on the calls of the import, give the importer a
copy of the client: `client.With(newsman.WithTimeout(2 * time.Minute))`.

### Rows that do not fit in memory

`ImportSeq` takes the rows as an iterator, an `iter.Seq2[map[string]any, error]`: a function
that hands over one row at a time, and is asked for the next one only when it is needed. With
it the rows of a large table are never all in memory at once.

```go
// customers reads your database a page at a time and hands over one row at a time.
func customers(db *sql.DB) iter.Seq2[map[string]any, error] {
	return func(yield func(map[string]any, error) bool) {
		rows, err := db.Query("SELECT email, first_name, city FROM customers WHERE newsletter = 1")
		if err != nil {
			yield(nil, err)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var email, firstName, city string
			err := rows.Scan(&email, &firstName, &city)
			if !yield(map[string]any{"email": email, "firstname": firstName, "city": city}, err) {
				return
			}
		}
		if err := rows.Err(); err != nil {
			yield(nil, err)
		}
	}
}

func importCustomers(ctx context.Context, client *newsman.Client, db *sql.DB) ([]string, error) {
	importer, err := newsman.NewSubscriberImporter(client)
	if err != nil {
		return nil, err
	}
	return importer.ImportSeq(ctx, 12345, customers(db))
}
```

An error from the iterator stops the import. More ways to feed an import (a CSV file, a nightly
job): [Data work](data-work.md).

### Following the imports

`Import` answers with the ids of the imports NewsMAN queued. `Wait` asks NewsMAN for their
status every few seconds, until all of them are finished or failed, or until the time is up.
When the time is up it does not fail: it returns the last status of each import.

```go
importer, err := newsman.NewSubscriberImporter(client)
if err != nil {
	return err
}
ids, err := importer.Import(ctx, 12345, []map[string]any{{"email": "john@example.org"}})
if err != nil {
	return err
}

statuses, err := importer.Wait(ctx, ids,
	newsman.ImportWaitTimeout(2*time.Minute),   // the longest wait (default ten minutes)
	newsman.ImportWaitInterval(10*time.Second), // between two rounds of status calls (default 5 s)
)
if err != nil {
	return err
}
for id, status := range statuses {
	if status.Status != newsman.ImportStateFinished {
		fmt.Println(id, status.Status) // "new", "running" or "error"
	}
}
```

An `ImportStatus` has `Status` (`ImportStateNew`, `ImportStateRunning`, `ImportStateFinished` or
`ImportStateError`), `TotalRows` and `Data`, the counters of NewsMAN as JSON. To ask once,
without waiting: `client.Import.Status(ctx, newsman.ImportStatusParams{ImportID: id})`.

### When an import stops part-way

A large import goes out in several calls. When something fails after the first ones went
through (a row without an email, a rate limit, the source of the rows), `Import` returns an
`*newsman.ImportInterruptedError`:

```go
importer, err := newsman.NewSubscriberImporter(client)
if err != nil {
	return err
}
rows := []map[string]any{{"email": "john@example.org"}, {"email": "ana@example.org"}}

_, err = importer.Import(ctx, 12345, rows)
var stopped *newsman.ImportInterruptedError
if errors.As(err, &stopped) {
	fmt.Println(stopped.ImportIDs)       // the imports NewsMAN already runs
	fmt.Println(stopped.SubscribersSent) // how many rows, from the start, they cover
	fmt.Println(errors.Unwrap(stopped))  // what went wrong
}
```

Send again only the rows after `SubscribersSent`. A failure before anything was sent comes as
the plain error: an `*newsman.InvalidArgumentError` for a row that has no email, or the error
of the call.

From the command line: `newsman import 12345 subscribers.csv --wait`.

## Reading many subscribers

Paged operations differ in how they page. `client.Paginate` hides that and gives one item at a
time, to a `for ... range` loop; the pages are fetched as the loop needs them.

```go
for row, err := range client.Paginate(ctx, "subscriber.search", newsman.Params{
	"list_id": 12345, "keywords": "example.org", "status": "subscribed",
}) {
	if err != nil {
		return err
	}
	fmt.Println(row.Map()["abonat_id"], row.Map()["email"])
}
```

`keywords` may be an empty text (every address). `since` may be left out. The SDK sets the
paging parameters itself; the number of items fetched per call is `newsman.PageSize(n)`. A row
has `abonat_id` (the subscriber id), `email`, `firstname`, `lastname`, `subscription_status` and
`subscription_date`.

The API has no "every status" value: `status` is required and takes one of `subscribed`,
`unsubscribed`, `bounced`, `inactivated`. To read a whole list, ask once per status:

```go
byEmail := map[string]map[string]any{}
for _, status := range []string{"subscribed", "unsubscribed", "bounced", "inactivated"} {
	for row, err := range client.Paginate(ctx, "subscriber.search", newsman.Params{
		"list_id": 12345, "keywords": "", "status": status,
	}) {
		if err != nil {
			return err
		}
		item := row.Map()
		email, ok := item["email"].(string)
		if !ok { // a subscriber with two records: the values are lists
			if both, _ := item["email"].([]any); len(both) > 0 {
				email, _ = both[0].(string)
			}
		}
		byEmail[email] = item
	}
}
```

What the API was seen to do here:

- A status it does not know is read as `subscribed`, without an error. Check the spelling.
- `spam` returned the same rows as `unsubscribed`.
- A subscriber that has two records on the list comes back as one row whose values are lists
  (`"email": ["a@b.c", "a@b.c"]`). The check above is for it.
- With `list.getSubscribers`, the status `inactivated` returned nothing, while
  `subscriber.search` returned the inactive addresses.
- `list.count` is a little behind the number of rows with the status `subscribed`.

For a full copy of a large list an export is the better tool: see below.

## Exports

The `download.*` operations return a link to a CSV file that NewsMAN builds when the link is
opened. The link works only from the IP address that called the API, for one hour and at most
100 downloads; after that it answers 404.

`newsman.ReadCSVRows` reads the file behind the link row by row. The first row of the file names
the columns, and every row comes as a `map[string]string` keyed by those names:

```go
link, err := client.Download.Unsubscribed(ctx, newsman.DownloadUnsubscribedParams{ListID: 12345})
if err != nil {
	return err
}
for row, err := range newsman.ReadCSVRows(ctx, link.String()) {
	if err != nil {
		return err
	}
	fmt.Println(row["email"])
}
```

The file is read as a stream: in pieces, as they arrive from the network, never whole in
memory. So the rows come while the file is still downloading, and a failure on the network shows
up in the middle of the loop, after some rows were handed over. Leaving the loop early (`break`)
stops the download.

To keep the file, use `newsman.SaveCSVFile`:

```go
link, err := client.Download.Subscribed(ctx, newsman.DownloadSubscribedParams{ListID: 12345})
if err != nil {
	return err
}
size, err := newsman.SaveCSVFile(ctx, link.String(), "subscribed.csv") // the size, in bytes
```

A file already at that path is replaced only when the download succeeded.

- Both take `newsman.DownloadTimeout(d)`: the longest silence accepted; default ten minutes
  (`newsman.DefaultDownloadTimeout`), because NewsMAN builds the file first.
- Both refuse a link that is not an `https` URL (`*newsman.InvalidArgumentError`). A download
  that fails on the network is an `*newsman.TransportError`. A link that answers anything but
  the file is an `*newsman.InvalidResponseError`: it answers 404 once it expired, or when it is
  opened from another IP address.
- Each call opens the link again, and counts as one of its 100 downloads.
- The token is not sent with the download: the link is all it needs.
- `newsman.WithDownloadTransport(t)` makes the download another way, for example with the
  `*http.Client` your API client uses: `newsman.NewHTTPDownloadTransport(hc)`.

The operations, all on `client.Download`:

| File                                   | Method                                               |
| -------------------------------------- | ---------------------------------------------------- |
| Subscribed (active and not bounced)    | `Subscribed(ctx, DownloadSubscribedParams{...})`     |
| Subscribed, of one segment             | `Segment(ctx, DownloadSegmentParams{...})`           |
| Unsubscribed through a newsletter link | `Unsubscribed(ctx, DownloadUnsubscribedParams{...})` |
| Unsubscribed, by any method            | `UnsubscribedAll(ctx, ...)`                          |
| Bounced                                | `Bounced(ctx, ...)`                                  |
| Reported a newsletter as spam          | `ReportedSpam(ctx, ...)`                             |
| By your own criteria                   | `Search(ctx, DownloadSearchParams{...})`             |

There is also one per newsletter: `NewsletterSent`, `NewsletterViewed`, `NewsletterClicked`,
`NewsletterBounced`, `NewsletterUnsubscribes` and `NewsletterReportedSpam`. The
[reference](../reference/download.md) has the parameters of each. With `download.search` the
link can also work from other IP addresses and for a longer time.

Next: [Messages](messages.md)
