# OAuth: connecting a customer's account

When your application works with the NewsMAN accounts of your customers, do not ask them to
copy an API key. Send them to NewsMAN, where they approve your application and choose the
lists it may use; your application then receives a key for their account.

You need a **client id** (and usually a **client secret**) for your application. NewsMAN issues
them by hand, for each application, together with the callback URL you register: the address of
your application that NewsMAN sends the customer back to.

Package `github.com/Newsman/newsman-sdk-go/oauth` runs the flow:

```go
client, err := oauth.New("my-app", "https://my-app.example.org/newsman/callback",
	oauth.WithClientSecret(os.Getenv("NEWSMAN_OAUTH_SECRET")))
if err != nil {
	log.Fatal(err)
}
```

`os.Getenv("NEWSMAN_OAUTH_SECRET")` reads an environment variable: a named value the system hands
to a program when it starts. The client secret is kept there so that it is not written in the
code. All of this runs on your server: the client secret must never reach a browser. The
`oauth.Client` keeps it out of `fmt` output, logs and every error message, and is safe for use
by many goroutines at once.

| Argument or option         | Meaning                                                                  |
| -------------------------- | ------------------------------------------------------------------------ |
| `clientID`                 | Required; the first argument                                             |
| `redirectURI`              | Required: the callback URL, the same to start the flow and to finish it  |
| `WithClientSecret(secret)` | Leave it out for a client that was registered without one               |
| `WithBaseURL(url)`         | NewsMAN's OAuth address. Default `https://newsman.app/admin/oauth/`      |
| `WithTimeout(d)`           | How long one HTTP call may take. Default 30 seconds                      |
| `WithHTTPClient(hc)`       | The `*http.Client` the calls are made with (proxies, certificates)       |

## 1. Send the customer to NewsMAN

```go
func connect(w http.ResponseWriter, r *http.Request, client *oauth.Client) {
	state := oauth.GenerateState() // keep it in the session of the customer
	authorize, err := client.AuthorizationURL(state, nil)
	if err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, authorize, http.StatusFound)
}
```

`oauth.GenerateState()` gives a random value. It travels to NewsMAN and comes back with the
callback, which is how step 2 knows that the callback answers the request you started. The
session is whatever your application keeps on the server for one visitor between two requests.

`AuthorizationURL` returns an `*newsman.InvalidArgumentError` when the state is empty. The
second argument takes more query parameters, when NewsMAN asked you to send some:
`client.AuthorizationURL(state, map[string]string{"name": "value"})`.

## 2. The callback

NewsMAN sends the browser of the customer to your callback URL, with the answer in the query
string (the part of the URL after `?`).

```go
// connected is what to store for the customer.
type connected struct {
	UserID   string
	APIKey   string
	Endpoint string
	Lists    []string
}

// finish reads the callback; stateFromSession is the value kept in step 1.
func finish(ctx context.Context, client *oauth.Client, r *http.Request, stateFromSession string) (*connected, error) {
	code, err := client.CodeFromQuery(r.URL.Query(), stateFromSession)
	var oauthErr *oauth.Error
	if errors.As(err, &oauthErr) && oauthErr.IsDeclinedByUser() {
		return nil, nil // the customer pressed "decline": not an error
	}
	if err != nil {
		return nil, err // oauthErr.Code says what went wrong
	}
	token, err := client.ExchangeCode(ctx, code)
	if err != nil {
		return nil, err
	}
	return &connected{
		UserID:   token.UserID(),
		APIKey:   token.AccessToken(), // the API key
		Endpoint: token.APIEndpoint(),
		Lists:    token.Lists(), // the ids of the lists the key may use
	}, nil
}
```

- `CodeFromQuery` (and `CodeFromCallback`, which takes the full URL of the callback or its
  query string) checks that the callback belongs to the request you started (the `state`);
  never skip it. An empty expected state (the session expired, or the flow was not started
  here) is refused like a wrong one.
- Exchange the code as soon as it arrives, and once: a code lives five hours, and NewsMAN
  answers every exchange of the same code with another new key. `ExchangeCode` never repeats
  the call. A key your application did not store stays valid in the customer's account, and
  whoever reads a callback URL within those hours can get a key: keep callback URLs out of
  logs.
- The key does not expire. It stops working when the customer deletes it in their account or
  your application revokes it.
- `token.Client(options...)` gives a `*newsman.Client` for the account at once, at the
  endpoint the exchange returned.

### What the token holds

| Method                                   | Meaning                                                      |
| ---------------------------------------- | ------------------------------------------------------------ |
| `AccessToken()`                          | The API key of the customer's account                        |
| `UserID()`                               | The user id of the account; store it together with the key   |
| `APIEndpoint()`                          | The API base URL of the account; store it too                |
| `Lists()`                                | The ids of the lists the key may work with                   |
| `ListsData()`                            | List id to an `oauth.List` with `ListID`, `Name`, `Type`; may be empty |
| `Username()`, `Firstname()`, `Lastname()` | These fields of NewsMAN's answer; empty when it sent none   |
| `Raw()`                                  | The whole answer of NewsMAN, the key included                |
| `Client(options...)`                     | A client for the account: `api, err := token.Client()`       |

Store the API endpoint because it may differ from the default one. `ListsData()` may be empty:
rely on `Lists()`.

The key is kept out of `fmt` output, logs and `json.Marshal`, which show it masked. Read
`AccessToken()` to store it.

Later, make the client for a customer from what you stored:

```go
func clientFor(userID, apiKey, endpoint string) (*newsman.Client, error) {
	var options []newsman.Option
	if endpoint != "" { // NewsMAN may have given none: then the default one
		options = append(options, newsman.WithEndpoint(endpoint))
	}
	return newsman.NewWithKey(userID, apiKey, options...)
}
```

### When it fails

`CodeFromQuery`, `CodeFromCallback`, `ExchangeCode` and `Revoke` return an `*oauth.Error` when
the flow fails. Its `Code` says what went wrong and `Description` holds the text that came with
it, if any. The `oauth.Code...` constants hold the values:

| `Code`             | Meaning                                                                |
| ------------------ | ---------------------------------------------------------------------- |
| `access_denied`    | The customer did not approve, or cannot approve yet                    |
| `missing_lists`    | There is no list the customer can grant access to                      |
| `server_error`     | NewsMAN could not complete the step; nothing was stored, try it again  |
| `invalid_grant`    | The code is unknown, older than five hours, or its grant is gone       |
| `invalid_client`   | The client secret is missing or wrong, or the code is another client's |
| `invalid_request`  | Set by the SDK when the callback carries no code                       |
| `state_mismatch`   | Set by the SDK: the `state` of the callback is not the one you kept    |
| `invalid_response` | Set by the SDK: the answer of NewsMAN could not be read                |

After `invalid_grant`, run the flow again from step 1. The constants also name
`unsupported_grant_type`, `redirect_uri_mismatch`, `invalid_token` and `unsupported_token_type`.

`IsDeclinedByUser()` is true when the customer pressed the decline button, which is a normal
outcome. When no HTTP answer arrives at all, `ExchangeCode` and `Revoke` return an
`*newsman.TransportError` instead.

## 3. When the customer disconnects

```go
// disconnect gives back the key stored for the customer.
func disconnect(ctx context.Context, client *oauth.Client, storedKey string) error {
	revokedNow, err := client.Revoke(ctx, storedKey)
	if err != nil {
		return err
	}
	if !revokedNow {
		// it was revoked already, or is not known: nothing more to do
	}
	return nil
}
```

`Revoke` returns false when the key was already revoked or is not known, which is fine. It
returns an `*oauth.Error` when the key cannot be revoked here, for example with the code
`unsupported_token_type` for a key that belongs to the NewsMAN mobile app.

Next: [The command line tool](cli.md)
