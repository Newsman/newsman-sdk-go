package newsmantest_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Newsman/newsman-sdk-go"
	"github.com/Newsman/newsman-sdk-go/newsmantest"
)

var bg = context.Background()

func call(t *testing.T, c *newsman.Client, operation string, params newsman.Params) string {
	t.Helper()
	r, err := c.Call(bg, operation, params)
	if err != nil {
		t.Fatal(err)
	}
	return string(r.Raw())
}

func operations(api *newsmantest.MockAPI) []string {
	var out []string
	for _, r := range api.Requests() {
		out = append(out, r.Operation)
	}
	return out
}

func last(t *testing.T, api *newsmantest.MockAPI) newsmantest.RecordedRequest {
	t.Helper()
	r, ok := api.LastRequest()
	if !ok {
		t.Fatal("nothing was sent")
	}
	return r
}

// -- the answers ---------------------------------------------------------------------------------

func TestAnswersWithTheQueuedResultsInOrder(t *testing.T) {
	api := newsmantest.New()
	api.Reply([]map[string]any{{"list_id": "1"}}).Reply(5).Reply(nil).Reply("text").Reply(map[string]any{"a": []any{true}})
	c := api.Client()

	var answers []string
	for range 5 {
		answers = append(answers, call(t, c, "list.all", nil))
	}

	if !slices.Equal(answers, []string{`[{"list_id":"1"}]`, `5`, `null`, `"text"`, `{"a":[true]}`}) || api.Queued() != 0 {
		t.Fatal(answers, api.Queued())
	}
}

func TestEveryMethodThatQueuesGivesTheMockBack(t *testing.T) {
	api := newsmantest.New()
	handler := func(newsmantest.RecordedRequest) any { return 1 }

	for _, got := range []*newsmantest.MockAPI{
		api.Reply(1), api.ReplyError(403, "Invalid API Key"), api.ReplyErrorStatus(429, 15, "Too many"),
		api.ReplyCSV("a\n"), api.ReplyRaw(200, "[]", nil), api.Fail(),
		api.FailWith(&newsman.TransportError{Message: "x"}), api.ReplyWith(handler), api.Always(handler),
	} {
		if got != api {
			t.Fatal("not the mock")
		}
	}
	if api.Queued() != 8 {
		t.Fatal(api.Queued())
	}
}

func TestReplyErrorAnswersTheWayNewsmanRefusesACall(t *testing.T) {
	api := newsmantest.New().ReplyError(403, "Invalid API Key").ReplyErrorStatus(429, 15, "Too many")
	c := api.Client()

	_, first := c.Call(bg, "list.all", nil)
	_, second := c.Call(bg, "list.all", nil)

	var e *newsman.APIError
	if !errors.As(first, &e) || e.Code != 403 || e.Message != "Invalid API Key" || e.Status != 400 {
		t.Fatal(first)
	}
	if !errors.As(second, &e) || e.Code != 15 || e.Status != 429 {
		t.Fatal(second)
	}
}

func TestReplyCSVAnswersACSVCall(t *testing.T) {
	api := newsmantest.New().ReplyCSV("id,subject\n1,Hello\n")

	text, err := api.Client().CallCSV(bg, "newsletter.all", newsman.Params{"list_id": 1})

	if err != nil || text != "id,subject\n1,Hello\n" {
		t.Fatal(text, err)
	}
}

func TestReplyRawAnswersWithAnyStatusBodyAndHeaders(t *testing.T) {
	api := newsmantest.New()
	api.ReplyRaw(503, "<html>Down</html>", http.Header{"Content-Type": {"text/html"}, "Retry-After": {"5"}})
	api.ReplyRaw(200, "[1]", nil)

	_, err := api.Client(newsman.WithMaxRetries(0)).Call(bg, "list.all", nil)

	var invalid *newsman.InvalidResponseError
	if !errors.As(err, &invalid) || invalid.Status != 503 || invalid.BodyExcerpt != "<html>Down</html>" {
		t.Fatal(err)
	}
	// JSON is the content type when none is given.
	direct := newsmantest.New().ReplyRaw(204, "", http.Header{"X-Trace": {"abc"}}).ReplyRaw(200, "[]", nil)
	req := &newsman.HTTPRequest{Method: "GET", URL: "https://api.newsman.app/v2/list/all"}
	resp, _ := direct.Do(bg, req, time.Second)
	if resp.Status != 204 || resp.Header.Get("x-trace") != "abc" || len(resp.Body) != 0 {
		t.Fatal(resp)
	}
	resp, _ = direct.Do(bg, req, time.Second)
	if resp.ContentType() != "application/json" {
		t.Fatal(resp.Header)
	}
}

func TestFailMakesTheCallReturnATransportError(t *testing.T) {
	api := newsmantest.New().Fail().
		FailWith(&newsman.TransportError{Message: "No route.", Code: "CONNECT", ConnectionFailed: true}).
		FailWith(&newsman.TransportError{Message: "Too slow.", Code: "TIMEOUT", TimedOut: true})
	c := api.Client(newsman.WithMaxRetries(0))

	_, broken := c.Call(bg, "list.all", nil)
	_, unreachable := c.Call(bg, "list.all", nil)
	_, slow := c.Call(bg, "list.all", nil)

	var te *newsman.TransportError
	if !errors.As(broken, &te) || te.Message != "The request to api.newsman.app failed: connection reset." || te.ConnectionFailed || te.TimedOut {
		t.Fatal(broken)
	}
	if !errors.As(unreachable, &te) || te.Message != "No route." || te.Code != "CONNECT" || !te.ConnectionFailed {
		t.Fatal(unreachable)
	}
	if !errors.As(slow, &te) || te.Code != "TIMEOUT" || te.ConnectionFailed || !te.TimedOut {
		t.Fatal(slow)
	}
	if len(api.Requests()) != 3 {
		t.Fatal(len(api.Requests()))
	}
}

func TestReplyWithWorksTheAnswerOutFromTheRequest(t *testing.T) {
	var seen []newsmantest.RecordedRequest
	api := newsmantest.New()
	api.ReplyWith(func(r newsmantest.RecordedRequest) any {
		seen = append(seen, r)
		n, _ := strconv.Atoi(r.Params["list_id"].(string))
		return n * 2
	}).Reply("next in the queue")
	c := api.Client()

	if got := call(t, c, "list.count", newsman.Params{"list_id": 21}); got != "42" {
		t.Fatal(got)
	}
	if got := call(t, c, "list.count", newsman.Params{"list_id": 21}); got != `"next in the queue"` {
		t.Fatal(got)
	}
	if len(seen) != 1 || !reflect.DeepEqual(seen[0], api.Requests()[0]) {
		t.Fatal(seen)
	}
}

func TestAHandlerMayAnswerWithAWholeHTTPResponse(t *testing.T) {
	api := newsmantest.New()
	api.ReplyWith(func(newsmantest.RecordedRequest) any {
		return &newsman.HTTPResponse{Status: 400, Header: http.Header{"Content-Type": {"application/json"}}, Body: []byte(`{"err":true,"code":9,"message":"No"}`)}
	})
	api.Always(func(newsmantest.RecordedRequest) any {
		return newsman.HTTPResponse{Status: 200, Header: http.Header{"Content-Type": {"text/csv"}}, Body: []byte("a\n")}
	})
	c := api.Client()

	_, err := c.Call(bg, "list.all", nil)
	text, csvErr := c.CallCSV(bg, "newsletter.all", newsman.Params{"list_id": 1})

	var e *newsman.APIError
	if !errors.As(err, &e) || e.Code != 9 {
		t.Fatal(err)
	}
	if csvErr != nil || text != "a\n" {
		t.Fatal(text, csvErr)
	}
}

func TestPanicsOnARequestNobodyPreparedAnAnswerForNamingTheAddress(t *testing.T) {
	api := newsmantest.New()
	c := api.Client(newsman.WithMaxRetries(0))

	// Not an error of the SDK: the test itself is wrong, and no error check hides it.
	var got any
	func() {
		defer func() { got = recover() }()
		c.Call(bg, "list.count", newsman.Params{"list_id": 1})
	}()

	if got != "newsmantest: MockAPI has no queued response left for the request to https://api.newsman.app/v2/list/count?list_id=1." {
		t.Fatal(got)
	}
	if len(api.Requests()) != 1 {
		t.Fatal(len(api.Requests()))
	}
}

func TestAnswersWithTheStandingHandlerOnceTheQueueIsUsedUp(t *testing.T) {
	api := newsmantest.New().Reply([]string{"first"}).Always(func(r newsmantest.RecordedRequest) any { return []string{r.Operation} })
	c := api.Client()

	for _, tc := range []struct {
		operation string
		params    newsman.Params
		want      string
	}{
		{"list.all", nil, `["first"]`},
		{"list.all", nil, `["list.all"]`},
		{"segment.all", newsman.Params{"list_id": 1}, `["segment.all"]`},
	} {
		if got := call(t, c, tc.operation, tc.params); got != tc.want {
			t.Fatal(got)
		}
	}
	if api.Queued() != 0 {
		t.Fatal(api.Queued())
	}
}

func TestTheLastStandingHandlerGivenIsTheOneThatAnswers(t *testing.T) {
	api := newsmantest.New().
		Always(func(newsmantest.RecordedRequest) any { return "old" }).
		Always(func(newsmantest.RecordedRequest) any { return "new" })

	if got := call(t, api.Client(), "list.all", nil); got != `"new"` {
		t.Fatal(got)
	}
}

func TestCountsTheAnswersStillQueued(t *testing.T) {
	api := newsmantest.New().Reply(1).Reply(2).Fail()
	if api.Queued() != 3 {
		t.Fatal(api.Queued())
	}

	call(t, api.Client(), "list.all", nil)

	if api.Queued() != 2 {
		t.Fatal(api.Queued())
	}
}

// -- what it records -----------------------------------------------------------------------------

func TestHasNoLastRequestBeforeAnythingWasSent(t *testing.T) {
	api := newsmantest.New()

	if _, ok := api.LastRequest(); ok || len(api.Requests()) != 0 || api.Queued() != 0 {
		t.Fatal("something was recorded")
	}
}

func TestRecordsAGetWithItsQueryStringAsText(t *testing.T) {
	api := newsmantest.New().Reply([]any{})
	call(t, api.Client(), "subscriber.getByEmail", newsman.Params{"list_id": 1000, "email": "ana+x@newsman.dev", "empty": "", "flag": true})

	r := last(t, api)
	if r.Method != "GET" || r.Operation != "subscriber.getByEmail" || r.Body != nil || r.Timeout != 30*time.Second {
		t.Fatal(r)
	}
	if r.URL != "https://api.newsman.app/v2/subscriber/getByEmail?list_id=1000&email=ana%2Bx%40newsman.dev&empty=&flag=true" {
		t.Fatal(r.URL)
	}
	// As the server would read them: every value still text, an empty one kept.
	if !reflect.DeepEqual(r.Params, map[string]any{"list_id": "1000", "email": "ana+x@newsman.dev", "empty": "", "flag": "true"}) {
		t.Fatal(r.Params)
	}
}

func TestRecordsAPostWithItsJSONBodyDecoded(t *testing.T) {
	api := newsmantest.New().Reply(1)
	call(t, api.Client(), "subscriber.saveSubscribe", newsman.Params{"list_id": 1, "email": "a@newsman.dev", "props": map[string]any{"city": "Iași"}})

	r := last(t, api)
	if r.Method != "POST" || r.Operation != "subscriber.saveSubscribe" || r.URL != "https://api.newsman.app/v2/subscriber/saveSubscribe" {
		t.Fatal(r.Method, r.Operation, r.URL)
	}
	if string(r.Body) != `{"list_id":1,"email":"a@newsman.dev","firstname":null,"lastname":null,"props":{"city":"Iași"}}` {
		t.Fatal(string(r.Body))
	}
	want := map[string]any{
		"list_id": json.Number("1"), "email": "a@newsman.dev", "props": map[string]any{"city": "Iași"},
		"firstname": nil, "lastname": nil,
	}
	if !reflect.DeepEqual(r.Params, want) {
		t.Fatal(r.Params)
	}
}

func TestRecordsTheHeaders(t *testing.T) {
	api := newsmantest.New().Reply(1)
	call(t, api.Client(), "future.newThing", nil)

	r := last(t, api)
	var names []string
	for name := range r.Header {
		names = append(names, name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"Accept", "Authorization", "Content-Type", "User-Agent"}) {
		t.Fatal(names)
	}
	if r.Header.Get("authorization") != "Bearer "+newsmantest.Token {
		t.Fatal(r.Header)
	}
}

func TestWorksTheOperationOutFromTheAddress(t *testing.T) {
	api := newsmantest.New().Always(func(newsmantest.RecordedRequest) any {
		return &newsman.HTTPResponse{Status: 200, Header: http.Header{"Content-Type": {"text/csv"}}, Body: []byte("a\n")}
	})
	c := api.Client(newsman.WithEndpoint("http://localhost:8377/base/v2"))

	for _, op := range []string{"newsletter.all", "download.reported_spam"} {
		if _, err := c.CallCSV(bg, op, newsman.Params{"list_id": 1}); err != nil {
			t.Fatal(err)
		}
	}

	if ops := operations(api); !slices.Equal(ops, []string{"newsletter.all", "download.reported_spam"}) {
		t.Fatal(ops)
	}
	if u := api.Requests()[0].URL; u != "http://localhost:8377/base/v2/newsletter/all.csv?list_id=1" {
		t.Fatal(u)
	}
}

func TestRecordsEveryAttemptOfACallThatIsTriedAgain(t *testing.T) {
	api := newsmantest.New().Fail().Reply([]any{})

	call(t, api.Client(), "list.all", nil)

	if ops := operations(api); !slices.Equal(ops, []string{"list.all", "list.all"}) {
		t.Fatal(ops)
	}
	if r := last(t, api); !reflect.DeepEqual(r, api.Requests()[1]) {
		t.Fatal(r)
	}
}

func TestARecordedRequestCannotBeChangedFromOutside(t *testing.T) {
	api := newsmantest.New().Reply([]any{})
	call(t, api.Client(), "list.all", nil)

	r := last(t, api)
	r.URL = "https://example.test/"
	api.Requests()[0].URL = "https://example.test/"

	if last(t, api).URL != "https://api.newsman.app/v2/list/all" {
		t.Fatal(last(t, api).URL)
	}
}

func TestRecordsWhatIsSentStraightToTheTransport(t *testing.T) {
	api := newsmantest.New().Always(func(newsmantest.RecordedRequest) any { return nil })

	api.Do(bg, &newsman.HTTPRequest{Method: "post", URL: "https://api.newsman.app/", Header: http.Header{"X-Odd": {"1"}}, Body: []byte("not json")}, 2500*time.Millisecond)
	api.Do(bg, &newsman.HTTPRequest{Method: "POST", URL: "https://api.newsman.app/v2/a/b", Body: []byte("[1, 2]")}, 2500*time.Millisecond)

	requests := api.Requests()
	odd, list := requests[0], requests[1]
	if odd.Method != "POST" || odd.Operation != "." || string(odd.Body) != "not json" || len(odd.Params) != 0 {
		t.Fatal(odd)
	}
	if odd.Header.Get("x-odd") != "1" || odd.Timeout != 2500*time.Millisecond {
		t.Fatal(odd.Header, odd.Timeout)
	}
	// A JSON body that is not an object carries no parameters.
	if list.Operation != "a.b" || string(list.Body) != "[1, 2]" || len(list.Params) != 0 {
		t.Fatal(list)
	}
}

// -- the clients ---------------------------------------------------------------------------------

func TestGivesClientsThatTalkToIt(t *testing.T) {
	api := newsmantest.New().Reply([]string{"one"}).Reply([]string{"two"})
	first, second := api.Client(), api.Client()

	if first.UserID() != "1" || call(t, first, "list.all", nil) != `["one"]` || call(t, second, "list.all", nil) != `["two"]` {
		t.Fatal("the clients do not talk to the mock")
	}
	// One queue and one record for both.
	if ops := operations(api); !slices.Equal(ops, []string{"list.all", "list.all"}) || api.Queued() != 0 {
		t.Fatal(ops, api.Queued())
	}
}

func TestTheClientsDoNotWaitBetweenTwoTries(t *testing.T) {
	api := newsmantest.New().Fail().Fail().Reply([]string{"third"})
	started := time.Now()

	got := call(t, api.Client(newsman.WithRetryDelay(10*time.Second)), "list.all", nil)

	// A real wait would take 30 seconds.
	if got != `["third"]` || time.Since(started) > 5*time.Second {
		t.Fatal(got, time.Since(started))
	}
}

func TestTheClientsTakeTheSettingsGiven(t *testing.T) {
	api := newsmantest.New().Fail()
	c := api.Client(newsman.WithEndpoint("http://localhost:8377/v2"), newsman.WithTimeout(5*time.Second),
		newsman.WithMaxRetries(0), newsman.WithUserAgentSuffix("MyShop/2.1"))

	if _, err := c.Call(bg, "list.all", nil); err == nil {
		t.Fatal("no error")
	}

	r := last(t, api)
	if !strings.Contains(c.String(), "1-***") || strings.Contains(c.String(), "testkey") {
		t.Fatal(c.String())
	}
	if r.URL != "http://localhost:8377/v2/list/all" || r.Header.Get("Authorization") != "Bearer "+newsmantest.Token ||
		!strings.HasSuffix(r.Header.Get("User-Agent"), " MyShop/2.1") || r.Timeout != 5*time.Second || len(api.Requests()) != 1 {
		t.Fatal(r)
	}
}

func TestIsATransportToGiveToAClientOfYourOwn(t *testing.T) {
	api := newsmantest.New().Reply([]string{"mine"})
	var _ newsman.Transport = api

	c, err := newsman.New("12345-abc", newsman.WithTransport(api))
	if err != nil {
		t.Fatal(err)
	}

	if got := call(t, c, "list.all", nil); got != `["mine"]` || last(t, api).Header.Get("Authorization") != "Bearer 12345-abc" {
		t.Fatal(got, last(t, api).Header)
	}
}
