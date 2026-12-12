// Package newsmantest helps test an application that uses the NewsMAN SDK. Nothing leaves the
// machine: a MockAPI answers the calls of a client with the answers queued on it and records
// what was sent.
//
//	api := newsmantest.New()
//	api.Reply([]map[string]any{{"list_id": "1", "list_name": "Main", "list_type": "newsletter"}})
//	client := api.Client()
//
//	lists, err := client.List.All(ctx)
//	last, _ := api.LastRequest()
//	// last.Operation == "list.all"
//
// A MockAPI is a newsman.Transport: give it to a client of your own with
// newsman.WithTransport(api).
package newsmantest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Newsman/newsman-sdk-go"
)

// Token is the authorization token of the clients Client makes.
const Token = "1-testkey"

// RecordedRequest is one request a client made.
type RecordedRequest struct {
	// Method is the HTTP method, in upper case.
	Method string
	URL    string
	// Operation is the operation id worked out from the URL, for example "list.all".
	Operation string
	Header    http.Header
	// Body is the JSON body of a POST; nil for a GET.
	Body []byte
	// Params are the parameters as the server would read them: the decoded JSON body of a POST
	// (numbers as json.Number), or the query string of a GET with every value still text.
	Params map[string]any
	// Timeout is how long the call was allowed to take.
	Timeout time.Duration
}

// Handler works out the answer of a request. It returns the result to answer with (encoded as
// JSON, HTTP 200), a *newsman.HTTPResponse to answer with as it is, or an error (a
// *newsman.TransportError for a network failure) for the call to fail with.
type Handler func(RecordedRequest) any

// MockAPI stands in for the NewsMAN API: it answers with queued answers, in order, and records
// what was sent. It is safe for use by many goroutines at once. The methods that queue return
// the MockAPI, so they can be chained.
type MockAPI struct {
	mu       sync.Mutex
	requests []RecordedRequest
	queue    []Handler
	fallback Handler
}

// New makes a MockAPI with nothing queued.
func New() *MockAPI { return &MockAPI{} }

// Reply queues a successful answer: HTTP 200 with the JSON of result. It panics when result
// cannot be encoded as JSON.
func (m *MockAPI) Reply(result any) *MockAPI {
	body := encode(result)
	return m.ReplyRaw(200, string(body), nil)
}

// ReplyError queues an API error, the way NewsMAN returns it: HTTP 400 with the error envelope.
func (m *MockAPI) ReplyError(code int, message string) *MockAPI {
	return m.ReplyErrorStatus(400, code, message)
}

// ReplyErrorStatus queues an API error with another HTTP status than 400.
func (m *MockAPI) ReplyErrorStatus(status, code int, message string) *MockAPI {
	body := encode(map[string]any{"err": true, "message": message, "code": code})
	return m.ReplyRaw(status, string(body), nil)
}

// ReplyCSV queues a CSV answer.
func (m *MockAPI) ReplyCSV(text string) *MockAPI {
	return m.ReplyRaw(200, text, http.Header{"Content-Type": {"text/csv;charset=UTF-8"}})
}

// ReplyRaw queues a raw HTTP answer. A nil header means a JSON content type.
func (m *MockAPI) ReplyRaw(status int, body string, header http.Header) *MockAPI {
	if header == nil {
		header = http.Header{"Content-Type": {"application/json"}}
	}
	return m.queueHandler(func(RecordedRequest) any {
		return &newsman.HTTPResponse{Status: status, Header: header.Clone(), Body: []byte(body)}
	})
}

// Fail queues a network failure: the connection is reset after the request was sent.
func (m *MockAPI) Fail() *MockAPI {
	return m.FailWith(&newsman.TransportError{Message: "The request to api.newsman.app failed: connection reset."})
}

// FailWith queues a network failure of your own. Set ConnectionFailed for a failure to connect,
// when nothing was sent (the only failure after which the SDK tries a write again), and
// TimedOut with Code "TIMEOUT" for a call stopped by the timeout.
//
//	api.FailWith(&newsman.TransportError{Message: "No route.", ConnectionFailed: true})
func (m *MockAPI) FailWith(err *newsman.TransportError) *MockAPI {
	return m.queueHandler(func(RecordedRequest) any { return err })
}

// ReplyWith queues a function that works out the answer of the next request.
func (m *MockAPI) ReplyWith(h Handler) *MockAPI { return m.queueHandler(h) }

// Always answers every request for which nothing is queued. Without it such a request panics:
// the test itself is wrong.
func (m *MockAPI) Always(h Handler) *MockAPI {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fallback = h
	return m
}

func (m *MockAPI) queueHandler(h Handler) *MockAPI {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.queue = append(m.queue, h)
	return m
}

// Requests are copies of every request sent, oldest first.
func (m *MockAPI) Requests() []RecordedRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]RecordedRequest(nil), m.requests...)
}

// LastRequest is a copy of the last request sent; false when nothing was sent.
func (m *MockAPI) LastRequest() (RecordedRequest, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.requests) == 0 {
		return RecordedRequest{}, false
	}
	return m.requests[len(m.requests)-1], true
}

// Queued is how many queued answers were not used yet.
func (m *MockAPI) Queued() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.queue)
}

// Do is the newsman.Transport: it records the request and answers with the next queued answer,
// or the one of Always. With neither it panics, naming the address of the request.
func (m *MockAPI) Do(_ context.Context, req *newsman.HTTPRequest, timeout time.Duration) (*newsman.HTTPResponse, error) {
	recorded := record(req, timeout)
	m.mu.Lock()
	m.requests = append(m.requests, recorded)
	var h Handler
	if len(m.queue) > 0 {
		h = m.queue[0]
		m.queue = m.queue[1:]
	} else {
		h = m.fallback
	}
	m.mu.Unlock()

	if h == nil {
		panic(fmt.Sprintf("newsmantest: MockAPI has no queued response left for the request to %s.", req.URL))
	}
	switch v := h(recorded).(type) {
	case *newsman.HTTPResponse:
		return v, nil
	case newsman.HTTPResponse:
		return &v, nil
	case error:
		return nil, v
	default:
		return &newsman.HTTPResponse{Status: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: encode(v)}, nil
	}
}

// Client is a client that talks to this mock with the token Token and no wait between two
// tries; opts change its other settings. It panics when an option is wrong.
func (m *MockAPI) Client(opts ...newsman.Option) *newsman.Client {
	all := append([]newsman.Option{
		newsman.WithTransport(m),
		newsman.WithSleep(func(ctx context.Context, _ time.Duration) error { return ctx.Err() }),
	}, opts...)
	c, err := newsman.New(Token, all...)
	if err != nil {
		panic("newsmantest: " + err.Error())
	}
	return c
}

func encode(v any) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic(fmt.Sprintf("newsmantest: the answer cannot be encoded as JSON: %v", err))
	}
	return bytes.TrimRight(b.Bytes(), "\n")
}

func record(req *newsman.HTTPRequest, timeout time.Duration) RecordedRequest {
	r := RecordedRequest{
		Method:  strings.ToUpper(req.Method),
		URL:     req.URL,
		Header:  req.Header.Clone(),
		Params:  map[string]any{},
		Timeout: timeout,
	}
	if r.Header == nil {
		r.Header = http.Header{}
	}
	u, err := url.Parse(req.URL)
	path := ""
	if err == nil {
		path = u.Path
	}
	if req.Body != nil {
		r.Body = append([]byte{}, req.Body...)
		dec := json.NewDecoder(bytes.NewReader(req.Body))
		dec.UseNumber()
		var params map[string]any
		if dec.Decode(&params) == nil && params != nil {
			r.Params = params // anything else carries no parameters
		}
	} else if err == nil {
		values, _ := url.ParseQuery(u.RawQuery)
		for name, v := range values {
			r.Params[name] = v[len(v)-1]
		}
	}

	var segments []string
	for _, s := range strings.Split(path, "/") {
		if s != "" {
			segments = append(segments, s)
		}
	}
	method, namespace := "", ""
	if n := len(segments); n > 0 {
		method = strings.TrimSuffix(segments[n-1], ".csv")
		if n > 1 {
			namespace = segments[n-2]
		}
	}
	r.Operation = namespace + "." + method
	return r
}
