package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	newsman "github.com/Newsman/newsman-sdk-go"
)

const redirectURI = "https://myapp.example/newsman/callback?shop=1"

const tokenAnswer = `{
	"access_token": "abc123def456",
	"user_id": 4711,
	"api_endpoint": "https://ssl.newsman.app/api/v2/",
	"lists": [1000, "1001"],
	"lists_data": {
		"1000": {"list_id": 1000, "name": "Main", "type": "newsletter"},
		"1001": {"name": "SMS", "type": "sms"}
	},
	"username": "ana",
	"firstname": "Ana",
	"lastname": "Pop"
}`

type answer struct {
	status int
	body   string
	header http.Header
	err    error
	wait   bool // wait for the end of the request's context
}

// server stands in for NewsMAN's OAuth server: an http.RoundTripper that answers from a queue
// and notes what was sent. Nothing leaves the machine.
type server struct {
	mu        sync.Mutex
	answers   []answer
	requests  []*http.Request
	bodies    []string
	deadlines []time.Duration
}

func (s *server) RoundTrip(r *http.Request) (*http.Response, error) {
	s.mu.Lock()
	body, _ := io.ReadAll(r.Body)
	s.requests = append(s.requests, r)
	s.bodies = append(s.bodies, string(body))
	if deadline, ok := r.Context().Deadline(); ok {
		s.deadlines = append(s.deadlines, time.Until(deadline))
	}
	a := answer{status: 500, body: "nothing queued"}
	if len(s.answers) > 0 {
		a, s.answers = s.answers[0], s.answers[1:]
	}
	s.mu.Unlock()
	if a.wait {
		<-r.Context().Done()
		return nil, r.Context().Err()
	}
	if a.err != nil {
		return nil, a.err
	}
	header := a.header
	if header == nil {
		header = http.Header{"Content-Type": {"application/json"}}
	}
	return &http.Response{
		StatusCode: a.status, Header: header, Body: io.NopCloser(strings.NewReader(a.body)), Request: r,
	}, nil
}

func (s *server) form(t *testing.T, i int) url.Values {
	t.Helper()
	values, err := url.ParseQuery(s.bodies[i])
	if err != nil {
		t.Fatal(err)
	}
	return values
}

func newClient(t *testing.T, answers []answer, opts ...Option) (*Client, *server) {
	t.Helper()
	s := &server{answers: answers}
	all := append([]Option{WithClientSecret("s3cret"), WithHTTPClient(&http.Client{Transport: s})}, opts...)
	c, err := New("myapp", redirectURI, all...)
	if err != nil {
		t.Fatal(err)
	}
	return c, s
}

func equal(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func wantInvalid(t *testing.T, err error, message string) {
	t.Helper()
	var bad *newsman.InvalidArgumentError
	if !errors.As(err, &bad) {
		t.Fatalf("want an *InvalidArgumentError, got %v", err)
	}
	if !strings.Contains(bad.Message, message) {
		t.Fatalf("message %q does not contain %q", bad.Message, message)
	}
}

func wantOAuth(t *testing.T, err error) *Error {
	t.Helper()
	var oauthErr *Error
	if !errors.As(err, &oauthErr) {
		t.Fatalf("want an *oauth.Error, got %v", err)
	}
	return oauthErr
}

func decodedAnswer(t *testing.T) map[string]any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(tokenAnswer))
	dec.UseNumber()
	var data map[string]any
	if err := dec.Decode(&data); err != nil {
		t.Fatal(err)
	}
	return data
}

func TestTheURLTheCustomerIsSentToIsBuilt(t *testing.T) {
	c, _ := newClient(t, nil)

	raw, err := c.AuthorizationURL("st4te", map[string]string{"hint": "a b'c", "client_id": "evil"})
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	equal(t, u.Scheme+"://"+u.Host+u.Path, "https://newsman.app/admin/oauth/authorize")
	equal(t, u.Query(), url.Values{
		"response_type": {"code"}, "client_id": {"myapp"}, "scope": {"api"},
		"redirect_uri": {redirectURI}, "hint": {"a b'c"}, "state": {"st4te"},
	})
	var names []string
	for _, pair := range strings.Split(u.RawQuery, "&") {
		name, _, _ := strings.Cut(pair, "=")
		names = append(names, name)
	}
	equal(t, names, []string{"response_type", "client_id", "scope", "redirect_uri", "hint", "state"})
	if !strings.Contains(u.RawQuery, "redirect_uri=https%3A%2F%2Fmyapp.example%2Fnewsman%2Fcallback%3Fshop%3D1") ||
		!strings.Contains(u.RawQuery, "hint=a%20b%27c") {
		t.Fatalf("query %s", u.RawQuery)
	}
}

func TestTheAuthorizationURLEncodesEverythingButPlainLettersAndDigits(t *testing.T) {
	c, _ := newClient(t, nil)
	c, _ = New("myapp", "https://myapp.example/cb", WithHTTPClient(c.http))

	raw, err := c.AuthorizationURL("a!b*c(d)e~f_g-h.i ă", map[string]string{"state": "evil", "x y": "1+1"})

	equal(t, err, nil)
	equal(t, raw, "https://newsman.app/admin/oauth/authorize?response_type=code&client_id=myapp&scope=api"+
		"&redirect_uri=https%3A%2F%2Fmyapp.example%2Fcb"+
		"&state=a%21b%2Ac%28d%29e~f_g-h.i%20%C4%83&x%20y=1%2B1")
}

func TestAnEmptyStateIsRefused(t *testing.T) {
	c, _ := newClient(t, nil)

	_, err := c.AuthorizationURL("", nil)
	wantInvalid(t, err, "The OAuth state is empty. Use oauth.GenerateState() and keep the value in the session.")
	_, err = c.AuthorizationURL("st4te\xff", nil)
	wantInvalid(t, err, "not valid Unicode text")
	_, err = c.AuthorizationURL("st4te", map[string]string{"x": "\xed\xa0\x80"})
	wantInvalid(t, err, "not valid Unicode text")
}

func TestARandomStateOf32HexCharactersIsMade(t *testing.T) {
	hex32 := regexp.MustCompile(`^[0-9a-f]{32}$`)
	seen := map[string]bool{}
	for range 50 {
		state := GenerateState()
		if !hex32.MatchString(state) {
			t.Fatalf("state %q", state)
		}
		seen[state] = true
	}
	equal(t, len(seen), 50)
}

func TestTheCodeIsReadFromTheCallbackGivenAs(t *testing.T) {
	c, _ := newClient(t, nil)
	for name, callback := range map[string]string{
		"a full URL":            "https://myapp.example/newsman/callback?shop=1&code=c0de&state=st4te",
		"a URL with a fragment": "https://myapp.example/cb?code=c0de&state=st4te#x",
		"a query string":        "code=c0de&state=st4te",
		"the last of two":       "code=other&code=c0de&state=no&state=st4te",
	} {
		code, err := c.CodeFromCallback(callback, "st4te")
		if err != nil || code != "c0de" {
			t.Errorf("%s: %q %v", name, code, err)
		}
	}
	for name, query := range map[string]url.Values{
		"decoded query parameters": {"code": {"c0de"}, "state": {"st4te"}},
		"the last of two values":   {"code": {"other", "c0de"}, "state": {"no", "st4te"}},
	} {
		code, err := c.CodeFromQuery(query, "st4te")
		if err != nil || code != "c0de" {
			t.Errorf("%s: %q %v", name, code, err)
		}
	}
}

func TestACallbackIsRefusedWith(t *testing.T) {
	c, _ := newClient(t, nil)
	cases := map[string]struct {
		query    url.Values
		expected string
	}{
		"a wrong state":           {url.Values{"code": {"c"}, "state": {"other"}}, "st4te"},
		"a longer state":          {url.Values{"code": {"c"}, "state": {"st4te-and-more"}}, "st4te"},
		"a shorter state":         {url.Values{"code": {"c"}, "state": {"st4"}}, "st4te"},
		"no state":                {url.Values{"code": {"c"}}, "st4te"},
		"an empty expected one":   {url.Values{"code": {"c"}, "state": {""}}, ""},
		"a state that is no text": {url.Values{"code": {"c"}, "state": {"\xed\xa0\x80"}}, "st4te"},
	}
	check := func(name string, err error) {
		oauthErr := wantOAuth(t, err)
		if oauthErr.Code != CodeStateMismatch || CodeStateMismatch != "state_mismatch" ||
			oauthErr.Message() != "state_mismatch: the callback does not belong to this authorization request" {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, c2 := range cases {
		_, err := c.CodeFromQuery(c2.query, c2.expected)
		check(name, err)
	}
	_, err := c.CodeFromCallback("code=c&state=st4te&state=", "st4te")
	check("an empty last state in a query string", err)
}

func TestACustomerWhoDeclinedAndACallbackWithoutACodeAreReported(t *testing.T) {
	c, _ := newClient(t, nil)

	_, err := c.CodeFromQuery(url.Values{"state": {"s"}, "error": {"access_denied"}, "error_description": {"end-user denied authorization"}}, "s")
	declined := wantOAuth(t, err)
	equal(t, declined.IsDeclinedByUser(), true)
	equal(t, declined.Message(), "access_denied: end-user denied authorization")
	equal(t, err.Error(), "newsman: OAuth: access_denied: end-user denied authorization")

	for _, query := range []url.Values{{"state": {"s"}}, {"state": {"s"}, "code": {""}}} {
		_, err := c.CodeFromQuery(query, "s")
		equal(t, wantOAuth(t, err).Message(), "invalid_request: the callback carries no authorization code")
	}

	_, err = c.CodeFromQuery(url.Values{"state": {"s"}, "error": {strings.Repeat("x", 500)}, "error_description": {strings.Repeat("y", 500)}}, "s")
	long := wantOAuth(t, err)
	equal(t, long.Code, strings.Repeat("x", 100))
	equal(t, long.Description, strings.Repeat("y", 300))
	_, err = c.CodeFromQuery(url.Values{"state": {"s"}, "error": {strings.Repeat("ă", 500)}}, "s")
	equal(t, wantOAuth(t, err).Message(), strings.Repeat("ă", 100))

	// The state is checked first: an error nobody can vouch for is not reported.
	_, err = c.CodeFromCallback("error=access_denied&state=evil", "s")
	equal(t, wantOAuth(t, err).Code, "state_mismatch")
	equal(t, declined.IsDeclinedByUser(), true)
	equal(t, (&Error{Code: "access_denied"}).IsDeclinedByUser(), false)
}

func TestTheCodeIsExchangedForAKey(t *testing.T) {
	c, s := newClient(t, []answer{{status: 200, body: tokenAnswer}})

	token, err := c.ExchangeCode(context.Background(), "c0de")
	if err != nil {
		t.Fatal(err)
	}

	r := s.requests[0]
	equal(t, r.URL.String(), "https://newsman.app/admin/oauth/token")
	equal(t, r.Method, "POST")
	equal(t, r.Header, http.Header{
		"Content-Type": {"application/x-www-form-urlencoded"},
		"Accept":       {"application/json"},
		"User-Agent":   {"newsman-sdk-go/" + newsman.Version},
	})
	if len(s.deadlines) != 1 || s.deadlines[0] > 30*time.Second || s.deadlines[0] < 29*time.Second {
		t.Fatalf("deadlines %v", s.deadlines)
	}
	equal(t, s.form(t, 0), url.Values{
		"grant_type": {"authorization_code"}, "code": {"c0de"}, "client_id": {"myapp"},
		"redirect_uri": {redirectURI}, "client_secret": {"s3cret"},
	})
	equal(t, token.AccessToken(), "abc123def456")
	equal(t, token.UserID(), "4711")
	equal(t, token.APIEndpoint(), "https://ssl.newsman.app/api/v2/")
	equal(t, token.Lists(), []string{"1000", "1001"})
	equal(t, token.ListsData(), map[string]List{
		"1000": {ListID: "1000", Name: "Main", Type: "newsletter"},
		"1001": {ListID: "1001", Name: "SMS", Type: "sms"},
	})
	equal(t, []string{token.Username(), token.Firstname(), token.Lastname()}, []string{"ana", "Ana", "Pop"})
	equal(t, token.Raw()["access_token"], any("abc123def456"))
	equal(t, token.Raw(), decodedAnswer(t))
}

func TestTheFormIsWrittenAsABrowserWritesIt(t *testing.T) {
	c, s := newClient(t, []answer{{status: 200, body: tokenAnswer}}, WithClientSecret("a b~*&=ă+/"))

	if _, err := c.ExchangeCode(context.Background(), "c d"); err != nil {
		t.Fatal(err)
	}

	equal(t, s.bodies[0], "grant_type=authorization_code&code=c+d&client_id=myapp"+
		"&redirect_uri=https%3A%2F%2Fmyapp.example%2Fnewsman%2Fcallback%3Fshop%3D1"+
		"&client_secret=a+b%7E*%26%3D%C4%83%2B%2F")
	equal(t, s.form(t, 0).Get("client_secret"), "a b~*&=ă+/")
}

// fakeAPI is a newsman.Transport that answers 200 with a list and notes the request.
type fakeAPI struct{ last *newsman.HTTPRequest }

func (f *fakeAPI) Do(_ context.Context, r *newsman.HTTPRequest, _ time.Duration) (*newsman.HTTPResponse, error) {
	f.last = r
	return &newsman.HTTPResponse{Status: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: []byte(`[{"list_id":"1000"}]`)}, nil
}

func TestATokenGivesAReadyClient(t *testing.T) {
	token := NewToken(decodedAnswer(t))
	plain := NewToken(map[string]any{"access_token": "k", "user_id": 1})

	api, err := token.Client()
	if err != nil {
		t.Fatal(err)
	}
	equal(t, api.UserID(), "4711")
	equal(t, api.Endpoint(), "https://ssl.newsman.app/api/v2/")
	defaultAPI, err := plain.Client()
	if err != nil {
		t.Fatal(err)
	}
	equal(t, defaultAPI.UserID(), "1")
	equal(t, defaultAPI.Endpoint(), "https://api.newsman.app/v2/")
}

func TestTheClientOfATokenTakesMoreSettings(t *testing.T) {
	token := NewToken(decodedAnswer(t))
	fake := &fakeAPI{}

	api, err := token.Client(newsman.WithTimeout(5*time.Second), newsman.WithUserAgentSuffix("MyShop/2.1"), newsman.WithTransport(fake))
	if err != nil {
		t.Fatal(err)
	}
	result, err := api.Call(context.Background(), "list.all", nil)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, result.String(), `[{"list_id":"1000"}]`)
	equal(t, fake.last.URL, "https://ssl.newsman.app/api/v2/list/all")
	equal(t, fake.last.Header.Get("Authorization"), "Bearer 4711-abc123def456")
	if !strings.HasSuffix(fake.last.Header.Get("User-Agent"), " MyShop/2.1") {
		t.Fatalf("User-Agent %q", fake.last.Header.Get("User-Agent"))
	}
	other, err := token.Client(newsman.WithEndpoint("https://api.newsman.app/v2/"))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, other.Endpoint(), "https://api.newsman.app/v2/")
	_, err = NewToken(map[string]any{}).Client()
	wantInvalid(t, err, "")
	_, err = NewToken(nil).Client()
	wantInvalid(t, err, "")
}

func TestTheKeyAndTheSecretAreKeptOutOfLogs(t *testing.T) {
	token := NewToken(decodedAnswer(t))
	c, _ := newClient(t, nil)

	written, _ := json.Marshal(token)
	printed := fmt.Sprintf("%v %+v %#v %s", token, token, token, written)
	if strings.Contains(printed, "abc123def456") {
		t.Fatalf("the key was printed: %s", printed)
	}
	clientPrinted := fmt.Sprintf("%v %+v %#v %s", c, c, c, c.LogValue())
	if strings.Contains(clientPrinted, "s3cret") {
		t.Fatalf("the secret was printed: %s", clientPrinted)
	}
	equal(t, string(written), `{"access_token":"***","user_id":"4711","api_endpoint":"https://ssl.newsman.app/api/v2/","lists":["1000","1001"]}`)
	equal(t, token.String(), `oauth.Token{access_token: ***, user_id: "4711", api_endpoint: "https://ssl.newsman.app/api/v2/", lists: ["1000" "1001"]}`)
	equal(t, token.LogValue().String(), token.String())
}

func TestAnOAuthClientThatIsPrintedNeverShowsTheClientSecret(t *testing.T) {
	c, err := New("myapp", "https://myapp.example/cb", WithClientSecret("s3cret-value"))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, c.String(), `oauth.Client{client_id: "myapp", client_secret: ***, redirect_uri: "https://myapp.example/cb", base_url: "https://newsman.app/admin/oauth/"}`)
	equal(t, c.GoString(), c.String())
}

func TestAnOAuthClientThatIsPrintedShowsThatAPublicClientHasNoSecret(t *testing.T) {
	for _, opts := range [][]Option{nil, {WithClientSecret("")}} {
		c, err := New("myapp", redirectURI, opts...)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(c.String(), "client_secret: <none>") {
			t.Fatalf("%s", c)
		}
	}
}

func TestNoSecretIsSentForAClientRegisteredWithoutOne(t *testing.T) {
	for _, secret := range []string{""} {
		s := &server{answers: []answer{{status: 200, body: tokenAnswer}}}
		c, err := New("myapp", redirectURI, WithClientSecret(secret), WithHTTPClient(&http.Client{Transport: s}))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.ExchangeCode(context.Background(), "c0de"); err != nil {
			t.Fatal(err)
		}
		if _, ok := s.form(t, 0)["client_secret"]; ok || strings.Contains(s.bodies[0], "client_secret") {
			t.Fatalf("a secret was sent: %s", s.bodies[0])
		}
	}
}

func TestTheExchangeReports(t *testing.T) {
	for name, c := range map[string]struct {
		answer  answer
		message string
	}{
		"a refused code":                     {answer{status: 400, body: `{"error": "invalid_grant", "error_description": "code expired"}`}, "invalid_grant: code expired"},
		"a refusal without a reason":         {answer{status: 400, body: `{"error": "invalid_client", "error_description": 5}`}, "invalid_client"},
		"an error with HTTP 200":             {answer{status: 200, body: `{"error": "server_error", "access_token": "k"}`}, "server_error"},
		"an answer without a key":            {answer{status: 200, body: `{"user_id": 1}`}, "invalid_response: NewsMAN answered HTTP 200 with a body that is not an OAuth answer"},
		"an answer without a user id":        {answer{status: 200, body: `{"access_token": "k"}`}, "invalid_response: NewsMAN answered HTTP 200 with a body that is not an OAuth answer"},
		"a key with another status than 200": {answer{status: 201, body: tokenAnswer}, "invalid_response: NewsMAN answered HTTP 201 with a body that is not an OAuth answer"},
		"an answer that is not JSON":         {answer{status: 502, body: "<html>Bad gateway</html>"}, "invalid_response: NewsMAN answered HTTP 502 with a body that is not an OAuth answer"},
		"an answer that is a list":           {answer{status: 200, body: `["access_token", "user_id"]`}, "invalid_response: NewsMAN answered HTTP 200 with a body that is not an OAuth answer"},
		"an answer that is almost JSON":      {answer{status: 200, body: `{"access_token": NaN, "user_id": 1}`}, "invalid_response: NewsMAN answered HTTP 200 with a body that is not an OAuth answer"},
		"an answer with more after it":       {answer{status: 200, body: `{"access_token": "k", "user_id": 1} x`}, "invalid_response: NewsMAN answered HTTP 200 with a body that is not an OAuth answer"},
		"an empty error":                     {answer{status: 400, body: `{"error": ""}`}, "invalid_response: NewsMAN answered HTTP 400 with a body that is not an OAuth answer"},
	} {
		client, s := newClient(t, []answer{c.answer})

		_, err := client.ExchangeCode(context.Background(), "c0de")

		oauthErr := wantOAuth(t, err)
		if oauthErr.Message() != c.message {
			t.Errorf("%s: %q", name, oauthErr.Message())
		}
		if strings.Contains(fmt.Sprintf("%v %#v %s", err, err, oauthErr.Description), "s3cret") {
			t.Errorf("%s: the secret is in the error", name)
		}
		equal(t, len(s.requests), 1)
	}
}

func TestARedirectIsReportedAndNeverFollowed(t *testing.T) {
	c, s := newClient(t, []answer{
		{status: 302, header: http.Header{"Location": {"https://evil.example/steal"}}},
		{status: 200, body: tokenAnswer},
	})

	_, err := c.ExchangeCode(context.Background(), "c0de")

	oauthErr := wantOAuth(t, err)
	equal(t, oauthErr.Code, CodeInvalidResponse)
	equal(t, oauthErr.Message(), "invalid_response: NewsMAN answered HTTP 302 with a body that is not an OAuth answer")
	equal(t, len(s.requests), 1)
}

func TestTheHTTPClientGivenIsCopiedAndNotChanged(t *testing.T) {
	given := &http.Client{Transport: &server{}, Timeout: time.Minute}
	if _, err := New("myapp", redirectURI, WithHTTPClient(given)); err != nil {
		t.Fatal(err)
	}
	equal(t, given.CheckRedirect == nil, true)
	equal(t, given.Timeout, time.Minute)
	_, err := New("myapp", redirectURI, WithHTTPClient(nil))
	wantInvalid(t, err, "The HTTP client is nil.")
}

func TestAKeyIsRevoked(t *testing.T) {
	c, s := newClient(t, []answer{
		{status: 200, body: "{}"},
		{status: 400, body: `{"error": "invalid_token"}`},
		{status: 400, body: `{"error": "unsupported_token_type", "error_description": "mobile key"}`},
		{status: 200, body: "not json"},
		{status: 500, body: "<html>"},
	})
	ctx := context.Background()

	revoked, err := c.Revoke(ctx, "abc")
	equal(t, []any{revoked, err}, []any{true, nil})
	equal(t, s.requests[0].URL.String(), "https://newsman.app/admin/oauth/revoke")
	equal(t, s.requests[0].Method, "POST")
	equal(t, s.bodies[0], "token=abc")
	revoked, err = c.Revoke(ctx, "abc")
	equal(t, []any{revoked, err}, []any{false, nil})
	_, err = c.Revoke(ctx, "abc")
	refused := wantOAuth(t, err)
	equal(t, refused.Code, "unsupported_token_type")
	equal(t, refused.Message(), "unsupported_token_type: mobile key")
	revoked, err = c.Revoke(ctx, "abc")
	equal(t, []any{revoked, err}, []any{true, nil})
	_, err = c.Revoke(ctx, "abc-key")
	broken := wantOAuth(t, err)
	equal(t, broken.Message(), "invalid_response: NewsMAN answered HTTP 500 with a body that is not an OAuth answer")
	if strings.Contains(fmt.Sprintf("%#v", err), "abc-key") {
		t.Fatal("the key is in the error")
	}
	equal(t, len(s.requests), 5)
}

func TestANetworkFailureIsReportedAsATransportError(t *testing.T) {
	failure := &net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset")}
	c, s := newClient(t, []answer{{err: failure}, {err: failure}})
	ctx := context.Background()

	_, exchangeErr := c.ExchangeCode(ctx, "c0de")
	_, revokeErr := c.Revoke(ctx, "abc")

	for _, err := range []error{exchangeErr, revokeErr} {
		var transport *newsman.TransportError
		if !errors.As(err, &transport) || !errors.Is(err, failure) {
			t.Fatalf("err = %v", err)
		}
		equal(t, transport.Message, "The request to newsman.app failed: read tcp: connection reset.")
	}
	// Neither call is tried again: the code may have been used.
	equal(t, len(s.requests), 2)
}

func TestAConnectionThatCannotBeMadeIsReportedAsSuch(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	c, _ := newClient(t, []answer{{err: refused}})

	_, err := c.ExchangeCode(context.Background(), "c0de")

	var transport *newsman.TransportError
	if !errors.As(err, &transport) || transport.Code != "CONNECT" || !transport.ConnectionFailed {
		t.Fatalf("err = %#v", err)
	}
}

func TestTheClientGivesUpAfterItsTimeoutAndSaysHowLongItWaited(t *testing.T) {
	// The fake server waits for the end of the request's context: a one millisecond deadline,
	// no sleep.
	c, s := newClient(t, []answer{{wait: true}}, WithTimeout(time.Millisecond))

	_, err := c.ExchangeCode(context.Background(), "abc")

	var transport *newsman.TransportError
	if !errors.As(err, &transport) || !transport.TimedOut || transport.Code != "TIMEOUT" {
		t.Fatalf("err = %#v", err)
	}
	if !strings.HasSuffix(transport.Message, "no answer within 1ms.") {
		t.Fatalf("message %q", transport.Message)
	}
	equal(t, len(s.requests), 1)

	three, s3 := newClient(t, []answer{{status: 200, body: tokenAnswer}}, WithTimeout(3*time.Second))
	if _, err := three.ExchangeCode(context.Background(), "abc"); err != nil {
		t.Fatal(err)
	}
	if s3.deadlines[0] > 3*time.Second || s3.deadlines[0] < 2*time.Second {
		t.Fatalf("deadline %v", s3.deadlines[0])
	}
}

func TestACancelledContextStopsTheCall(t *testing.T) {
	c, _ := newClient(t, []answer{{wait: true}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := c.ExchangeCode(ctx, "abc")

	var transport *newsman.TransportError
	if !errors.As(err, &transport) || transport.Code != "CANCELED" || !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %#v", err)
	}
}

func TestTheSettingsAreRefused(t *testing.T) {
	for _, c := range []struct {
		clientID, redirect string
		opts               []Option
		message            string
	}{
		{" ", redirectURI, nil, "client id is empty"},
		{"", redirectURI, nil, "client id is empty"},
		{"myapp", "/callback", nil, "callback URL must be"},
		{"myapp", "ftp://x.example/cb", nil, "callback URL must be"},
		{"myapp", "https://", nil, "callback URL must be"},
		{"myapp", "https://x.example:port/cb", nil, "callback URL must be"},
		{"myapp", "", nil, "callback URL must be"},
		{"myapp", redirectURI, []Option{WithBaseURL("http://newsman.app/admin/oauth/")}, "base URL must be"},
		{"myapp", redirectURI, []Option{WithBaseURL("https://newsman.app/oauth?x=1")}, "base URL must be"},
		{"myapp", redirectURI, []Option{WithBaseURL("https://newsman.app/oauth#x")}, "base URL must be"},
		{"myapp", redirectURI, []Option{WithBaseURL("https://newsman.app/oauth/\n")}, "base URL must be"},
		{"myapp", redirectURI, []Option{WithBaseURL("https://new sman.app/oauth/")}, "base URL must be"},
		{"myapp", redirectURI, []Option{WithBaseURL("https://")}, "base URL must be"},
		{"myapp", redirectURI, []Option{WithBaseURL("")}, "base URL must be"},
		{"myapp", redirectURI, []Option{WithTimeout(0)}, "timeout"},
		{"myapp", redirectURI, []Option{WithTimeout(-time.Second)}, "timeout must be greater than zero"},
	} {
		_, err := New(c.clientID, c.redirect, c.opts...)
		wantInvalid(t, err, c.message)
	}
}

func TestTheSettingsCanBeRead(t *testing.T) {
	c, err := New("myapp", "http://localhost:8000/cb")
	if err != nil {
		t.Fatal(err)
	}
	equal(t, c.ClientID(), "myapp")
	equal(t, c.RedirectURI(), "http://localhost:8000/cb")
	equal(t, c.BaseURL(), DefaultBaseURL)
	equal(t, DefaultBaseURL, "https://newsman.app/admin/oauth/")
}

func TestAnotherBaseURLIsUsedWithOrWithoutTheLastSlash(t *testing.T) {
	for _, base := range []string{
		"https://staging.newsman.app/admin/oauth",
		"https://staging.newsman.app/admin/oauth/",
		"https://staging.newsman.app/admin/oauth//",
	} {
		c, s := newClient(t, []answer{{status: 200, body: tokenAnswer}}, WithBaseURL(base))
		if _, err := c.ExchangeCode(context.Background(), "c"); err != nil {
			t.Fatal(err)
		}
		equal(t, c.BaseURL(), "https://staging.newsman.app/admin/oauth/")
		equal(t, s.requests[0].URL.String(), "https://staging.newsman.app/admin/oauth/token")
		authorize, _ := c.AuthorizationURL("s", nil)
		if !strings.HasPrefix(authorize, "https://staging.newsman.app/admin/oauth/authorize?") {
			t.Fatal(authorize)
		}
	}
}

func TestTheCallbackIsReadFromAFullAddressABareQueryStringOrDecodedParameters(t *testing.T) {
	c, _ := newClient(t, nil)
	for callback, want := range map[string][2]string{
		"https://myapp.example/newsman/callback?code=abc&state=xyz#top": {"xyz", "abc"},
		"/newsman/callback?code=abc&state=xyz":                          {"xyz", "abc"},
		"code=abc&state=xyz":                                            {"xyz", "abc"},
		"code=a%20b%2Bc+d&state=x%26y":                                  {"x&y", "a b+c d"},
	} {
		code, err := c.CodeFromCallback(callback, want[0])
		if err != nil || code != want[1] {
			t.Errorf("%s: %q %v", callback, code, err)
		}
	}
	code, err := c.CodeFromQuery(url.Values{"code": {"abc"}, "state": {"xyz"}}, "xyz")
	equal(t, []any{code, err}, []any{"abc", nil})
}

func TestWhatIsNoCallbackAtAllIsRefusedAsACallbackWithoutState(t *testing.T) {
	c, _ := newClient(t, nil)
	for _, callback := range []string{"/newsman/callback", "", "\xff"} {
		_, err := c.CodeFromCallback(callback, "xyz")
		equal(t, wantOAuth(t, err).Code, "state_mismatch")
	}
	_, err := c.CodeFromQuery(nil, "xyz")
	equal(t, wantOAuth(t, err).Code, "state_mismatch")
}

func TestAnEmptyCodeOrKeyIsRefusedBeforeAnythingIsSent(t *testing.T) {
	c, s := newClient(t, []answer{{status: 200, body: tokenAnswer}})
	ctx := context.Background()

	_, err := c.ExchangeCode(ctx, "")
	wantInvalid(t, err, "The authorization code is empty.")
	_, err = c.Revoke(ctx, "")
	wantInvalid(t, err, "The key to revoke is empty.")
	_, err = c.Revoke(ctx, "key-\xed\xa0\x80")
	wantInvalid(t, err, "A value sent to NewsMAN is not valid Unicode text.")
	if strings.Contains(err.Error(), "key-") || errors.Unwrap(err) != nil {
		t.Fatalf("the error shows the key: %v", err)
	}
	equal(t, len(s.requests), 0)
}

func TestATokenReadsWhatNewsmanSentWhateverItsShape(t *testing.T) {
	token := NewToken(map[string]any{
		"access_token": 12345,
		"user_id":      4711.0,
		"api_endpoint": 5,
		"lists":        []any{1000, "1001", nil, "", true, 1002.0, map[string]any{"a": 1}},
		"lists_data": []any{
			map[string]any{"list_id": 1000, "name": "Main", "type": "newsletter"},
			map[string]any{"name": 7},
			"junk",
		},
		"username":  nil,
		"firstname": []any{"Ana"},
		"lastname":  true,
	})
	empty := NewToken(map[string]any{"access_token": nil, "user_id": nil, "lists": "1000", "lists_data": 5})

	equal(t, token.AccessToken(), "12345")
	equal(t, token.UserID(), "4711")
	equal(t, token.APIEndpoint(), "")
	equal(t, token.Lists(), []string{"1000", "1001", "1002"})
	equal(t, token.ListsData(), map[string]List{
		"1000": {ListID: "1000", Name: "Main", Type: "newsletter"},
		"1":    {ListID: "1", Name: "7", Type: ""},
	})
	equal(t, []string{token.Username(), token.Firstname(), token.Lastname()}, []string{"", "", ""})
	equal(t, []any{empty.AccessToken(), empty.UserID(), empty.Lists(), empty.ListsData()},
		[]any{"", "", []string{}, map[string]List{}})
	none := NewToken(nil)
	equal(t, []any{none.AccessToken(), none.Raw()}, []any{"", map[string]any{}})
}

func TestATokenCannotBeChangedAndDoesNotFollowWhatItWasMadeFrom(t *testing.T) {
	answer := decodedAnswer(t)
	token := NewToken(answer)
	answer["access_token"] = "other"
	answer["lists"].([]any)[0] = "9"
	token.Raw()["access_token"] = "other"
	token.Raw()["lists_data"].(map[string]any)["1000"].(map[string]any)["name"] = "Other"
	token.ListsData()["1000"] = List{Name: "Other"}
	token.Lists()[0] = "9"

	equal(t, token.AccessToken(), "abc123def456")
	equal(t, token.Raw()["access_token"], any("abc123def456"))
	equal(t, token.Raw()["lists_data"].(map[string]any)["1000"].(map[string]any)["name"], any("Main"))
	equal(t, token.ListsData()["1000"].Name, "Main")
	equal(t, token.Lists(), []string{"1000", "1001"})
}
