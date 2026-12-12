package newsman

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// HTTPRequest is one HTTP request, ready to be sent.
type HTTPRequest struct {
	Method string
	URL    string
	Header http.Header
	Body   []byte
}

// String keeps the query string (and the Authorization header) out of fmt output.
func (r *HTTPRequest) String() string {
	u, _, _ := strings.Cut(r.URL, "?")
	return r.Method + " " + u
}

// HTTPResponse is one HTTP answer.
type HTTPResponse struct {
	Status int
	Header http.Header
	Body   []byte
}

// ContentType is the Content-Type header of the answer.
func (r *HTTPResponse) ContentType() string { return r.Header.Get("Content-Type") }

// Transport makes the HTTP calls. Do sends the request and returns the answer, whatever its
// status; it returns a *TransportError when no answer was received. It must NOT follow a
// redirect: that would carry the API key to another host. timeout is how long the whole call
// may take.
type Transport interface {
	Do(ctx context.Context, req *HTTPRequest, timeout time.Duration) (*HTTPResponse, error)
}

// httpTransport is the default Transport: Go's net/http. A proxy is taken from the environment
// (HTTPS_PROXY, NO_PROXY), as Go's default client does.
type httpTransport struct {
	client *http.Client
}

func newHTTPTransport(hc *http.Client) *httpTransport {
	var c http.Client
	if hc != nil {
		c = *hc
	}
	c.Timeout = 0 // the timeout of the SDK is set per call, on the context
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &httpTransport{client: &c}
}

func (t *httpTransport) Do(ctx context.Context, r *HTTPRequest, timeout time.Duration) (*HTTPResponse, error) {
	where := hostOf(r.URL)
	callCtx, cancel := context.WithTimeoutCause(ctx, timeout, errSDKTimeout)
	defer cancel()

	var body io.Reader
	if r.Body != nil {
		body = bytes.NewReader(r.Body)
	}
	req, err := http.NewRequestWithContext(callCtx, r.Method, r.URL, body)
	if err != nil {
		return nil, &TransportError{Message: fmt.Sprintf("The request to %s could not be made: %v.", where, err), Err: err}
	}
	for name, values := range r.Header {
		req.Header[name] = values
	}

	resp, err := t.client.Do(req)
	if err != nil {
		return nil, transportError(callCtx, ctx, err, where, timeout)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, transportError(callCtx, ctx, err, where, timeout)
	}
	return &HTTPResponse{Status: resp.StatusCode, Header: resp.Header, Body: data}, nil
}

var errSDKTimeout = errors.New("the timeout of the NewsMAN SDK")

func transportError(callCtx, parent context.Context, err error, where string, timeout time.Duration) *TransportError {
	if parent.Err() != nil {
		return &TransportError{
			Message: fmt.Sprintf("The request to %s was stopped: %v.", where, parent.Err()),
			Code:    "CANCELED", Err: parent.Err(),
			ConnectionFailed: !wasConnected(err),
		}
	}
	if errors.Is(context.Cause(callCtx), errSDKTimeout) {
		if !wasConnected(err) {
			return &TransportError{
				Message: fmt.Sprintf("The request to %s failed: no connection within %s.", where, timeout),
				Code:    "TIMEOUT", TimedOut: true, ConnectionFailed: true, Err: err,
			}
		}
		return &TransportError{
			Message: fmt.Sprintf("The request to %s failed: no answer within %s.", where, timeout),
			Code:    "TIMEOUT", TimedOut: true, Err: err,
		}
	}
	code := ""
	var dnsErr *net.DNSError
	var opErr *net.OpError
	var certErr *tls.CertificateVerificationError
	var recordErr tls.RecordHeaderError
	switch {
	case errors.As(err, &dnsErr):
		code = "DNS"
	case errors.As(err, &certErr), errors.As(err, &recordErr):
		code = "TLS"
	case errors.As(err, &opErr) && opErr.Op == "dial":
		code = "CONNECT"
	case errors.As(err, &opErr) && opErr.Op == "proxyconnect":
		code = "CONNECT"
	}
	return &TransportError{
		Message:          fmt.Sprintf("The request to %s failed: %s.", where, reason(err)),
		Code:             code,
		ConnectionFailed: code != "",
		Err:              err,
	}
}

// wasConnected is false when the error says the connection was never made.
func wasConnected(err error) bool {
	var dnsErr *net.DNSError
	var opErr *net.OpError
	if errors.As(err, &dnsErr) {
		return false
	}
	if errors.As(err, &opErr) && (opErr.Op == "dial" || opErr.Op == "proxyconnect") {
		return false
	}
	return true
}

// reason is the error without the "Post \"https://...?query\":" prefix of net/http, which would
// show the query string.
func reason(err error) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	return err.Error()
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "the API"
	}
	return u.Host
}
