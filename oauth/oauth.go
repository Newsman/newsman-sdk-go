// Package oauth connects an application to a customer's NewsMAN account without asking for an
// API key: the customer approves the application at NewsMAN and the application receives a key.
//
//	client, err := oauth.New("myapp", "https://myapp.example/newsman/callback",
//		oauth.WithClientSecret(os.Getenv("NEWSMAN_OAUTH_SECRET")))
//
//	// 1. Send the customer to NewsMAN.
//	state := oauth.GenerateState() // keep it in the session
//	authorize, err := client.AuthorizationURL(state, nil)
//	http.Redirect(w, r, authorize, http.StatusFound)
//
//	// 2. In the callback: check the answer and exchange the code for a key.
//	code, err := client.CodeFromQuery(r.URL.Query(), stateFromSession)
//	token, err := client.ExchangeCode(ctx, code)
//	api, err := token.Client()
//
//	// 3. When the customer disconnects the application.
//	revoked, err := client.Revoke(ctx, token.AccessToken())
//
// The client id and the client secret are issued by NewsMAN, by hand, for each application.
package oauth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	newsman "github.com/Newsman/newsman-sdk-go"
	"github.com/Newsman/newsman-sdk-go/internal/js"
)

// DefaultBaseURL is the base URL of NewsMAN's OAuth pages.
const DefaultBaseURL = "https://newsman.app/admin/oauth/"

// DefaultTimeout is how long one HTTP call may take.
const DefaultTimeout = 30 * time.Second

func invalid(message string) error { return &newsman.InvalidArgumentError{Message: message} }

// Client runs the OAuth flow of NewsMAN. Make one with New; it is safe for use by many
// goroutines at once. The client secret is kept out of fmt output, logs and every error
// message. A redirect is never followed: it would carry the secret to another host.
type Client struct {
	clientID    string
	secret      string
	redirectURI string
	baseURL     string
	timeout     time.Duration
	http        *http.Client
}

// Option changes a setting of New.
type Option func(*Client) error

// WithClientSecret sets the secret issued with the client id. Leave it out (or empty) for a
// client registered without one.
func WithClientSecret(secret string) Option {
	return func(c *Client) error { c.secret = secret; return nil }
}

// WithBaseURL sets the base URL of NewsMAN's OAuth pages (default DefaultBaseURL). It must be
// https, without a query string or a fragment.
func WithBaseURL(base string) Option {
	return func(c *Client) error {
		if !isBaseURL(base) {
			return invalid("The OAuth base URL must be an https URL without a query string.")
		}
		c.baseURL = strings.TrimRight(base, "/") + "/"
		return nil
	}
}

// WithTimeout sets how long one HTTP call may take (default 30s). The context of a call can end
// it sooner.
func WithTimeout(d time.Duration) Option {
	return func(c *Client) error {
		if d <= 0 {
			return invalid("The timeout must be greater than zero.")
		}
		c.timeout = d
		return nil
	}
}

// WithHTTPClient makes the calls with this *http.Client (proxies, TLS settings, tracing). The
// client is copied and the copy never follows a redirect.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) error {
		if hc == nil {
			return invalid("The HTTP client is nil.")
		}
		c.http = noRedirect(hc)
		return nil
	}
}

func noRedirect(hc *http.Client) *http.Client {
	var c http.Client
	if hc != nil {
		c = *hc
	}
	c.Timeout = 0 // the timeout is set per call, on the context
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &c
}

// New makes an OAuth client.
//
// clientID is the client id NewsMAN issued for the application. redirectURI is the callback
// URL registered for the application, an absolute http or https URL; the same value is used to
// start the flow and to exchange the code. It returns an *newsman.InvalidArgumentError when a
// setting cannot be used.
func New(clientID, redirectURI string, opts ...Option) (*Client, error) {
	if strings.TrimSpace(clientID) == "" {
		return nil, invalid("The OAuth client id is empty.")
	}
	if !isCallbackURL(redirectURI) {
		return nil, invalid("The OAuth callback URL must be an absolute http or https URL.")
	}
	c := &Client{
		clientID:    clientID,
		redirectURI: redirectURI,
		baseURL:     DefaultBaseURL,
		timeout:     DefaultTimeout,
	}
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		if err := opt(c); err != nil {
			return nil, err
		}
	}
	if c.http == nil {
		c.http = noRedirect(nil)
	}
	return c, nil
}

// ClientID is the client id NewsMAN issued for the application.
func (c *Client) ClientID() string { return c.clientID }

// RedirectURI is the callback URL registered for the application.
func (c *Client) RedirectURI() string { return c.redirectURI }

// BaseURL is the base URL of NewsMAN's OAuth pages, with the last slash.
func (c *Client) BaseURL() string { return c.baseURL }

// String shows the settings, with the client secret masked ("<none>" when there is none).
func (c *Client) String() string {
	secret := "<none>"
	if c.secret != "" {
		secret = "***"
	}
	return fmt.Sprintf("oauth.Client{client_id: %q, client_secret: %s, redirect_uri: %q, base_url: %q}",
		c.clientID, secret, c.redirectURI, c.baseURL)
}

// GoString keeps the client secret out of %#v.
func (c *Client) GoString() string { return c.String() }

// LogValue keeps the client secret out of log/slog output.
func (c *Client) LogValue() slog.Value { return slog.StringValue(c.String()) }

// GenerateState returns a random value to send as "state" and to keep in the customer's
// session: 32 hexadecimal characters.
func GenerateState() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic("newsman: OAuth: no random bytes: " + err.Error())
	}
	return hex.EncodeToString(b)
}

// AuthorizationURL returns the URL to send the customer's browser to.
//
// state is the value of GenerateState, kept in the session. extra are more query parameters,
// when NewsMAN asked for some (nil for none); they cannot replace the parameters of the flow.
// It returns an *newsman.InvalidArgumentError when the state is empty (without it the
// callback cannot be told from one an attacker made up) or a value is not valid UTF-8.
func (c *Client) AuthorizationURL(state string, extra map[string]string) (string, error) {
	if state == "" {
		return "", invalid("The OAuth state is empty. Use oauth.GenerateState() and keep the value in the session.")
	}
	type param struct{ name, value string }
	params := []param{
		{"response_type", "code"},
		{"client_id", c.clientID},
		{"scope", "api"},
		{"redirect_uri", c.redirectURI},
	}
	names := make([]string, 0, len(extra))
	for name := range extra {
		names = append(names, name)
	}
	sort.Strings(names)
	stateAdded := false
	for _, name := range names {
		switch name {
		case "response_type", "client_id", "scope", "redirect_uri":
			continue
		case "state":
			params = append(params, param{"state", state})
			stateAdded = true
		default:
			params = append(params, param{name, extra[name]})
		}
	}
	if !stateAdded {
		params = append(params, param{"state", state})
	}
	parts := make([]string, len(params))
	for i, p := range params {
		if !utf8.ValidString(p.name) || !utf8.ValidString(p.value) {
			return "", invalid("A parameter of the authorization URL is not valid Unicode text.")
		}
		parts[i] = percentEncode(p.name) + "=" + percentEncode(p.value)
	}
	return c.baseURL + "authorize?" + strings.Join(parts, "&"), nil
}

// CodeFromCallback reads the callback NewsMAN sent the customer's browser to and returns the
// authorization code.
//
//	code, err := client.CodeFromCallback(r.URL.String(), stateFromSession)
//
// callback is the full URL of the callback request, or its query string. When a parameter
// comes twice, the last value counts. expectedState is the state the flow was started with; an
// empty one (the session expired, the flow was never started here) is refused like a wrong one.
//
// It returns an *Error when the state is not the expected one (CodeStateMismatch, a possible
// forgery), when the customer did not approve (see IsDeclinedByUser), or when no code came back.
func (c *Client) CodeFromCallback(callback, expectedState string) (string, error) {
	query := ""
	if _, after, found := strings.Cut(callback, "?"); found {
		query = after
	} else if strings.Contains(callback, "=") {
		query = callback
	}
	query, _, _ = strings.Cut(query, "#")
	values := map[string]string{}
	for _, pair := range js.ParseQuery(query) {
		values[pair.Name] = pair.Value
	}
	return codeOf(func(name string) (string, bool) {
		v, ok := values[name]
		return v, ok
	}, expectedState)
}

// CodeFromQuery is CodeFromCallback for query parameters already read, for example
// r.URL.Query(). When a parameter comes twice, the last value counts.
func (c *Client) CodeFromQuery(query url.Values, expectedState string) (string, error) {
	return codeOf(func(name string) (string, bool) {
		v := query[name]
		if len(v) == 0 {
			return "", false
		}
		return v[len(v)-1], true
	}, expectedState)
}

func codeOf(get func(string) (string, bool), expectedState string) (string, error) {
	state, _ := get("state")
	if !js.EqualSecret(expectedState, state) {
		return "", &Error{Code: CodeStateMismatch, Description: "the callback does not belong to this authorization request"}
	}
	if code, ok := get("error"); ok {
		description, _ := get("error_description")
		return "", &Error{Code: truncate(code, 100), Description: truncate(description, 300)}
	}
	code, _ := get("code")
	if code == "" {
		return "", &Error{Code: CodeInvalidRequest, Description: "the callback carries no authorization code"}
	}
	return code, nil
}

// ExchangeCode exchanges the authorization code for an API key. Do it as soon as the code
// arrives: a code lives five hours. The call is never repeated: the code may have been used.
//
// It returns an *newsman.InvalidArgumentError when the code is empty, an *Error when NewsMAN
// refuses the exchange (see Error.Code), and a *newsman.TransportError when no HTTP answer was
// received.
func (c *Client) ExchangeCode(ctx context.Context, code string) (*Token, error) {
	if code == "" {
		return nil, invalid("The authorization code is empty.")
	}
	params := [][2]string{
		{"grant_type", "authorization_code"},
		{"code", code},
		{"client_id", c.clientID},
		{"redirect_uri", c.redirectURI},
	}
	if c.secret != "" {
		params = append(params, [2]string{"client_secret", c.secret})
	}
	status, data, err := c.post(ctx, "token", params)
	if err != nil {
		return nil, err
	}
	_, hasKey := data["access_token"]
	_, hasUser := data["user_id"]
	if status != http.StatusOK || !hasKey || !hasUser {
		return nil, errorFrom(status, data)
	}
	return NewToken(data), nil
}

// Revoke gives a key back, for example when the customer uninstalls the application. It
// returns true when the key was revoked now, false when it was already revoked or unknown.
//
// It returns an *newsman.InvalidArgumentError when the key is empty, an *Error when the key
// cannot be revoked here (see Error.Code), and a *newsman.TransportError when no HTTP answer
// was received.
func (c *Client) Revoke(ctx context.Context, accessToken string) (bool, error) {
	if accessToken == "" {
		return false, invalid("The key to revoke is empty.")
	}
	status, data, err := c.post(ctx, "revoke", [][2]string{{"token", accessToken}})
	if err != nil {
		return false, err
	}
	if status == http.StatusOK {
		return true, nil
	}
	if code, _ := data["error"].(string); code == CodeInvalidToken {
		return false, nil
	}
	return false, errorFrom(status, data)
}

var errTimeout = errors.New("the timeout of the NewsMAN SDK")

func (c *Client) post(ctx context.Context, path string, params [][2]string) (int, map[string]any, error) {
	parts := make([]string, len(params))
	for i, p := range params {
		if !utf8.ValidString(p[1]) {
			// The message may not show the value: it may be the secret or a key.
			return 0, nil, invalid("A value sent to NewsMAN is not valid Unicode text.")
		}
		parts[i] = formEncode(p[0]) + "=" + formEncode(p[1])
	}
	target := c.baseURL + path
	where := hostOf(target)

	callCtx, cancel := context.WithTimeoutCause(ctx, c.timeout, errTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, target, strings.NewReader(strings.Join(parts, "&")))
	if err != nil {
		return 0, nil, &newsman.TransportError{Message: fmt.Sprintf("The request to %s could not be made.", where), Err: err}
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "newsman-sdk-go/"+newsman.Version)

	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, transportError(callCtx, ctx, err, where, c.timeout)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, transportError(callCtx, ctx, err, where, c.timeout)
	}
	return resp.StatusCode, decoded(body), nil
}

// decoded is the JSON object of an answer, or an empty map when the answer is not one.
func decoded(body []byte) map[string]any {
	if !json.Valid(body) {
		return map[string]any{}
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var data map[string]any
	if dec.Decode(&data) != nil || data == nil {
		return map[string]any{}
	}
	return data
}

func errorFrom(status int, data map[string]any) error {
	if code, _ := data["error"].(string); code != "" {
		description, _ := data["error_description"].(string)
		return &Error{Code: code, Description: description}
	}
	return &Error{
		Code:        CodeInvalidResponse,
		Description: fmt.Sprintf("NewsMAN answered HTTP %d with a body that is not an OAuth answer", status),
	}
}

func transportError(callCtx, parent context.Context, err error, where string, timeout time.Duration) error {
	reason := err.Error()
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		reason = urlErr.Err.Error() // without the URL net/http puts in front
	}
	if parent.Err() != nil {
		return &newsman.TransportError{
			Message: fmt.Sprintf("The request to %s was stopped: %v.", where, parent.Err()),
			Code:    "CANCELED", Err: parent.Err(),
		}
	}
	if errors.Is(context.Cause(callCtx), errTimeout) {
		return &newsman.TransportError{
			Message: fmt.Sprintf("The request to %s failed: no answer within %s.", where, timeout),
			Code:    "TIMEOUT", TimedOut: true, Err: err,
		}
	}
	code := ""
	var dnsErr *net.DNSError
	var opErr *net.OpError
	var certErr *tls.CertificateVerificationError
	switch {
	case errors.As(err, &dnsErr):
		code = "DNS"
	case errors.As(err, &certErr):
		code = "TLS"
	case errors.As(err, &opErr) && (opErr.Op == "dial" || opErr.Op == "proxyconnect"):
		code = "CONNECT"
	}
	return &newsman.TransportError{
		Message:          fmt.Sprintf("The request to %s failed: %s.", where, reason),
		Code:             code,
		ConnectionFailed: code == "DNS" || code == "CONNECT",
		Err:              err,
	}
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "NewsMAN"
	}
	return u.Host
}

func isCallbackURL(value string) bool {
	u, err := url.Parse(strings.TrimSpace(value))
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != ""
}

func isBaseURL(value string) bool {
	rest, ok := strings.CutPrefix(value, "https://")
	if !ok || strings.ContainsAny(rest, "?#") || strings.IndexFunc(rest, unicode.IsSpace) >= 0 {
		return false
	}
	host, _, _ := strings.Cut(rest, "/")
	return host != ""
}

// percentEncode encodes everything except letters, digits and "-", "_", ".", "~".
func percentEncode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isAlnum(c) || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// formEncode writes a form value as a browser writes it: a space is "+", and everything except
// letters, digits and "-", "_", ".", "*" is percent-encoded.
func formEncode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case isAlnum(c) || c == '-' || c == '_' || c == '.' || c == '*':
			b.WriteByte(c)
		case c == ' ':
			b.WriteByte('+')
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func isAlnum(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9'
}

// truncate keeps at most n characters.
func truncate(s string, n int) string {
	count := 0
	for i := range s {
		if count == n {
			return s[:i]
		}
		count++
	}
	return s
}
