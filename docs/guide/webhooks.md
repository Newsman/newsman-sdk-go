# Webhooks

NewsMAN can call a URL of yours when something happens on a list: a subscription, an
unsubscribe, a bounce, a spam complaint. That is how your own database stays in step.

Such a URL is called a webhook. The program that answers it runs on your server. Package
`webhook` reads the events, with Go's `net/http` or any framework built on it.

## Setting the URL

In the NewsMAN account (list settings), or through the API:

```go
secret := os.Getenv("NEWSMAN_WEBHOOK_SECRET")

_, err := client.Webhook.SetListWebhook(ctx, newsman.WebhookSetListWebhookParams{
	ListID:     12345,
	WebhookURL: "https://example.org/newsman/webhook?secret=" + url.QueryEscape(secret),
	Events: []string{
		webhook.TypeSubscribe,
		webhook.TypeUnsubscribe,
		webhook.TypeBounce,
		webhook.TypeSpam,
	},
})
```

`os.Getenv("NEWSMAN_WEBHOOK_SECRET")` reads an environment variable: a named value the system
hands to a program when it starts. Secrets are kept there so that they are not written in the
code.

A list has one webhook: setting it replaces the one it had.
`client.Webhook.GetListWebhook` reads the current one and `client.Webhook.RemoveListWebhook`
removes it.

`Events` takes the names NewsMAN accepts for this operation: `import`, `subscribe`,
`newsletter_status`, `unsub`, `spam`, `bounce`, `view`, `click`, `whatsapp`.
`webhook.ListEvents()` gives this list, and the `webhook.Type...` constants hold each name.

NewsMAN does not sign these calls, so put a long random secret in the URL and check it before
you trust what arrives. You can also let only NewsMAN's own addresses reach that URL, in your
web server or firewall: ask NewsMAN for the IP addresses its webhooks come from. This prints a
secret you can use:

```sh
openssl rand -hex 24
```

## Receiving the events

NewsMAN sends a form POST with one field, `newsman_events`, that holds a JSON list of events.
Each event has a `type` and its fields under `data`:

```json
[
    { "type": "subscribe", "data": { "email": "john@example.org" } },
    { "type": "unsub", "data": { "email": "mary@example.org" } },
    { "type": "bounce", "data": { "email": "old@example.org", "hard_bounce": true } }
]
```

### With the handler of the package

`webhook.Handler` is an `http.Handler` for the webhook URL: it checks the secret, reads the
events and calls your function for each, in their order. This is a complete endpoint,
registered at NewsMAN as `https://example.org/newsman/webhook?secret=...`:

```go
package main

import (
	"context"
	"log"
	"net/http"
	"os"

	"github.com/Newsman/newsman-sdk-go/webhook"
)

func main() {
	http.Handle("POST /newsman/webhook", &webhook.Handler{
		Secret: os.Getenv("NEWSMAN_WEBHOOK_SECRET"), // the URL carries ?secret=...
		Handle: func(ctx context.Context, event webhook.Event) error {
			switch {
			case event.ShouldStopSending():
				// an unsubscribe, a spam complaint or a hard bounce: stop writing to event.Email()
			case event.IsSubscribe():
				// mark event.Email() as subscribed
			}
			return nil
		},
	})
	log.Fatal(http.ListenAndServe(":8000", nil))
}
```

The handler answers:

- 200 when every event was handled;
- 403 when the secret is wrong or missing;
- 413 when the body is larger than `MaxBytes` (5 MB, `webhook.DefaultMaxBytes`, unless you set
  another);
- 400 when the body does not hold a list of events;
- 500 when your function returns an error; the events after it are not handled.

`SecretParam` names another query parameter for the secret (default `secret`). Leave `Secret`
empty only when the URL is checked another way.

### In a handler of your own

Inside your own handler, or a framework that gives you the `*http.Request`, read the events with
`webhook.FromRequest`:

```go
func newsmanWebhook(w http.ResponseWriter, r *http.Request) {
	if !webhook.IsSecretValid(os.Getenv("NEWSMAN_WEBHOOK_SECRET"), r.URL.Query().Get("secret")) {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}
	events, err := webhook.FromRequest(r, 0) // 0: the default limit of 5 MB
	if err != nil {
		// The body is too large, does not hold a list of events, or could not be read.
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return
	}
	for _, event := range events {
		if event.ShouldStopSending() {
			// stop writing to event.Email()
		}
	}
	w.WriteHeader(http.StatusOK)
}
```

### The functions

| Function                                  | Give it                                                          |
| ----------------------------------------- | ---------------------------------------------------------------- |
| `FromRequest(r, maxBytes)`                | The `*http.Request`; it reads the body                           |
| `FromForm(form)`                          | The form fields, already read (`r.PostForm` after `r.ParseForm()`) |
| `FromBody(body, contentType, maxBytes)`   | The body of the request and its Content-Type header              |
| `Parse(text)`                             | The value of `newsman_events`: JSON text                         |
| `ParseValue(v)`                           | The value of `newsman_events`, already decoded from JSON         |
| `IsSecretValid(expected, given)`          | The secret you registered and the one the request carries        |

- Each of the first five gives a `[]webhook.Event`. An item of the list that has no `type` is
  left out.
- A request without the field `newsman_events` gives no events: it is not a NewsMAN webhook
  call.
- They return an `*newsman.InvalidArgumentError` when the field does not hold a list of events.
- The ones that take a body also return it when the body is larger than `maxBytes` (0 or less:
  5 MB).
- A JSON body is read too, for who forwards the events that way: the list itself, or
  `{"newsman_events": [...]}`.
- `IsSecretValid` compares in constant time, so the time it takes does not give the secret
  away. It is false when the expected secret is empty.

## The event

| Method                      | Meaning                                                                  |
| --------------------------- | ------------------------------------------------------------------------ |
| `Type()`                    | The type as NewsMAN names it: `subscribe`, `unsub`, `bounce`, `spam`...  |
| `Email()`                   | The address the event is about; `""` when it carries none                |
| `IsSubscribe()`             | A direct subscription or a confirmed one                                 |
| `IsUnsubscribe()`           | The person unsubscribed                                                  |
| `IsHardBounce()`            | A bounce NewsMAN marks as hard, or gives a reason for that is not soft   |
| `ShouldStopSending()`       | Unsubscribe, spam complaint or hard bounce                               |
| `SendID()`                  | On transactional mail: the send id the send answered with                |
| `Timestamp()`, `Date()`     | When it happened: seconds since 1970, and the same as a `time.Time` in UTC; `ok` is false without one |
| `NewsletterID()`            | On view, click and newsletter_status: the id of the newsletter           |
| `SubscriberID()`            | On view and click: the id of the subscriber                              |
| `Subject()`                 | The subject of the newsletter, or of the transactional message           |
| `Link()`                    | On click: the link that was clicked                                      |
| `ViewOnlineURL()`           | On view and click: the newsletter's "view online" page                   |
| `Firstname()`, `Lastname()` | The name of the subscriber, on view and click                            |
| `NewsletterStatus()`        | On newsletter_status: the new status, a number (5 is sent)               |
| `Meta(name)`                | One value of the `meta` part of the data: `subject`, `reason`, `ip`      |
| `Get(name)`, `Data()`       | Any other field of the event                                             |
| `Raw()`                     | The whole event as it was received                                       |

The types are `subscribe`, `subscribe_confirm`, `unsub`, `import`, `bounce`, `spam`, `view`,
`click`, `newsletter_status`, `whatsapp` and `reject`; the `webhook.Type...` constants hold
these names.

The payloads are not part of the published API reference. The methods above cover the fields
NewsMAN's own plugins and other integrations read, and the view, click and newsletter_status
events as NewsMAN describes them:

```json
[
    {
        "type": "view",
        "timestamp": 1765195320,
        "data": {
            "newsletter_id": 512345,
            "subject": "Winter sale",
            "view_online_url": "https://<short link domain>/aB3xY",
            "subscriber_id": 98765432,
            "email": "ana@example.org",
            "firstname": "Ana",
            "lastname": "Popescu"
        }
    },
    {
        "type": "click",
        "timestamp": 1765195377,
        "data": {
            "newsletter_id": 512345,
            "subject": "Winter sale",
            "view_online_url": "https://<short link domain>/aB3xY",
            "subscriber_id": 98765432,
            "email": "ana@example.org",
            "firstname": "Ana",
            "lastname": "Popescu",
            "link": "https://shop.example.org/promo?utm_source=newsman"
        }
    },
    { "type": "newsletter_status", "timestamp": 1765190400, "data": { "newsletter_id": 512345, "status": 5 } }
]
```

The status of a newsletter is the number `newsletter.all` gives (5 is sent). NewsMAN does not
send `whatsapp` events for now, though the event can be chosen. For anything else read the data
with `Data()` or `Get()` and log a few real events before you build on them. `json.Marshal`
writes the event as it was received. The type `reject` was seen on transactional mail: the
message was refused before it was sent.

An event without the field a method reads gives an empty value, not an error: the texts
(`Email()`, `SendID()`, `NewsletterID()`, `Subject()`, `Link()`...) are `""`, `Get()` and
`Meta()` give nil, and `Timestamp()`, `Date()` and `NewsletterStatus()` give `ok` false. Numbers
in the data are `json.Number` values.

Answer with a 2xx status as soon as you can, and do slow work after the answer, for example in
a queue.

## Trying the endpoint

Post the same form NewsMAN would, with events of your own. `curl` is a command line program
that makes HTTP requests; `--data-urlencode` makes it send a form POST:

```sh
curl 'http://localhost:8000/newsman/webhook?secret=SECRET' \
    --data-urlencode 'newsman_events=[{"type":"unsub","data":{"email":"mary@example.org"}}]'
```

In a test of your own code no server is needed. Read the events from text, or send a request to
the handler with `net/http/httptest`:

```go
events, err := webhook.Parse([]byte(`[{"type": "unsub", "data": {"email": "mary@example.org"}}]`))
if err != nil {
	return err
}
fmt.Println(events[0].Type(), events[0].Email(), events[0].ShouldStopSending()) // unsub mary@example.org true

form := url.Values{webhook.Field: {`[{"type": "unsub", "data": {"email": "mary@example.org"}}]`}}
request := httptest.NewRequest(http.MethodPost, "/newsman/webhook?secret=SECRET", strings.NewReader(form.Encode()))
request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
answer := httptest.NewRecorder()
handler := &webhook.Handler{Secret: "SECRET", Handle: func(ctx context.Context, event webhook.Event) error {
	return nil
}}
handler.ServeHTTP(answer, request)
fmt.Println(answer.Code) // 200
```

Next: [OAuth: connecting a customer's account](oauth.md)
