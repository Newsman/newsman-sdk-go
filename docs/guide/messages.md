# Messages: transactional email, SMS, WhatsApp

These operations deliver messages to real people. Test with addresses and numbers of your own.

The examples use `ctx`, a `context.Context`, `client`, a `*newsman.Client`, and the list id
12345: see [Getting started](getting-started.md).

## Transactional email

A transactional email (order confirmation, password reset) is sent through the SMTP account of
a list. The message is a `newsman.Email`, and a `newsman.TransactionalMailer` sends it:

```go
mailer, err := newsman.NewTransactionalMailer(client, 12345)
if err != nil {
	return err
}
results, err := mailer.Send(ctx, newsman.Email{
	From: newsman.Address{Email: "shop@example.org", Name: "My Shop"},
	To: []newsman.Recipient{
		{Email: "john@example.org", Name: "John", Params: map[string]any{"order": "1042"}},
	},
	Subject:        "Your order {{order}}",
	HTML:           "<p>Thank you for order {{order}}.</p>",
	Text:           "Thank you for order {{order}}.",
	TemplateEngine: "handlebars",
	ReplyTo:        &newsman.Address{Email: "support@example.org", Name: "Support"},
})
if err != nil {
	return err
}
for _, result := range results {
	if result.Status != "queued" {
		fmt.Println(result.Email, "was refused:", result.Reason)
	}
	// result.SendID identifies the send in the history and in webhook events
}
```

- `From` is a `newsman.Address`: `Email` and, when you want one, `Name`.
- `To` are the recipients, each a `newsman.Recipient` with `Email`, `Name` and `Params`. Each
  recipient gets their own copy, and the answer has one result per recipient.
- `Params` of the email sets values shared by all recipients; `Params` of a recipient sets
  values for that recipient only. `TemplateEngine` names the engine that fills them in the
  placeholders of the message.
- The body is `HTML`, `Text` or both. A template stored in NewsMAN replaces the body:
  `Template: "id"`, or `HTMLTemplate` and `TextTemplate`. An email with both a body and a
  stored template is refused.
- `Bcc` are addresses that get a hidden copy. `Headers` are extra headers, each a
  `newsman.Header` with `Name` and `Value`.
- `ReplyTo` is the address the answers go to; it replaces a `Reply-To` header given in
  `Headers`.
- `Cc` are people in Cc (at most `newsman.MaxCc`, 50), each a `newsman.Address`. Every copy
  shows them in its Cc header, and each copy goes to them too: with two recipients they get two
  copies. For a message written for an ordinary mail server, `newsman.ToAndCc(to, cc)` makes a
  real Cc when there is one recipient and adds the people in Cc as recipients when there are
  several, so that nobody gets the message twice.
- Subject, names and header values must be single lines.
- An email that is incomplete or not valid (no sender, no recipient, no subject, no body, an
  address that is not one) is an `*newsman.InvalidArgumentError`, and nothing is sent.
- The timeout and the retries are those of the client; for other ones give the mailer a copy:
  `client.With(newsman.WithTimeout(2 * time.Minute))`.

### Which SMTP account sends

NewsMAN picks the SMTP account from the sender address of the list. When it finds none, the API
answers error 17003 "Could not find the SMTP account"; name the account then. Its id is shown
with the SMTP settings of the NewsMAN account:

```go
mailer, err := newsman.NewTransactionalMailer(client, 12345, newsman.WithSMTPAccount("my_smtp_account_id"))
```

### "queued" is not "sent"

The answer to a send says only that NewsMAN took the message. What happened next is in the
history, and in the webhook events of the list. A sender address on a domain the SMTP account
may not use is the usual surprise: the answer is "queued", nothing is delivered, and the history
gets a "reject" entry with the reason `notallowed_from_domain example.org`. Send from a domain
that is set up for the SMTP account in NewsMAN.

```go
history, err := client.Transactional.EmailHistory(ctx, newsman.TransactionalEmailHistoryParams{
	ListID:    12345,
	Email:     "john@example.org",
	AccountID: newsman.Any("my_smtp_account_id"), // leave unset when the list leads to the account
})
// [{"action": "send", "timestamp": 1788111915, "data": {"email", "send_id", "meta": {"subject"}}}, ...]
// actions seen: send, view, bounce, reject
```

The entries come newest first. `transactional.accountHistory` gives the same for the whole
account. Both take `count` between 50 and 10000 (50 when left out);
`client.Paginate(ctx, "transactional.accountHistory", newsman.Params{"list_id": 12345})` reads
all of it.

### What became of a send

The mailer reads the history for you and answers for one message and one recipient:

```go
mailer, err := newsman.NewTransactionalMailer(client, 12345)
if err != nil {
	return err
}
results, err := mailer.Send(ctx, newsman.Email{
	From:    newsman.Address{Email: "shop@example.org"},
	To:      []newsman.Recipient{{Email: "john@example.org"}},
	Subject: "Your order",
	Text:    "Thank you for your order.",
})
if err != nil {
	return err
}

// Keep the send ids, for example with the order.
sendIDs := map[string]string{}
for _, result := range results {
	if result.Status == "queued" {
		sendIDs[result.Email] = result.SendID
	}
}

// A little later:
status, err := mailer.Status(ctx, sendIDs["john@example.org"], "john@example.org")
if err != nil {
	return err
}
fmt.Println(status.State())    // "pending", "sent", "viewed", "clicked", "bounced" or "rejected"
fmt.Println(status.IsFailed()) // rejected by NewsMAN, or given back by the recipient's mail server
fmt.Println(status.Reason())   // why, for example "notallowed_from_domain example.org"
fmt.Println(status.Events)     // the history entries of this message, newest first
```

NewsMAN writes the history a moment after the send (about a second, in what was seen), so a
status asked at once is usually `pending`.

| State               | Meaning                                                                    |
| ------------------- | -------------------------------------------------------------------------- |
| `SendStatePending`  | The history has nothing about the message (yet): ask again a little later. |
| `SendStateSent`     | NewsMAN handed it to the recipient's mail server.                          |
| `SendStateViewed`   | The recipient opened it.                                                   |
| `SendStateClicked`  | The recipient clicked a link.                                              |
| `SendStateBounced`  | The recipient's mail server gave it back.                                  |
| `SendStateRejected` | NewsMAN did not send it.                                                   |

- The state is the furthest point the message reached. `IsSent()` and `IsViewed()` stay true
  after it; there are also `IsPending()`, `IsBounced()`, `IsRejected()` and `Has("view")`.
- `mailer.StatusOf(ctx, result)` does the same from one result of `Send`. It returns an
  `*newsman.InvalidArgumentError` for a result without a send id (a recipient that was
  refused).
- `json.Marshal(status)` gives `send_id`, `email`, `state`, `reason` and `events`, ready for a
  log or an answer of your own.
- Each call reads the history of that recipient (one request, more when the address has a long
  history since the send). To follow many messages, take the events from a
  [webhook](webhooks.md) instead.
- NewsMAN records a rejected message without its send id. The mailer recognises it by the
  recipient and the moment of the send (NewsMAN's send ids carry their time), so two messages
  to one address within half a minute, both rejected, are not told apart.
- No "click" entry was seen in the history of the real API yet; the `clicked` state follows the
  name of the other actions.

### Templates stored in NewsMAN

A template lives in the SMTP account under an id you choose, one for HTML and one for text.

```go
// Leave AccountID unset, here and in the mailer, when the list leads to the account.
account := newsman.Any("my_smtp_account_id")

_, err := client.Transactional.TemplateSave(ctx, newsman.TransactionalTemplateSaveParams{
	ListID: 12345, AccountID: account, TemplateID: "order_html", Type: "html",
	Content: "<p>Hello {{name}}, order {{order}}</p>",
})
if err != nil {
	return err
}
_, err = client.Transactional.TemplateSave(ctx, newsman.TransactionalTemplateSaveParams{
	ListID: 12345, AccountID: account, TemplateID: "order_text", Type: "text",
	Content: "Hello {{name}}, order {{order}}",
})
if err != nil {
	return err
}

rendered, err := client.Transactional.TemplateRender(ctx, newsman.TransactionalTemplateRenderParams{
	ListID: 12345, AccountID: account, TemplateID: "order_html", TemplateEngine: "handlebars",
	Params: map[string]any{"name": "Ana", "order": "1042"},
})
if err != nil {
	return err
}
fmt.Println(rendered.Map()["content"]) // "<p>Hello Ana, order 1042</p>"

mailer, err := newsman.NewTransactionalMailer(client, 12345, newsman.WithSMTPAccount("my_smtp_account_id"))
if err != nil {
	return err
}
_, err = mailer.Send(ctx, newsman.Email{
	From:           newsman.Address{Email: "shop@example.org", Name: "My Shop"},
	To:             []newsman.Recipient{{Email: "ana@example.org", Name: "Ana", Params: map[string]any{"name": "Ana"}}},
	Subject:        "Your order",
	HTMLTemplate:   "order_html",
	TextTemplate:   "order_text",
	TemplateEngine: "handlebars",
	Params:         map[string]any{"order": "1042"},
})
if err != nil {
	return err
}

// {"order_html": {"content", "type", "props"}, ...}
every, err := client.Transactional.TemplateAll(ctx, newsman.TransactionalTemplateAllParams{
	ListID: 12345, AccountID: account,
})
if err != nil {
	return err
}
_, err = client.Transactional.TemplateDelete(ctx, newsman.TransactionalTemplateDeleteParams{
	ListID: 12345, AccountID: account, TemplateID: "order_html",
})
```

`transactional.templateRender` answers with `content`, `engine`, `type` and `props`, and
`transactional.templateGet` gives one template as `content`, `type` and `props`. Handlebars
escapes HTML in the values it fills in. A send that names a template the account does not have
is refused (error 17005, "No template found"); a render of an unknown id is error 17006.

### See what would be sent

A send is a send: the mailer has no test mode. To look at a message before it goes, build it
without sending it, or send it into the mock API of `newsmantest`, which records the request
and reaches no network:

```go
email := newsman.Email{
	From: newsman.Address{Email: "shop@example.org", Name: "My Shop"},
	To: []newsman.Recipient{
		{Email: "john@example.org", Name: "John", Params: map[string]any{"order": "1042"}},
	},
	Subject:        "Your order {{order}}",
	HTML:           "<p>Thank you for order {{order}}.</p>",
	TemplateEngine: "handlebars",
}

built, err := email.Build() // checks the email, as Send does
if err != nil {
	return err
}
fmt.Println(built.Operation)  // "transactional.messageSend"
fmt.Println(built.Message)    // sender, subject, bodies, headers, attachments
fmt.Println(built.Recipients) // one entry per recipient, with their own values

api := newsmantest.New()
api.Reply([]map[string]any{{"email": "john@example.org", "send_id": "test-1", "status": "queued"}})

mailer, err := newsman.NewTransactionalMailer(api.Client(), 12345)
if err != nil {
	return err
}
if _, err := mailer.Send(ctx, email); err != nil {
	return err
}
sent, _ := api.LastRequest()
fmt.Println(sent.Method, sent.URL)
fmt.Println(string(sent.Body))
```

The queued answer above is the shape NewsMAN gives back: one item per recipient with `email`,
`send_id` and `status` ("queued", or a refusal with a `reason`). More about the mock API:
[Testing your code](testing.md).

### Attachments and images inside the body

```go
logo, err := os.ReadFile("logo.png")
if err != nil {
	return err
}
invoice, err := newsman.AttachmentFromFile("invoice-1042.pdf")
if err != nil {
	return err
}
invoice.Name = "invoice.pdf"
invoice.ContentType = "application/pdf"

mailer, err := newsman.NewTransactionalMailer(client, 12345)
if err != nil {
	return err
}
_, err = mailer.Send(ctx, newsman.Email{
	From:    newsman.Address{Email: "shop@example.org"},
	To:      []newsman.Recipient{{Email: "john@example.org"}},
	Subject: "Your invoice",
	// An image shown inside the HTML: give it an id and refer to it as "cid:" and the id.
	HTML: `<p><img src="cid:logo" alt="My Shop"> Your invoice is attached.</p>`,
	Images: []newsman.InlineImage{
		{CID: "logo", Content: logo, ContentType: "image/png", Name: "logo.png"},
	},
	Attachments: []newsman.Attachment{
		invoice,
		{Name: "notes.txt", Content: []byte("Thank you."), ContentType: "text/plain"},
	},
})
```

- You hand over the content as it is (`Content`, bytes), and the mailer encodes it. When you
  already have the file in base64, give `Base64` in place of `Content`.
- An attachment has `Name`, the file name the recipient sees, and `ContentType`
  (`application/octet-stream` when left empty).
- An image has `CID`, the id the HTML refers to (letters, digits, dots, dashes and
  underscores), and `ContentType`. Its file name is the id when `Name` is empty.
- `newsman.AttachmentFromFile(path)` reads a file from disk into an attachment named after the
  file; change `Name` and `ContentType` of the result as needed.
- In the request an attachment is `{name, content_type, content}` and an image
  `{name, cid, content_type, content}`, with `content` in base64, and the headers are a list
  of `{name, value}`: the API refuses other shapes (error 17005). The mailer builds all of
  them.

### A message that is already MIME

When you already have a MIME message (the full text of an email: its headers, an empty line,
its body), for example one written by a MIME library, `mailer.SendRaw` hands it over
unchanged:

```go
mime, err := os.ReadFile("message.eml")
if err != nil {
	return err
}
mailer, err := newsman.NewTransactionalMailer(client, 12345)
if err != nil {
	return err
}
results, err := mailer.SendRaw(ctx, mime) // to the To, Cc and Bcc of its headers
```

- The recipients are read from the `To`, `Cc` and `Bcc` headers. To send to other addresses
  than the headers say, name them: `mailer.SendRaw(ctx, mime, "john@example.org")`.
- The `Bcc` header is left out of what is sent, so the hidden recipients stay hidden. The bytes
  you gave are not changed.
- The message goes through `transactional.messageSendRaw`, which hands it over as it is: the
  placeholders and stored templates of `Send` do not apply.

## SMS

```go
type smsList struct {
	ID   json.Number `json:"list_id"`
	Type string      `json:"list_type"`
}

func sendCode(ctx context.Context, client *newsman.Client) error {
	result, err := client.SMS.Lists(ctx) // the SMS lists of the account
	if err != nil {
		return err
	}
	var lists []smsList
	if err := result.Decode(&lists); err != nil || len(lists) == 0 {
		return err
	}
	sent, err := client.SMS.Sendone(ctx, newsman.SMSSendoneParams{
		ListID: lists[0].ID.String(),
		Text:   "Your code is 1234",
		To:     "40700000000",
	})
	if err != nil {
		return err
	}
	fmt.Println(sent.Map()["send_id"], sent.Map()["status"])
	return nil
}
```

The list must be an SMS list: `list_type` is `sms` in `list.all`, and `sms.lists` returns only
those. A number written with the country code and without "+" (as above) is the form that was
delivered in a real send. `sms.sendone` is not counted against the rate limit of the account.
The SMS credits left: `client.SMS.GetCurrentCreditsNumber(ctx)`.

The people of an SMS list are subscribed and unsubscribed by phone number:

```go
_, err := client.SMS.SaveSubscribe(ctx, newsman.SMSSaveSubscribeParams{
	ListID:    12346,
	Telephone: "40700000000",
	Firstname: newsman.Value("John"),
	IP:        "203.0.113.7", // the address the person subscribed from
})
if err != nil {
	return err
}
_, err = client.SMS.SaveUnsubscribe(ctx, newsman.SMSSaveUnsubscribeParams{
	ListID: 12346, Telephone: "40700000000", IP: "203.0.113.7",
})
```

The `SMS` namespace also has the operations of SMS campaigns. `newsman list-methods sms` lists
them, and so does the [reference](../reference/sms.md).

## WhatsApp

```go
_, err := client.Whatsapp.SendTemplate(ctx, newsman.WhatsappSendTemplateParams{
	ListID:           12345,
	To:               "40700000000",
	TemplateName:     "order_shipped",
	TemplateLanguage: newsman.Value("en"),
	BodyParams:       newsman.Any([]string{"John", "1042"}),
})
if err != nil {
	return err
}
_, err = client.Whatsapp.SendMessage(ctx, newsman.WhatsappSendMessageParams{
	ListID: 12345, To: "40700000000", Body: newsman.Value("Thank you!"),
})
```

`ListID` is a list with WhatsApp configured. `TemplateName` is the name of a template approved
in Meta, and `BodyParams` are the values of its variables, in order. A free text message is
allowed only inside the 24-hour window that opens with the last message of the customer;
outside it the call is refused with error 21001: send an approved template instead.

Next: [Ecommerce](ecommerce.md)
