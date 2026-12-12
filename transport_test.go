package newsman

import (
	"compress/gzip"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func serverClient(t *testing.T, h http.HandlerFunc, opts ...Option) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := New(testToken, append([]Option{WithEndpoint(srv.URL + "/v2"), WithMaxRetries(0)}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestTheHTTPTransportCarriesTheCallAndTheAnswer(t *testing.T) {
	var got *http.Request
	var body string
	c := serverClient(t, func(w http.ResponseWriter, r *http.Request) {
		got = r
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"ok":"ș"}`))
	})
	r, err := c.Call(bg, "subscriber.saveSubscribe", Params{"list_id": 1, "email": "a@b.c", "firstname": "Ștefan", "ip": "1.2.3.4"})
	if err != nil || r.Map()["ok"] != "ș" {
		t.Fatal(err)
	}
	if got.Method != "POST" || got.URL.Path != "/v2/subscriber/saveSubscribe" || got.Header.Get("Authorization") != "Bearer "+testToken ||
		!strings.HasPrefix(got.Header.Get("User-Agent"), "newsman-sdk-go/") || !strings.Contains(body, `"firstname":"Ștefan"`) {
		t.Fatalf("%s %s %v %s", got.Method, got.URL, got.Header, body)
	}
}

func TestTheHTTPTransportRaisesTheEnvelopeAndReturnsCSV(t *testing.T) {
	c := serverClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".csv") {
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			w.Write([]byte("email\na@b.c\n"))
			return
		}
		w.WriteHeader(400)
		w.Write([]byte(`{"err":true,"code":101,"message":"No such list"}`))
	})
	_, err := c.List.All(bg)
	var ae *APIError
	if !errors.As(err, &ae) || ae.Code != 101 || ae.Status != 400 {
		t.Fatal(err)
	}
	text, err := c.Newsletter.AllCSV(bg, NewsletterAllParams{ListID: 1})
	if err != nil || text != "email\na@b.c\n" {
		t.Fatal(err, text)
	}
}

func TestDoesNotFollowARedirect(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("the redirect was followed with", r.Header.Get("Authorization"))
	}))
	defer other.Close()
	c := serverClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/steal", http.StatusFound)
	})
	_, err := c.List.All(bg)
	var ie *InvalidResponseError
	if !errors.As(err, &ie) || ie.Status != 302 {
		t.Fatal(err)
	}
	// Even through an *http.Client that would follow it.
	c2 := serverClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/steal", http.StatusFound)
	}, WithHTTPClient(&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return nil }}))
	if _, err := c2.List.All(bg); !errors.As(err, &ie) {
		t.Fatal(err)
	}
}

func TestDecodesAGzipAnswer(t *testing.T) {
	c := serverClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		gz := gzip.NewWriter(w)
		gz.Write([]byte(`[` + strings.Repeat(`1,`, 100000) + `1]`))
		gz.Close()
	})
	r, err := c.List.All(bg)
	if err != nil || len(r.List()) != 100001 {
		t.Fatal(err)
	}
}

func TestASlowAnswerIsATimeout(t *testing.T) {
	release := make(chan struct{})
	c := serverClient(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-time.After(5 * time.Second):
		}
	}, WithTimeout(100*time.Millisecond))
	defer close(release)
	started := time.Now()
	_, err := c.List.All(bg)
	var te *TransportError
	if !errors.As(err, &te) || !te.TimedOut || te.ConnectionFailed || te.Code != "TIMEOUT" || time.Since(started) > 3*time.Second {
		t.Fatal(err)
	}
	if !strings.Contains(te.Message, "no answer within 100ms") {
		t.Fatal(te.Message)
	}
}

func TestAClosedPortSaysNothingWasSent(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close()
	c, _ := New(testToken, WithEndpoint("http://"+addr+"/v2"), WithMaxRetries(0))
	_, err := c.List.All(bg)
	var te *TransportError
	if !errors.As(err, &te) || !te.ConnectionFailed || te.Code != "CONNECT" || !strings.Contains(te.Message, addr) {
		t.Fatal(err)
	}
}

func TestAConnectionTheServerHangsUpOnIsNotAConnectionThatFailed(t *testing.T) {
	c := serverClient(t, func(w http.ResponseWriter, r *http.Request) {
		conn, _, _ := w.(http.Hijacker).Hijack()
		conn.Close()
	})
	_, err := c.List.All(bg)
	var te *TransportError
	if !errors.As(err, &te) || te.ConnectionFailed {
		t.Fatal(err)
	}
}

func TestTheErrorShowsNoQueryString(t *testing.T) {
	c := serverClient(t, func(w http.ResponseWriter, r *http.Request) {
		conn, _, _ := w.(http.Hijacker).Hijack()
		conn.Close()
	})
	_, err := c.Subscriber.GetByEmail(bg, SubscriberGetByEmailParams{ListID: 1, Email: "private@newsman.dev"})
	if err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal(err)
	}
}
