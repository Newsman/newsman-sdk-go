package newsman

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"testing"
	"time"
)

var bg = context.Background()

func TestReturnsTheAnswerAsItCame(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[{"list_id":"1234","list_name":"Test"}]`)
	r, err := c.List.All(bg)
	if err != nil {
		t.Fatal(err)
	}
	var lists []map[string]any
	if err := r.Decode(&lists); err != nil || lists[0]["list_id"] != "1234" {
		t.Fatalf("%v %v", lists, err)
	}
	if string(r.Raw()) != `[{"list_id":"1234","list_name":"Test"}]` {
		t.Fatalf("raw %s", r.Raw())
	}
}

func TestReturnsANumberATextAndANullAsTheyAre(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, "12345678901234567890").reply(200, `"abc"`).reply(200, "null").reply(200, ` 42 `)
	r, _ := c.List.All(bg)
	if r.Value() != json.Number("12345678901234567890") {
		t.Fatalf("number %v", r.Value())
	}
	r, _ = c.List.All(bg)
	if r.String() != "abc" {
		t.Fatalf("text %v", r.String())
	}
	r, _ = c.List.All(bg)
	if !r.IsNull() || r.Value() != nil {
		t.Fatal("null")
	}
	r, _ = c.List.All(bg)
	if n, err := r.Int(); n != 42 || err != nil {
		t.Fatal(n, err)
	}
}

func TestResultIntReadsAnIDSentAsText(t *testing.T) {
	if n, err := NewResult([]byte(`"123"`)).Int(); n != 123 || err != nil {
		t.Fatal(n, err)
	}
	if _, err := NewResult([]byte(`"abc"`)).Int(); err == nil {
		t.Fatal("want an error")
	}
	if !NewResult([]byte(`"1"`)).Bool() || !NewResult([]byte(`true`)).Bool() || NewResult([]byte(`0`)).Bool() {
		t.Fatal("bool")
	}
}

func TestSendsAGetOperationWithGetWithoutBodyOrContentType(t *testing.T) {
	c, api := newTestClient(t)
	if _, err := c.List.All(bg); err != nil {
		t.Fatal(err)
	}
	r := api.last()
	if r.Method != "GET" || r.Body != nil || r.Header.Get("Content-Type") != "" || r.URL != DefaultEndpoint+"list/all" {
		t.Fatalf("%s %s %q", r.Method, r.URL, r.Body)
	}
}

func TestSendsAnUnknownOperationWithPostAndAnEmptyJSONObject(t *testing.T) {
	c, api := newTestClient(t)
	if _, err := c.Call(bg, "foo.barBaz", nil); err != nil {
		t.Fatal(err)
	}
	r := api.last()
	if r.Method != "POST" || string(r.Body) != "{}" || r.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("%s %s", r.Method, r.Body)
	}
}

func TestPutsTheParametersOfAGetOperationInTheQueryString(t *testing.T) {
	c, api := newTestClient(t)
	c.Call(bg, "subscriber.getByEmail", Params{"email": "ana@newsman.dev", "list_id": 1234})
	if got := api.last().URL; got != DefaultEndpoint+"subscriber/getByEmail?list_id=1234&email=ana%40newsman.dev" {
		t.Fatal(got)
	}
}

func TestEncodesAStructuredValueInAGetQueryAsJSON(t *testing.T) {
	c, api := newTestClient(t)
	c.Call(bg, "download.search", Params{"list_id": 1, "criteria": map[string]any{"b": []string{"x"}, "a": 1}, "options": map[string]any{}})
	u, _ := url.Parse(api.last().URL)
	if got := u.Query().Get("criteria"); got != `{"a":1,"b":["x"]}` {
		t.Fatal(got)
	}
	if got := u.Query().Get("options"); got != `{}` {
		t.Fatal(got)
	}
}

func TestSendsTextThatIsNotASCIIAsUTF8(t *testing.T) {
	c, api := newTestClient(t)
	c.Call(bg, "subscriber.saveSubscribe", Params{"list_id": 1, "email": "a@b.c", "firstname": "Ștefan 😀", "ip": "1.2.3.4"})
	if !bytes.Contains(api.last().Body, []byte(`"firstname":"Ștefan 😀"`)) {
		t.Fatalf("%s", api.last().Body)
	}
	c.Call(bg, "subscriber.getByEmail", Params{"list_id": 1, "email": "ș@b.c"})
	if !strings.Contains(api.last().URL, "email=%C8%99%40b.c") {
		t.Fatal(api.last().URL)
	}
}

func TestFallsBackToPostForAGetThatWouldBeTooLong(t *testing.T) {
	c, api := newTestClient(t)
	prefix := "list_id=1&email="
	exact := strings.Repeat("a", maxQueryStringLength-len(prefix))
	c.Call(bg, "subscriber.getByEmail", Params{"list_id": 1, "email": exact})
	if api.last().Method != "GET" {
		t.Fatal("a query string of exactly the longest length stays GET")
	}
	c.Call(bg, "subscriber.getByEmail", Params{"list_id": 1, "email": exact + "a"})
	r := api.last()
	if r.Method != "POST" || !strings.HasSuffix(r.URL, "subscriber/getByEmail") || !bytes.HasPrefix(r.Body, []byte(`{"list_id":1,"email":"aaa`)) {
		t.Fatalf("%s %s", r.Method, r.URL)
	}
}

func TestCarriesTheTokenAndTheUserAgent(t *testing.T) {
	c, api := newTestClient(t, WithUserAgentSuffix(" my-shop/2.1 "))
	c.List.All(bg)
	h := api.last().Header
	if h.Get("Authorization") != "Bearer "+testToken {
		t.Fatal(h.Get("Authorization"))
	}
	ua := h.Get("User-Agent")
	if !strings.HasPrefix(ua, "newsman-sdk-go/"+Version+" go/") || !strings.HasSuffix(ua, " my-shop/2.1") {
		t.Fatal(ua)
	}
}

func TestSendsNilAsNullAndLeavesAnUnsetOptOut(t *testing.T) {
	c, api := newTestClient(t)
	c.Subscriber.SaveSubscribe(bg, SubscriberSaveSubscribeParams{ListID: 1, Email: "a@newsman.dev", IP: "1.2.3.4", Lastname: Null[string]()})
	// firstname, lastname and props are required but nullable: the SDK sends null for them.
	if got := string(api.last().Body); got != `{"list_id":1,"email":"a@newsman.dev","firstname":null,"lastname":null,"ip":"1.2.3.4","props":null}` {
		t.Fatal(got)
	}
	c.Subscriber.Search(bg, SubscriberSearchParams{ListID: 1, Keywords: "x", Status: "subscribed", Start: Value(0), Limit: Value(5)})
	if got := api.last().URL; !strings.HasSuffix(got, "?list_id=1&keywords=x&status=subscribed&since=null&start=0&limit=5") {
		t.Fatal(got)
	}
	c.Call(bg, "list.count", Params{"list_id": 1, "x": nil})
	if !strings.HasSuffix(api.last().URL, "?list_id=1&x=null") {
		t.Fatal(api.last().URL)
	}
}

func TestOptionalParametersAreSentOnlyWhenSet(t *testing.T) {
	c, api := newTestClient(t)
	c.Newsletter.All(bg, NewsletterAllParams{ListID: 1})
	if got := api.last().URL; !strings.HasSuffix(got, "newsletter/all?list_id=1") {
		t.Fatal(got)
	}
	c.Newsletter.All(bg, NewsletterAllParams{ListID: 1, Limit: Any(5)})
	if got := api.last().URL; !strings.HasSuffix(got, "newsletter/all?list_id=1&limit=5") {
		t.Fatal(got)
	}
}

func TestARequiredFieldOfSeveralTypesMustBeGiven(t *testing.T) {
	c, api := newTestClient(t)
	_, err := c.List.Count(bg, ListCountParams{})
	var ie *InvalidArgumentError
	if !errors.As(err, &ie) || !strings.Contains(ie.Message, "ListID (list_id) is required") || api.count() != 0 {
		t.Fatalf("%v", err)
	}
}

func TestWritesTimesAndTypedSlicesAndMapsTheWayJSONHasThem(t *testing.T) {
	c, api := newTestClient(t)
	at := time.Date(2026, 12, 8, 9, 5, 7, 0, time.UTC)
	c.Call(bg, "foo.bar", Params{"a": at, "b": []string{"x", "y"}, "c": map[string]int{"z": 1}, "d": []any{at}, "e": [2]int{1, 2}, "f": json.RawMessage(` {"k": 1} `)})
	if got := string(api.last().Body); got != `{"a":"2026-12-08 09:05:07","b":["x","y"],"c":{"z":1},"d":["2026-12-08 09:05:07"],"e":[1,2],"f":{"k":1}}` {
		t.Fatal(got)
	}
	c.Call(bg, "subscriber.history", Params{"list_id": 1, "since": at})
	if !strings.Contains(api.last().URL, "since=2026-12-08%2009%3A05%3A07") {
		t.Fatal(api.last().URL)
	}
}

func TestRefusesValuesWithoutAJSONFormAndSendsNothing(t *testing.T) {
	c, api := newTestClient(t)
	for _, v := range []any{func() {}, make(chan int), []byte("x"), "\xff", map[string]any{"a": []any{"\xfe"}}} {
		_, err := c.Call(bg, "foo.bar", Params{"a": v})
		var ie *InvalidArgumentError
		if !errors.As(err, &ie) {
			t.Fatalf("%T: %v", v, err)
		}
	}
	for _, v := range []any{"\xff"} {
		_, err := c.Call(bg, "list.count", Params{"list_id": v})
		var ie *InvalidArgumentError
		if !errors.As(err, &ie) {
			t.Fatalf("query %T: %v", v, err)
		}
	}
	if api.count() != 0 {
		t.Fatal("something was sent")
	}
}

func TestRefusesTheOperationNameAndAnEmptyParameterName(t *testing.T) {
	c, api := newTestClient(t)
	for _, op := range []string{"", "list", "list.", ".all", "List.all", "list.all.x", "list/all", "1list.all"} {
		_, err := c.Call(bg, op, nil)
		var ie *InvalidArgumentError
		if !errors.As(err, &ie) || !strings.Contains(ie.Message, `"namespace.method"`) {
			t.Fatalf("%q: %v", op, err)
		}
	}
	if _, err := c.Call(bg, "list.count", Params{"": 1}); err == nil {
		t.Fatal("empty name accepted")
	}
	if api.count() != 0 {
		t.Fatal("something was sent")
	}
}

func TestKeepsAnUnderscoreOfTheMethodNameInTheURL(t *testing.T) {
	c, api := newTestClient(t)
	c.Download.UnsubscribedAll(bg, DownloadUnsubscribedAllParams{ListID: 1})
	if !strings.Contains(api.last().URL, "download/unsubscribed_all?") {
		t.Fatal(api.last().URL)
	}
}

func TestUsesTheEndpointAndHandsTheTimeoutToTheTransport(t *testing.T) {
	var got time.Duration
	tr := transportFunc(func(_ context.Context, r *HTTPRequest, timeout time.Duration) (*HTTPResponse, error) {
		got = timeout
		if r.URL != "http://localhost:8080/v2/list/all" {
			t.Errorf("url %s", r.URL)
		}
		return jsonResponse(200, "[]"), nil
	})
	c, _ := New(testToken, WithTransport(tr), WithEndpoint("http://localhost:8080/v2"), WithTimeout(7*time.Second))
	if _, err := c.List.All(bg); err != nil || got != 7*time.Second {
		t.Fatal(err, got)
	}
}

type transportFunc func(context.Context, *HTTPRequest, time.Duration) (*HTTPResponse, error)

func (f transportFunc) Do(ctx context.Context, r *HTTPRequest, d time.Duration) (*HTTPResponse, error) {
	return f(ctx, r, d)
}

func TestWithGivesACopyWithTheSettingsChanged(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(503, "x")
	cp, err := c.With(WithMaxRetries(0))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cp.List.All(bg); err == nil || api.count() != 1 {
		t.Fatalf("the copy retried: %v %d", err, api.count())
	}
	if c.cfg.maxRetries != DefaultMaxRetries {
		t.Fatal("the client itself changed")
	}
	if _, err := c.With(WithTimeout(0)); err == nil {
		t.Fatal("bad setting accepted")
	}
}

func TestRefusesTheBadToken(t *testing.T) {
	for _, tok := range []string{"", "abc", "12345", "12345-", "-abc", "12a-abc", "12345-abc def", "12345-abc-def", "12345-abç"} {
		_, err := New(tok)
		var ie *InvalidArgumentError
		if !errors.As(err, &ie) || strings.Contains(err.Error(), "abc") {
			t.Fatalf("%q: %v", tok, err)
		}
	}
}

func TestTrimsTheTokenAndBuildsItFromTheUserIDAndTheKey(t *testing.T) {
	c, err := New("  " + testToken + "\n")
	if err != nil || c.UserID() != "12345" {
		t.Fatal(err)
	}
	c, err = NewWithKey(" 12345 ", " abc ")
	if err != nil || string(c.cfg.token) != "12345-abc" {
		t.Fatal(err)
	}
}

func TestTheEndpoint(t *testing.T) {
	good := map[string]string{
		"https://api.example.org/v2":   "https://api.example.org/v2/",
		"https://api.example.org/v2//": "https://api.example.org/v2/",
		" https://x.org:8443/v2/ ":     "https://x.org:8443/v2/",
		"http://localhost:8080/v2":     "http://localhost:8080/v2/",
		"http://127.0.0.1/v2":          "http://127.0.0.1/v2/",
		"http://[::1]:9/v2":            "http://[::1]:9/v2/",
	}
	for in, want := range good {
		c, err := New(testToken, WithEndpoint(in))
		if err != nil || c.Endpoint() != want {
			t.Fatalf("%q: %v %v", in, err, c)
		}
	}
	for _, in := range []string{"", "api.newsman.app/v2", "ftp://x.org", "https://", "https://u:p@x.org/", "https://x.org/?a=1", "https://x.org/#f", "https://x .org/", "https://x.org/\nv2"} {
		if _, err := New(testToken, WithEndpoint(in)); err == nil {
			t.Fatalf("%q accepted", in)
		}
	}
	_, err := New(testToken, WithEndpoint("http://api.newsman.app/v2"))
	if err == nil || !strings.Contains(err.Error(), "unencrypted") {
		t.Fatal(err)
	}
}

func TestChecksTheOtherSettings(t *testing.T) {
	bad := []Option{WithTimeout(0), WithTimeout(-time.Second), WithMaxRetries(-1), WithRetryDelay(-1), WithUserAgentSuffix("a\nb"), WithUserAgentSuffix("ș"), WithHTTPClient(nil), WithTransport(nil)}
	for i, opt := range bad {
		if _, err := New(testToken, opt); err == nil {
			t.Fatalf("option %d accepted", i)
		}
	}
	c, _ := New(testToken)
	if c.cfg.timeout != 30*time.Second || c.cfg.maxRetries != 2 || c.cfg.retryDelay != 500*time.Millisecond || !c.cfg.textProtection || c.cfg.waitOnRateLimit || c.Endpoint() != "https://api.newsman.app/v2/" {
		t.Fatalf("defaults %+v", c.cfg)
	}
}

func TestKeepsTheTokenOutOfFmtLogsAndErrors(t *testing.T) {
	c, _ := newTestClient(t)
	key := strings.SplitN(testToken, "-", 2)[1]
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	logger.Info("client", "client", c, "token", c.cfg.token)
	for _, text := range []string{fmt.Sprint(c), fmt.Sprintf("%v %+v %#v %s", c, c, c, c), fmt.Sprintf("%v %+v %#v", c.cfg.token, c.cfg.token, c.cfg.token), logs.String()} {
		if strings.Contains(text, key) {
			t.Fatalf("the key shows: %s", text)
		}
	}
	if !strings.Contains(fmt.Sprint(c), "12345-***") {
		t.Fatal(fmt.Sprint(c))
	}
	r, _ := c.buildRequest("list.all", nil, false)
	if strings.Contains(fmt.Sprint(r), key) {
		t.Fatal("request shows the key")
	}
}

func TestTheGeneratedNamespacesAreSet(t *testing.T) {
	c, _ := newTestClient(t)
	if c.Subscriber == nil || c.SMS == nil || c.Import == nil || c.Whatsapp == nil || c.Subscriber.c != c {
		t.Fatal("namespaces not set")
	}
	cp, _ := c.With()
	if cp.Subscriber.c != cp {
		t.Fatal("the copy calls through the original")
	}
}
