package newsman

import (
	"errors"
	"net/http"
	"reflect"
	"testing"
)

// replyRaw queues an answer with the given status, body and headers.
func (f *fakeAPI) replyRaw(status int, body string, header http.Header) *fakeAPI {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replies = append(f.replies, func(*HTTPRequest) (*HTTPResponse, error) {
		return &HTTPResponse{Status: status, Header: header, Body: []byte(body)}, nil
	})
	return f
}

func TestCSVReturnsTheTextFromTheCSVURLAskingForCSVOrJSON(t *testing.T) {
	c, api := newTestClient(t)
	api.replyCSV("id,subject\n1,Hello\n")

	text, err := c.Newsletter.AllCSV(bg, NewsletterAllParams{ListID: 1})

	if err != nil || text != "id,subject\n1,Hello\n" {
		t.Fatal(text, err)
	}
	r := api.last()
	if r.URL != "https://api.newsman.app/v2/newsletter/all.csv?list_id=1" || r.Method != "GET" ||
		r.Header.Get("Accept") != "text/csv, application/json" || operationOf(r) != "newsletter.all" {
		t.Fatal(r.Method, r.URL, r.Header)
	}
}

func TestCSVCallCSVTakesTheParametersAsParams(t *testing.T) {
	c, api := newTestClient(t)
	api.replyCSV("a\n1\n")

	text, err := c.CallCSV(bg, "newsletter.all", Params{"list_id": 1, "status": 5})

	if err != nil || text != "a\n1\n" || api.last().URL != "https://api.newsman.app/v2/newsletter/all.csv?list_id=1&status=5" {
		t.Fatal(text, err, api.last().URL)
	}
}

func TestCSVReturnsTheTextAsItCameWhateverItLooksLike(t *testing.T) {
	c, api := newTestClient(t)
	bodies := []string{"", "[1,2]", "name\n„Ștefan”;€\r\n"}
	for _, body := range bodies {
		api.replyCSV(body)
	}
	// CSV that happens to be JSON is still the file: the content type says so.
	for _, body := range bodies {
		if text, err := c.CallCSV(bg, "newsletter.all", Params{"list_id": 1}); err != nil || text != body {
			t.Fatalf("%q %v", text, err)
		}
	}
}

func TestCSVTakesAnyContentTypeThatIsNotJSONForTheFile(t *testing.T) {
	c, api := newTestClient(t)
	api.replyRaw(200, "a,b\n", http.Header{"Content-Type": {"application/octet-stream"}})
	api.replyRaw(200, "a,b\n", nil)

	for range 2 {
		if text, err := c.CallCSV(bg, "newsletter.all", Params{"list_id": 1}); err != nil || text != "a,b\n" {
			t.Fatal(text, err)
		}
	}
}

func TestCSVSendsACSVCallOfAWriteOperationAsPostToTheCSVURL(t *testing.T) {
	c, api := newTestClient(t)
	api.replyCSV("a\n")

	if _, err := c.CallCSV(bg, "future.newThing", Params{"list_id": 1}); err != nil {
		t.Fatal(err)
	}

	r := api.last()
	if r.Method != "POST" || r.URL != "https://api.newsman.app/v2/future/newThing.csv" || string(r.Body) != `{"list_id":1}` ||
		r.Header.Get("Accept") != "text/csv, application/json" {
		t.Fatal(r.Method, r.URL, string(r.Body), r.Header)
	}
}

func TestCSVReturnsAnErrorEnvelopeAsAnAPIError(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(400, `{"err":true,"message":"Output format not allowed","code":405}`)

	_, err := c.CallCSV(bg, "list.count", Params{"list_id": 1})

	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != 405 || apiErr.Operation != "list.count" || apiErr.Status != 400 {
		t.Fatal(err)
	}
}

func TestCSVReturnsAnErrorEnvelopeThatCameWith200Too(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `{"err":true,"message":"Api usage limit exceeded. Max 1000 calls","code":15}`)

	_, err := c.CallCSV(bg, "newsletter.all", Params{"list_id": 1})

	if !errors.Is(err, ErrRateLimit) {
		t.Fatal(err)
	}
}

func TestCSVTreatsAJSONAnswerToACSVCallAsAnInvalidResponse(t *testing.T) {
	c, api := newTestClient(t, WithMaxRetries(0))
	api.reply(200, "[1, 2]")

	_, err := c.CallCSV(bg, "newsletter.all", Params{"list_id": 1})

	var invalid *InvalidResponseError
	if !errors.As(err, &invalid) || invalid.Message != "NewsMAN answered newsletter.all with HTTP 200 and no CSV." || invalid.BodyExcerpt != "[1, 2]" {
		t.Fatal(err)
	}
}

func TestCSVTreatsAnAnswerThatIsNot200AsAnInvalidResponse(t *testing.T) {
	c, api := newTestClient(t, WithMaxRetries(0))
	api.replyRaw(502, "<html>Bad Gateway</html>", http.Header{"Content-Type": {"text/html"}})
	api.replyRaw(204, "", http.Header{"Content-Type": {"text/csv"}})

	_, gateway := c.CallCSV(bg, "newsletter.all", Params{"list_id": 1})
	_, empty := c.CallCSV(bg, "newsletter.all", Params{"list_id": 1})

	var invalid *InvalidResponseError
	if !errors.As(gateway, &invalid) || invalid.Status != 502 || invalid.Operation != "newsletter.all" ||
		invalid.Message != "NewsMAN answered newsletter.all with HTTP 502 and no CSV." {
		t.Fatal(gateway)
	}
	if !errors.As(empty, &invalid) || invalid.Status != 204 {
		t.Fatal(empty)
	}
}

func TestCSVRefusesABadOperationNameBeforeAnythingIsSent(t *testing.T) {
	c, api := newTestClient(t)

	_, err := c.CallCSV(bg, "newsletter/all", nil)

	var invalid *InvalidArgumentError
	if !errors.As(err, &invalid) || api.count() != 0 {
		t.Fatal(err, api.count())
	}
}

func TestCSVKnowsWhichOperationsCanAnswerWithCSV(t *testing.T) {
	for id, want := range map[string]bool{
		"newsletter.all": true, "automation.stats": true, "list.subscribersEvolution": true,
		"list.count": false, "nope.nope": false,
	} {
		if op, _ := OperationInfo(id); op.CSV != want {
			t.Fatal(id)
		}
	}
}

func TestCSVTheOtherCSVOperationsHaveACSVMethodToo(t *testing.T) {
	c, _ := newTestClient(t)

	for _, m := range []reflect.Value{
		reflect.ValueOf(c.Automation).MethodByName("StatsCSV"),
		reflect.ValueOf(c.List).MethodByName("SubscribersEvolutionCSV"),
	} {
		if !m.IsValid() {
			t.Fatal("a CSV method is missing")
		}
	}
	if reflect.ValueOf(c.List).MethodByName("CountCSV").IsValid() {
		t.Fatal("list.count has a CSV method")
	}
}
