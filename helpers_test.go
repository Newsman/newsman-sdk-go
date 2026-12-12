package newsman

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"
)

const testToken = "12345-0123456789abcdef0123456789abcdef"

// fakeAPI is a Transport that records the requests and answers with queued replies.
type fakeAPI struct {
	mu       sync.Mutex
	requests []*HTTPRequest
	replies  []func(*HTTPRequest) (*HTTPResponse, error)
	// lastReply answers once the queue is empty: the last reply repeats.
	lastReply func(*HTTPRequest) (*HTTPResponse, error)
}

func (f *fakeAPI) Do(_ context.Context, req *HTTPRequest, _ time.Duration) (*HTTPResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, req)
	if len(f.replies) > 0 {
		f.lastReply = f.replies[0]
		f.replies = f.replies[1:]
	}
	if f.lastReply == nil {
		return jsonResponse(200, "null"), nil
	}
	return f.lastReply(req)
}

func (f *fakeAPI) reply(status int, body string) *fakeAPI {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replies = append(f.replies, func(*HTTPRequest) (*HTTPResponse, error) { return jsonResponse(status, body), nil })
	return f
}

func (f *fakeAPI) fail(err error) *fakeAPI {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replies = append(f.replies, func(*HTTPRequest) (*HTTPResponse, error) { return nil, err })
	return f
}

func (f *fakeAPI) replyCSV(body string) *fakeAPI {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replies = append(f.replies, func(*HTTPRequest) (*HTTPResponse, error) {
		return &HTTPResponse{Status: 200, Header: http.Header{"Content-Type": {"text/csv"}}, Body: []byte(body)}, nil
	})
	return f
}

func (f *fakeAPI) last() *HTTPRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) == 0 {
		return nil
	}
	return f.requests[len(f.requests)-1]
}

func (f *fakeAPI) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func jsonResponse(status int, body string) *HTTPResponse {
	return &HTTPResponse{Status: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: []byte(body)}
}

// newTestClient is a client on a fakeAPI that never waits.
func newTestClient(t *testing.T, opts ...Option) (*Client, *fakeAPI) {
	t.Helper()
	api := &fakeAPI{}
	all := append([]Option{WithTransport(api), WithSleep(func(context.Context, time.Duration) error { return nil })}, opts...)
	c, err := New(testToken, all...)
	if err != nil {
		t.Fatal(err)
	}
	return c, api
}

// contract is the shared JSON of the PHP SDK: what it knows of every operation and the exact
// request it builds for chosen inputs.
type contractFile struct {
	MaxQueryStringLength int                          `json:"max_query_string_length"`
	Operations           map[string]contractOperation `json:"operations"`
	Requests             []contractRequest            `json:"requests"`
	Errors               []struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Class   string `json:"class"`
	} `json:"errors"`
	Tracking []json.RawMessage `json:"tracking"`
}

type contractOperation struct {
	HTTP      string            `json:"http"`
	Risk      string            `json:"risk"`
	Required  []string          `json:"required"`
	Types     orderedStrings    `json:"types"`
	RateLimit *RateLimit        `json:"rate_limit"`
	Paging    *contractPaging   `json:"paging"`
	CSV       bool              `json:"csv"`
	Request   contractRequest   `json:"request"`
	Extra     map[string]string `json:"-"`
}

type contractPaging struct {
	Style         string  `json:"style"`
	PositionParam string  `json:"position_param"`
	SizeParam     string  `json:"size_param"`
	First         int     `json:"first"`
	DefaultSize   int     `json:"default_size"`
	MinSize       int     `json:"min_size"`
	MaxSize       int     `json:"max_size"`
	ItemsKey      *string `json:"items_key"`
}

type contractRequest struct {
	Operation      string          `json:"operation"`
	Params         json.RawMessage `json:"params"`
	CSV            bool            `json:"csv"`
	TextProtection bool            `json:"text_protection"`
	Method         string          `json:"method"`
	URL            string          `json:"url"`
	Body           *string         `json:"body"`
	Accept         string          `json:"accept"`
	ContentType    *string         `json:"content_type"`
}

// orderedStrings is a JSON object of strings whose key order is kept.
type orderedStrings struct {
	keys   []string
	values map[string]string
}

func (o *orderedStrings) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if _, err := dec.Token(); err != nil {
		return err
	}
	o.values = map[string]string{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		var v string
		if err := dec.Decode(&v); err != nil {
			return err
		}
		o.keys = append(o.keys, tok.(string))
		o.values[tok.(string)] = v
	}
	return nil
}

var (
	contractOnce sync.Once
	contractData contractFile
)

func loadContract(t *testing.T) contractFile {
	t.Helper()
	contractOnce.Do(func() {
		data, err := os.ReadFile("testdata/contract/php-sdk.json")
		if err != nil {
			panic(err)
		}
		if err := json.Unmarshal(data, &contractData); err != nil {
			panic(err)
		}
	})
	return contractData
}

// decodeParams reads the params of a contract case with numbers kept as written.
func decodeParams(t *testing.T, raw json.RawMessage) Params {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var p Params
	if err := dec.Decode(&p); err != nil {
		t.Fatal(err)
	}
	return p
}
