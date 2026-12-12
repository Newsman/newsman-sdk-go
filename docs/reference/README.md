# API reference

Generated from the NewsMAN API description by `go run ./internal/genref`; do not edit by
hand. 212 operations in 17 namespaces.

Each operation shows its call, its parameters, its answer and the error codes NewsMAN
documents for it.

- The heading is the name of the API (`subscriber.saveSubscribe`); the call under it is
  the Go method (`client.Subscriber.SaveSubscribe`) with its params struct
  (`newsman.SubscriberSaveSubscribeParams`).
- The call shows the required parameters only. "Go field" is the field of the params
  struct and its type; the API name is in the tag of the field.
- An optional parameter is a `newsman.Opt[T]`: left unset it is not sent,
  `newsman.Value(v)` sends a value, `newsman.Null[T]()` sends null. A field of type `any`
  takes any of the JSON types listed; an `Opt[any]` is set with `newsman.Any(v)`.
- A parameter the API wants sent even when it is empty (null) is shown as not required:
  it is an `Opt`, and the SDK sends null when it is left unset.
- "Effect" is how the SDK classifies the operation: `read` changes nothing, `write`
  changes data, `send` makes NewsMAN deliver messages to people, `delete` removes
  something. The command line tool and the MCP server ask for confirmation before `send`
  and `delete`.
- "Seen in practice" is what the API was seen to do where NewsMAN's own reference does
  not say.
- Every method returns a `newsman.Result` (the JSON answer) and an error; the `...CSV`
  methods return the CSV text.

The same text is available in a program (`reference.Describe()` from package
`github.com/Newsman/newsman-sdk-go/reference`), in the doc comment of every method
(`go doc github.com/Newsman/newsman-sdk-go SubscriberAPI.SaveSubscribe`, or the editor) and
in the terminal (`newsman describe <operation>`).

| Namespace | In Go | Operations |
|---|---|---|
| [abtest](abtest.md) | `client.Abtest` | 7 |
| [automation](automation.md) | `client.Automation` | 4 |
| [coupons](coupons.md) | `client.Coupons` | 10 |
| [download](download.md) | `client.Download` | 13 |
| [draft](draft.md) | `client.Draft` | 2 |
| [feeds](feeds.md) | `client.Feeds` | 19 |
| [import](import.md) | `client.Import` | 5 |
| [integration](integration.md) | `client.Integration` | 3 |
| [list](list.md) | `client.List` | 17 |
| [newsletter](newsletter.md) | `client.Newsletter` | 23 |
| [remarketing](remarketing.md) | `client.Remarketing` | 6 |
| [segment](segment.md) | `client.Segment` | 14 |
| [sms](sms.md) | `client.SMS` | 27 |
| [subscriber](subscriber.md) | `client.Subscriber` | 24 |
| [transactional](transactional.md) | `client.Transactional` | 18 |
| [webhook](webhook.md) | `client.Webhook` | 3 |
| [whatsapp](whatsapp.md) | `client.Whatsapp` | 17 |

The full API documentation is at <https://api.newsman.app/docs/en>.
