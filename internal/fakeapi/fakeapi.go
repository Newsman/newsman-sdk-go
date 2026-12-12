// Package fakeapi is a newsman.Transport for the tests of the packages that sit on the client
// (agent, mcp): it records the requests and answers with queued replies. Nothing leaves the
// machine.
package fakeapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	newsman "github.com/Newsman/newsman-sdk-go"
)

// Token is the token of the test clients.
const Token = "12345-0123456789abcdef0123456789abcdef"

// Request is one request the API received.
type Request struct {
	// Operation is "namespace.method".
	Operation string
	// Method is the HTTP method.
	Method string
	// Params are the parameters: the texts of the query string of a GET, the JSON body of a
	// POST (numbers as json.Number).
	Params map[string]any
}

type reply func(Request) (*newsman.HTTPResponse, error)

// API answers the calls of a client.
type API struct {
	mu       sync.Mutex
	requests []Request
	replies  []reply
	always   reply
}

// New is an API with no reply queued: every call answers null until replies are queued.
func New() *API { return &API{} }

// Client is a client on the API that never waits between retries.
func (a *API) Client(t testing.TB, opts ...newsman.Option) *newsman.Client {
	t.Helper()
	all := append([]newsman.Option{
		newsman.WithTransport(a),
		newsman.WithSleep(func(context.Context, time.Duration) error { return nil }),
	}, opts...)
	c, err := newsman.New(Token, all...)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Do answers one request.
func (a *API) Do(_ context.Context, req *newsman.HTTPRequest, _ time.Duration) (*newsman.HTTPResponse, error) {
	r := decode(req)
	a.mu.Lock()
	a.requests = append(a.requests, r)
	next := a.always
	if len(a.replies) > 0 {
		next = a.replies[0]
		a.replies = a.replies[1:]
	}
	a.mu.Unlock()
	if next == nil {
		return JSON(200, "null"), nil
	}
	return next(r)
}

func (a *API) queue(r reply) *API {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.replies = append(a.replies, r)
	return a
}

// Reply queues an answer: v written as JSON.
func (a *API) Reply(v any) *API {
	body := mustJSON(v)
	return a.queue(func(Request) (*newsman.HTTPResponse, error) { return JSON(200, body), nil })
}

// ReplyRaw queues an answer with this status and body.
func (a *API) ReplyRaw(status int, body string) *API {
	return a.queue(func(Request) (*newsman.HTTPResponse, error) { return JSON(status, body), nil })
}

// ReplyError queues NewsMAN's error envelope.
func (a *API) ReplyError(code int, message string) *API {
	body := mustJSON(map[string]any{"err": true, "message": message, "code": code})
	return a.ReplyRaw(400, body)
}

// Fail queues a failure to reach NewsMAN.
func (a *API) Fail(err error) *API {
	return a.queue(func(Request) (*newsman.HTTPResponse, error) { return nil, err })
}

// Always answers every call that finds no queued reply with what answer gives, as JSON.
func (a *API) Always(answer func(Request) any) *API {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.always = func(r Request) (*newsman.HTTPResponse, error) { return JSON(200, mustJSON(answer(r))), nil }
	return a
}

// Requests are the requests received so far.
func (a *API) Requests() []Request {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]Request(nil), a.requests...)
}

// Last is the last request; it fails the test when there is none.
func (a *API) Last(t testing.TB) Request {
	t.Helper()
	all := a.Requests()
	if len(all) == 0 {
		t.Fatal("no request was sent")
	}
	return all[len(all)-1]
}

// JSON is an HTTP answer with a JSON body.
func JSON(status int, body string) *newsman.HTTPResponse {
	return &newsman.HTTPResponse{Status: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: []byte(body)}
}

func mustJSON(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic(err)
	}
	return strings.TrimSpace(b.String())
}

func decode(req *newsman.HTTPRequest) Request {
	r := Request{Method: req.Method, Params: map[string]any{}}
	u, err := url.Parse(req.URL)
	if err == nil {
		parts := strings.Split(strings.TrimSuffix(u.Path, ".csv"), "/")
		if len(parts) >= 2 {
			r.Operation = parts[len(parts)-2] + "." + parts[len(parts)-1]
		}
		for name, values := range u.Query() {
			r.Params[name] = values[len(values)-1]
		}
	}
	if len(req.Body) > 0 {
		dec := json.NewDecoder(bytes.NewReader(req.Body))
		dec.UseNumber()
		var body map[string]any
		if dec.Decode(&body) == nil {
			for k, v := range body {
				r.Params[k] = v
			}
		}
	}
	return r
}
