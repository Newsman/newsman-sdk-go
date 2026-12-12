package newsman

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestTurnsTheEnvelopeIntoTheErrorKind(t *testing.T) {
	cases := []struct {
		code     int
		message  string
		sentinel error
	}{
		{15, "Api usage limit exceeded.", ErrRateLimit},
		{21, "Invalid authorization header", ErrAuthentication},
		{403, "Invalid API Key", ErrAuthentication},
		{403, "API method subscriber.saveSubscribe not allowed for this key", ErrAccessDenied},
		{404, "Unknown method foo", ErrUnknownOperation},
		{407, "Missing required param email", ErrMissingParameter},
		{500, "Internal error", ErrServer},
		{501, "No such user found", ErrAuthentication},
	}
	for _, c := range cases {
		e := NewAPIError(c.message, c.code, "list.all", 400)
		if !errors.Is(e, c.sentinel) {
			t.Errorf("%d %s: kind %v", c.code, c.message, e.Kind)
		}
	}
	// Operations reuse 403, 404 and 501 with their own meanings.
	for _, e := range []*APIError{NewAPIError("Access denied to list", 403, "x.y", 400), NewAPIError("No such list", 404, "x.y", 400), NewAPIError("Other", 501, "x.y", 400)} {
		if e.Kind != KindAPI {
			t.Errorf("%s: kind %v", e.Message, e.Kind)
		}
	}
}

func TestNamesTheMissingParameter(t *testing.T) {
	if p := NewAPIError("Missing required param email", 407, "x.y", 400).Parameter(); p != "email" {
		t.Fatal(p)
	}
	if p := NewAPIError("Missing required param", 407, "x.y", 400).Parameter(); p != "" {
		t.Fatal(p)
	}
}

func TestReadsTheEnvelope(t *testing.T) {
	c, api := newTestClient(t, WithMaxRetries(0))
	cases := map[string]int{
		`{"err":true,"code":"404","message":"No such list"}`: 404,
		`{"err":true,"code":"12abc","message":"x"}`:          12,
		`{"err":true,"code":"abc","message":"x"}`:            0,
		`{"err":true,"code":404.0,"message":"x"}`:            404,
		`{"err":true,"code":true,"message":12}`:              0,
		`{"message":"x","err":true,"code":-3,"other":[1,2]}`: -3,
	}
	for body, code := range cases {
		api.reply(400, body)
		_, err := c.List.All(bg)
		var ae *APIError
		if !errors.As(err, &ae) || ae.Code != code || ae.Status != 400 || ae.Operation != "list.all" {
			t.Errorf("%s: %v", body, err)
		}
	}
	api.reply(200, `{"err":true,"code":12,"message":"x"}`)
	_, err := c.List.All(bg)
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 200 {
		t.Fatal("status kept", err)
	}
	if ae.Error() != "newsman: list.all failed with code 12: x" {
		t.Fatal(ae.Error())
	}
	// err true alone, or a code that is an object, is not the envelope.
	for _, body := range []string{`{"err":true}`, `{"err":true,"code":{},"message":"x"}`, `{"err":"true","code":1,"message":"x"}`} {
		api.reply(200, body)
		if _, err := c.List.All(bg); err != nil {
			t.Errorf("%s: %v", body, err)
		}
	}
}

func TestAnAnswerThatIsNotOfTheAPIIsAnInvalidResponse(t *testing.T) {
	c, api := newTestClient(t, WithMaxRetries(0))
	long := strings.Repeat("x", 800)
	for _, r := range []struct {
		status int
		body   string
	}{{404, "<html>Not found</html>"}, {201, `{"a":1}`}, {200, long}, {200, ""}, {200, "[1] [2]"}, {200, "NaN"}} {
		api.reply(r.status, r.body)
		_, err := c.List.All(bg)
		var ie *InvalidResponseError
		if !errors.As(err, &ie) || ie.Status != r.status || len(ie.BodyExcerpt) > 500 || ie.Operation != "list.all" {
			t.Errorf("%d %.20s: %v", r.status, r.body, err)
		}
	}
}

func TestACSVErrorStillComesAsTheEnvelope(t *testing.T) {
	c, api := newTestClient(t, WithMaxRetries(0))
	api.reply(400, `{"err":true,"code":101,"message":"No such list"}`)
	_, err := c.CallCSV(bg, "download.subscribed", Params{"list_id": 1})
	var ae *APIError
	if !errors.As(err, &ae) || ae.Code != 101 {
		t.Fatal(err)
	}
	api.replies = nil
	api.replies = append(api.replies, func(*HTTPRequest) (*HTTPResponse, error) {
		return &HTTPResponse{Status: 500, Header: http.Header{"Content-Type": {"text/html"}}, Body: []byte("oops")}, nil
	})
	_, err = c.CallCSV(bg, "download.subscribed", Params{"list_id": 1})
	var ie *InvalidResponseError
	if !errors.As(err, &ie) || !strings.Contains(ie.Message, "no CSV") {
		t.Fatal(err)
	}
}

func TestATransportErrorUnwraps(t *testing.T) {
	inner := errors.New("inner")
	e := &TransportError{Message: "failed", Err: inner}
	if !errors.Is(e, inner) || e.Error() != "newsman: failed" {
		t.Fatal(e)
	}
}
