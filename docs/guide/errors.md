# Errors

Every call returns an error next to its answer. A nil error means NewsMAN answered and the
answer was read. Any other error is one of the types below, and `errors.As` and `errors.Is`
tell them apart.

| Error                             | When                                                              | What to do                                   |
| --------------------------------- | ----------------------------------------------------------------- | -------------------------------------------- |
| `*newsman.APIError`               | NewsMAN answered with an error. `Kind` says which kind (below).   | Read `Code` and `Message`.                   |
| `*newsman.TransportError`         | No answer arrived: DNS, connection, timeout, the context ended.   | Retry later. The call may have gone through. |
| `*newsman.InvalidResponseError`   | The answer is not one the API documents.                          | Retry later; report it if it persists.       |
| `*newsman.InvalidArgumentError`   | The SDK refused a value before sending anything.                  | Fix the call.                                |
| `*oauth.Error`                    | The OAuth flow failed; see [OAuth](oauth.md).                     | Read `Code`.                                 |
| `*newsman.ImportInterruptedError` | An import stopped part-way; see [Subscribers](subscribers.md).    | Keep `ImportIDs`; resend the rest only.      |

An `*newsman.APIError` has a `Kind`, worked out from NewsMAN's code and message, and a sentinel
error for each kind, so that `errors.Is` works:

| Kind                   | Sentinel                      | When                                                       | What to do                           |
| ---------------------- | ----------------------------- | ---------------------------------------------------------- | ------------------------------------ |
| `KindAuthentication`   | `newsman.ErrAuthentication`   | The token is malformed, the key is wrong, or no such user. | Check the credentials. Do not retry. |
| `KindAccessDenied`     | `newsman.ErrAccessDenied`     | The key is valid but may not call this operation.          | Use a key with the right rights.     |
| `KindRateLimit`        | `newsman.ErrRateLimit`        | A rate limit was reached.                                  | Wait and retry; see below.           |
| `KindMissingParameter` | `newsman.ErrMissingParameter` | A required parameter was not sent (`Parameter()` names it). | Fix the call.                       |
| `KindUnknownOperation` | `newsman.ErrUnknownOperation` | NewsMAN does not know the operation.                       | Check the name; update the SDK.      |
| `KindServer`           | `newsman.ErrServer`           | NewsMAN failed (an internal error, code 500).              | Retry later.                         |
| `KindAPI`              | none                          | Any other error of an operation.                           | Read `Code` and `Message`.           |

```go
_, err := client.Subscriber.SaveSubscribe(ctx, newsman.SubscriberSaveSubscribeParams{
	ListID: 12345, Email: "john@example.org", IP: "203.0.113.10",
})
var apiErr *newsman.APIError
switch {
case err == nil:
	// subscribed
case errors.Is(err, newsman.ErrRateLimit):
	// try again in a minute
case errors.As(err, &apiErr):
	slog.Warn("NewsMAN refused the subscription",
		"message", apiErr.Message,
		"code", apiErr.Code, // NewsMAN's error code
		"operation", apiErr.Operation) // "subscriber.saveSubscribe"
default:
	// no usable answer: queue the subscription and try later
}
```

Put the specific cases first: a rate limit is also an `*newsman.APIError`, and a `switch` takes
the first case that matches. An error that is not from the SDK (from your own code) passes
through as it is.

## What an error carries

Every error of the SDK has `Message`; `err.Error()` gives it with `newsman: ` in front.

| Error                      | Fields and methods                                                                   |
| -------------------------- | ------------------------------------------------------------------------------------ |
| `*APIError`                | `Code` (NewsMAN's code), `Operation`, `Status` (the HTTP status), `Kind`             |
| `*APIError` of a rate limit | also `IsMethodLimit()`, `IsClientSide()`                                            |
| `*APIError` of a missing parameter | also `Parameter()`: the missing name, or `""` when the message does not say |
| `*TransportError`          | `Code`, `TimedOut`, `ConnectionFailed`, `Err` (the error underneath)                 |
| `*InvalidResponseError`    | `Operation`, `Status`, `BodyExcerpt` (the first 500 bytes of the answer)             |
| `*oauth.Error`             | `Code`, `Description`, `IsDeclinedByUser()`                                          |
| `*ImportInterruptedError`  | `ImportIDs`, `SubscribersSent`, `Err` (what stopped it)                              |

An `*newsman.TransportError` says what it knows about the failure:

- `TimedOut` is true when the SDK stopped the call because it took longer than the timeout.
- `ConnectionFailed` is true when the connection could not be made at all, so nothing was
  sent. When it is false the request may have reached NewsMAN: a write may have been done.
- `Code` is a short name of the reason: `"DNS"`, `"CONNECT"`, `"TLS"`, `"TIMEOUT"` (the timeout
  of the SDK), `"CANCELED"` (the context), or `""` when there is none.

The error underneath is kept: `errors.Unwrap` gives it, and `errors.Is(err, context.Canceled)`
or `errors.Is(err, context.DeadlineExceeded)` works through it. An
`*newsman.ImportInterruptedError` keeps the failure that stopped the import the same way.

```go
_, err := client.List.All(ctx)
var transportErr *newsman.TransportError
if errors.As(err, &transportErr) {
	fmt.Println(transportErr.Message, transportErr.Code, transportErr.TimedOut, transportErr.ConnectionFailed)
}
```

## Error codes

NewsMAN answers every error with HTTP status 400 and a code of its own, so branch on the kind or
on `Code`, not on the HTTP status. The codes of an operation are listed in the doc comment of
its method, in [the reference](../reference/README.md), by `newsman describe <operation>`, and
in code by `reference.Describe(operation)` (its `Errors`).

```go
_, err := client.Subscriber.SaveSubscribe(ctx, newsman.SubscriberSaveSubscribeParams{
	ListID: 12345, Email: "john@example.org", IP: "203.0.113.10",
})
var apiErr *newsman.APIError
if errors.As(err, &apiErr) && apiErr.Code == 123 {
	// 123 on this operation: an email address NewsMAN does not accept
} else if err != nil {
	return err
}
```

The same number can mean different things in different operations (403, 404 and 501 are used
both for general errors and for errors of one operation). Read the code together with the
operation. The SDK tells the general ones apart for you: a general error gets one of the kinds
above, anything else is `KindAPI`.

The codes that mean the same on every operation are constants: `newsman.CodeRateLimit` (15),
`CodeInvalidAuthorizationHeader` (21), `CodeForbidden` (403), `CodeNotFound` (404),
`CodeMissingParam` (407), `CodeInternalError` (500), `CodeNoSuchUser` (501).

## Rate limits

NewsMAN answers a call past a limit with error code 15. After the account-wide limit is hit,
NewsMAN refuses the account for the next 60 seconds.

The SDK does not repeat such a call by itself. Either check for `newsman.ErrRateLimit` and try
later, or let the SDK wait for the account limit to clear with `newsman.WithWaitOnRateLimit()`
(it waits 61 seconds, once), or stay under the limits with a rate limiter. Both are in
[Configuration](configuration.md).

`IsMethodLimit()` is true when NewsMAN says the limit of one operation was reached (for example
`import.*`), false for the limit of the whole account. `IsClientSide()` is true when the SDK's
own rate limiter refused the call because the wait would have been too long; nothing was sent
in that case, and `Status` is 0.

## A call you stopped yourself

A call ends when its context ends: cancel the context, or give it a deadline. The error is then
an `*newsman.TransportError` with `Code` `"CANCELED"`, and the error of the context is inside
it:

```go
short, cancel := context.WithTimeout(ctx, 2*time.Second)
defer cancel()

_, err := client.List.All(short)
if errors.Is(err, context.DeadlineExceeded) {
	// stopped by you after two seconds: nothing to report
}
```

The timeout of the SDK (`WithTimeout`) is different: it gives an `*newsman.TransportError` with
`TimedOut` set. A wait between two retries, or a wait of the rate limiter, also ends with the
context; then the error is the context's own.

## Never break the page

A subscription form, a checkout or an account page must keep working when NewsMAN does not
answer. Log the error of calls made while a page is built, and carry on. For anything that can
wait, call NewsMAN from a queue or a scheduled job.

```go
func subscribeQuietly(ctx context.Context, client *newsman.Client, email, ip string) {
	_, err := client.Subscriber.SaveSubscribe(ctx, newsman.SubscriberSaveSubscribeParams{
		ListID: 12345, Email: email, IP: ip,
	})
	if err != nil {
		slog.Error("NewsMAN subscription failed", "error", err)
	}
}
```

Give such a call a short context deadline too, so that a slow answer does not hold the page.

Next: [Subscribers](subscribers.md)
