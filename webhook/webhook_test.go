package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	newsman "github.com/Newsman/newsman-sdk-go"
)

const eventsJSON = `[
{"type": "unsub", "data": {"email": " ana@example.org ", "list_id": 1000}},
{"type": "bounce", "data": {"email": "ion@example.org", "hard_bounce": "1"}},
{"type": "bounce", "data": {"email": "soft@example.org", "meta": {"reason": "Soft bounce: mailbox full"}}},
{"type": "bounce", "data": {"email": "hard@example.org", "meta": {"reason": "no such user"}}},
{"type": "subscribe_confirm", "data": {"email": "new@example.org"}},
{"type": "view", "data": {"email": "v@example.org", "send_id": "d28a6e4a", "meta": {"subject": "Hello", "ip": "1.2.3.4"}}},
{"no_type": true},
"junk"
]`

// Webhook payloads in the shape NewsMAN sends them.
const listEventsJSON = `[
{"type": "view", "timestamp": 1765195320, "data": {"newsletter_id": 512345, "subject": "Reduceri de iarnă -30%",
 "view_online_url": "https://short.example/aB3xY", "subscriber_id": 98765432, "email": "ana.popescu@example.com",
 "firstname": "Ana", "lastname": "Popescu"}},
{"type": "click", "timestamp": 1765195377, "data": {"newsletter_id": 512345, "subject": "Reduceri de iarnă -30%",
 "view_online_url": "https://short.example/aB3xY", "subscriber_id": 98765432, "email": "ana.popescu@example.com",
 "firstname": "Ana", "lastname": "Popescu", "link": "https://shop.example.com/promo?utm_source=newsman"}},
{"type": "newsletter_status", "timestamp": 1765190400, "data": {"newsletter_id": 512345, "status": 5}}
]`

const form = "application/x-www-form-urlencoded"

var body = "newsman_events=" + url.QueryEscape(eventsJSON)

// decoded is JSON text decoded as Parse decodes it (numbers as json.Number).
func decoded(t *testing.T, text string) any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func mustParse(t *testing.T, text string) []Event {
	t.Helper()
	events, err := Parse([]byte(text))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return events
}

func types(events []Event) []string {
	out := []string{}
	for _, e := range events {
		out = append(out, e.Type())
	}
	return out
}

func wantInvalid(t *testing.T, err error, message string) {
	t.Helper()
	var bad *newsman.InvalidArgumentError
	if !errors.As(err, &bad) {
		t.Fatalf("want an *InvalidArgumentError, got %v", err)
	}
	if message != "" && bad.Message != message {
		t.Fatalf("message = %q, want %q", bad.Message, message)
	}
}

func equal(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestEventsAreReadFromTheJSONTextOfTheField(t *testing.T) {
	events := mustParse(t, eventsJSON)

	equal(t, types(events), []string{"unsub", "bounce", "bounce", "bounce", "subscribe_confirm", "view"})
	equal(t, events[0].Email(), "ana@example.org")
	equal(t, events[0].IsUnsubscribe(), true)
	equal(t, events[0].Get("list_id"), any(json.Number("1000")))
	equal(t, events[0].Get("nope"), nil)
	var stop, hard []bool
	for _, e := range events {
		stop = append(stop, e.ShouldStopSending())
		hard = append(hard, e.IsHardBounce())
	}
	equal(t, stop, []bool{true, true, false, true, false, false})
	equal(t, hard, []bool{false, true, false, true, false, false})
	equal(t, events[4].IsSubscribe(), true)
	equal(t, events[5].SendID(), "d28a6e4a")
	equal(t, events[5].Meta("subject"), any("Hello"))
	equal(t, events[5].Meta("nope"), nil)
	equal(t, any(events[5].Raw()), decoded(t, eventsJSON).([]any)[5])
	written, err := json.Marshal(events[5])
	if err != nil {
		t.Fatal(err)
	}
	equal(t, decoded(t, string(written)), decoded(t, eventsJSON).([]any)[5])
}

func TestEventsAreReadFromADecodedListAndFromOneEventOnItsOwn(t *testing.T) {
	var list []any
	if err := json.Unmarshal([]byte(eventsJSON), &list); err != nil {
		t.Fatal(err)
	}
	events, err := ParseValue(list)
	if err != nil || len(events) != 6 {
		t.Fatalf("ParseValue(list) = %d events, %v", len(events), err)
	}
	one, err := ParseValue(map[string]any{"type": "spam", "data": map[string]any{"email": "a@example.org"}})
	if err != nil || !one[0].ShouldStopSending() {
		t.Fatalf("one event on its own: %v %v", one, err)
	}
	if events := mustParse(t, "[]"); len(events) != 0 {
		t.Fatalf("[] gave %v", events)
	}
}

func TestEventsAreReadFromJSONTextGivenAsTextOrAsBytes(t *testing.T) {
	for _, v := range []any{eventsJSON, []byte(eventsJSON), json.RawMessage(eventsJSON)} {
		events, err := ParseValue(v)
		if err != nil || len(events) != 6 {
			t.Fatalf("ParseValue(%T) = %d events, %v", v, len(events), err)
		}
	}
}

func TestEventsKeyedBySomethingAreReadAsAList(t *testing.T) {
	list := decoded(t, eventsJSON).([]any)
	text, _ := json.Marshal(map[string]any{"0": list[0], "1": list[4], "2": "junk"})

	equal(t, types(mustParse(t, string(text))), []string{"unsub", "subscribe_confirm"})
	// The members keep the order they were written in.
	reversed := `{"b": {"type": "spam"}, "a": {"type": "unsub"}}`
	equal(t, types(mustParse(t, reversed)), []string{"spam", "unsub"})
	events, err := ParseValue(map[string]any{"0": list[0], "1": list[4], "2": "junk"})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, types(events), []string{"unsub", "subscribe_confirm"})
}

func TestEventsRefuseWhatIsNotAListOfEvents(t *testing.T) {
	for _, value := range []any{
		"not json", `"text"`, "12", "null", 5, nil, 1.5, true, "NaN", "[NaN]", "[Infinity]",
		[]byte("\xff"), "", "[] []", math.NaN(),
	} {
		_, err := ParseValue(value)
		wantInvalid(t, err, "The NewsMAN webhook events are not a JSON list.")
	}
}

func TestEventsTreatAHardBounceFlagThatSaysNoAsASoftBounce(t *testing.T) {
	equal(t, NewEvent("bounce", map[string]any{"hard_bounce": 0, "meta": map[string]any{"reason": "no such user"}}, nil).IsHardBounce(), false)
	equal(t, NewEvent("bounce", map[string]any{"hard_bounce": true}, nil).IsHardBounce(), true)
	equal(t, NewEvent("bounce", map[string]any{}, nil).IsHardBounce(), false)
	equal(t, NewEvent("view", map[string]any{"hard_bounce": true}, nil).IsHardBounce(), false)
	equal(t, NewEvent("view", nil, nil).Raw(), map[string]any{"type": "view", "data": map[string]any{}})
}

func TestAHardBounceFlagSaysYesOnlyAsTrueOrOne(t *testing.T) {
	cases := []struct {
		flag any
		hard bool
	}{
		{true, true}, {1, true}, {1.0, true}, {json.Number("1"), true}, {"1", true}, {"true", true},
		{false, false}, {0, false}, {2, false}, {"0", false}, {"yes", false}, {"", false},
		{nil, false}, {[]any{1}, false},
	}
	for _, c := range cases {
		event := NewEvent("bounce", map[string]any{"hard_bounce": c.flag, "meta": map[string]any{"reason": "no such user"}}, nil)
		if event.IsHardBounce() != c.hard {
			t.Errorf("hard_bounce %#v: IsHardBounce() = %v, want %v", c.flag, !c.hard, c.hard)
		}
	}
}

func TestEventsAreReadFrom(t *testing.T) {
	parsed, _ := url.ParseQuery(body)
	cases := map[string]func() ([]Event, error){
		"form fields":                  func() ([]Event, error) { return FromForm(url.Values{Field: {eventsJSON}}) },
		"form fields read from a body": func() ([]Event, error) { return FromForm(parsed) },
		"the raw body":                 func() ([]Event, error) { return FromBody([]byte(body), "", 0) },
		"a query string":               func() ([]Event, error) { return FromBody([]byte("?"+body), "", 0) },
	}
	for name, read := range cases {
		events, err := read()
		if err != nil || len(events) != 6 {
			t.Errorf("%s: %d events, %v", name, len(events), err)
		}
	}
}

func TestEventsAreNoneWhenTheRequestIsNotANewsmanCall(t *testing.T) {
	for name, read := range map[string]func() ([]Event, error){
		"no fields":       func() ([]Event, error) { return FromForm(url.Values{}) },
		"nil fields":      func() ([]Event, error) { return FromForm(nil) },
		"an empty field":  func() ([]Event, error) { return FromForm(url.Values{Field: {""}}) },
		"a field no text": func() ([]Event, error) { return FromForm(url.Values{Field: {}}) },
		"another field":   func() ([]Event, error) { return FromBody([]byte("a=1"), form, 0) },
		"an empty body":   func() ([]Event, error) { return FromBody(nil, form, 0) },
	} {
		events, err := read()
		if err != nil || len(events) != 0 {
			t.Errorf("%s: %v, %v", name, events, err)
		}
	}
	_, err := FromForm(url.Values{Field: {"x"}})
	wantInvalid(t, err, "")
	_, err = FromBody([]byte("newsman_events=x"), form, 0)
	wantInvalid(t, err, "")
}

func TestTheFirstValueCountsWhenTheFieldComesTwice(t *testing.T) {
	list := decoded(t, eventsJSON).([]any)
	one, _ := json.Marshal([]any{list[0]})
	two, _ := json.Marshal([]any{list[1], list[4]})
	text := "newsman_events=" + url.QueryEscape(string(one)) + "&newsman_events=" + url.QueryEscape(string(two))

	events, err := FromBody([]byte(text), form, 0)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, types(events), []string{"unsub"})
	values, _ := url.ParseQuery(text)
	events, err = FromForm(values)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, types(events), []string{"unsub"})
}

func TestTheFirstValueCountsEvenWhenItIsEmpty(t *testing.T) {
	list := decoded(t, eventsJSON).([]any)
	one, _ := json.Marshal([]any{list[0]})
	text := "newsman_events=&newsman_events=" + url.QueryEscape(string(one))

	events, err := FromBody([]byte(text), form, 0)
	if err != nil || len(events) != 0 {
		t.Fatalf("%v %v", events, err)
	}
	values, _ := url.ParseQuery(text)
	events, err = FromForm(values)
	if err != nil || len(events) != 0 {
		t.Fatalf("%v %v", events, err)
	}
}

func TestEventsAreReadFromTheBodyOfAFormRequest(t *testing.T) {
	for _, contentType := range []string{form, "application/x-www-form-urlencoded; x=1", ""} {
		events, err := FromBody([]byte(body), contentType, 0)
		if err != nil || len(events) != 6 {
			t.Errorf("%q: %d events, %v", contentType, len(events), err)
		}
	}
}

func TestEventsAreReadFromAJSONBodyTooAndABodyThatIsTooLargeIsRefused(t *testing.T) {
	wrapped, _ := json.Marshal(map[string]any{"newsman_events": decoded(t, eventsJSON)})
	wrappedText, _ := json.Marshal(map[string]any{"newsman_events": eventsJSON})
	for _, c := range []struct {
		body, contentType string
		count             int
	}{
		{eventsJSON, "application/json", 6},
		{string(wrapped), "Application/JSON", 6},
		{string(wrappedText), "application/json; charset=utf-8", 6},
		{"{broken", "application/json", 0},
		{"[NaN]", "application/json", 0},
		{"null", "application/json", 0},
		{`{"newsman_events": null}`, "application/json", 0},
		{`{"newsman_events": ""}`, "application/json", 0},
		{`{"newsman_events": ["junk"]}`, "application/json", 0},
	} {
		events, err := FromBody([]byte(c.body), c.contentType, 0)
		if err != nil || len(events) != c.count {
			t.Errorf("%s: %d events, %v; want %d", c.body, len(events), err, c.count)
		}
	}
	_, err := FromBody([]byte("12"), "application/json", 0)
	wantInvalid(t, err, "")
	_, err = FromBody([]byte(eventsJSON), "application/json", 10)
	wantInvalid(t, err, "The webhook request is larger than the accepted size.")
}

func TestTheSizeOfABodyIsCountedInBytes(t *testing.T) {
	text := "newsman_events=" + url.QueryEscape("[]") + "&x=" + strings.Repeat("ă", 10)
	characters := int64(len([]rune(text)))

	if events, err := FromBody([]byte(text), form, int64(len(text))); err != nil || len(events) != 0 {
		t.Fatalf("%v %v", events, err)
	}
	if events, err := FromBody([]byte(text), "", characters+10); err != nil || len(events) != 0 {
		t.Fatalf("%v %v", events, err)
	}
	_, err := FromBody([]byte(text), form, characters+9)
	wantInvalid(t, err, "The webhook request is larger than the accepted size.")
}

// pieces is a request body that gives at most step bytes per read and counts what was read.
type pieces struct {
	data  []byte
	step  int
	reads int
	err   error
}

func (p *pieces) Read(b []byte) (int, error) {
	if len(p.data) == 0 {
		if p.err != nil {
			return 0, p.err
		}
		return 0, io.EOF
	}
	p.reads++
	n := min(len(b), p.step, len(p.data))
	copy(b, p.data[:n])
	p.data = p.data[n:]
	return n, nil
}

func request(body string, contentType string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/newsman/webhook?secret=s3cret", strings.NewReader(body))
	r.Header.Set("Content-Type", contentType)
	return r
}

func TestEventsAreReadFromAnHTTPRequest(t *testing.T) {
	inPieces := request(body, form)
	stream := &pieces{data: []byte(body), step: 40}
	inPieces.Body = io.NopCloser(stream)
	chunked := request(body, form)
	chunked.ContentLength = -1

	for name, r := range map[string]*http.Request{
		"whole":     request(body, form),
		"in pieces": inPieces,
		"as JSON":   request(eventsJSON, "application/json"),
		"chunked":   chunked,
	} {
		events, err := FromRequest(r, 0)
		if err != nil || len(events) != 6 {
			t.Errorf("%s: %d events, %v", name, len(events), err)
		}
	}
	if stream.reads <= 2 {
		t.Fatalf("the body was read in %d pieces", stream.reads)
	}
}

func TestAnHTTPRequestWithoutABodyIsNoNewsmanCall(t *testing.T) {
	get := httptest.NewRequest(http.MethodGet, "/", nil)
	noBody := request("", form)
	noBody.Body = nil
	for name, r := range map[string]*http.Request{"empty": request("", form), "GET": get, "nil body": noBody} {
		events, err := FromRequest(r, 0)
		if err != nil || len(events) != 0 {
			t.Errorf("%s: %v %v", name, events, err)
		}
	}
}

func TestAnHTTPRequestShorterThanItDeclaresIsReadAsFarAsItGoes(t *testing.T) {
	longer := request(body, form)
	longer.ContentLength = int64(len(body) + 500)
	cut := request(body[:60], form)
	cut.ContentLength = int64(len(body))

	events, err := FromRequest(longer, 0)
	if err != nil || len(events) != 6 {
		t.Fatalf("%d events, %v", len(events), err)
	}
	_, err = FromRequest(cut, 0)
	wantInvalid(t, err, "The NewsMAN webhook events are not a JSON list.")
}

func TestAnHTTPRequestThatIsTooLargeIsRefused(t *testing.T) {
	declared := request(strings.Repeat("x", 2000), form)
	undeclared := request(strings.Repeat("x", 2000), form)
	undeclared.ContentLength = -1
	stream := &pieces{data: []byte(strings.Repeat("x", 2000)), step: 600}
	undeclared.Body = io.NopCloser(stream)

	for _, r := range []*http.Request{declared, undeclared} {
		_, err := FromRequest(r, 1000)
		wantInvalid(t, err, "The webhook request is larger than the accepted size.")
	}
	// It stopped at the piece that went over the limit.
	if len(stream.data) == 0 {
		t.Fatal("the body was read to its end")
	}
}

func TestAnHTTPRequestThatDeclaresMoreThanTheAcceptedSizeIsRefusedUnread(t *testing.T) {
	r := request("", form)
	stream := &pieces{data: []byte("newsman_events=%5B%5D"), step: 100}
	r.Body = io.NopCloser(stream)
	r.ContentLength = 6_000_000

	_, err := FromRequest(r, 0)

	wantInvalid(t, err, "The webhook request is larger than the accepted size.")
	if stream.reads != 0 {
		t.Fatalf("the body was read %d times", stream.reads)
	}
}

func TestAnHTTPRequestThatDeclaresASizeWithinTheLimitIsRead(t *testing.T) {
	r := request("newsman_events=%5B%5D", form)
	if r.ContentLength != 21 {
		t.Fatalf("ContentLength = %d", r.ContentLength)
	}
	events, err := FromRequest(r, 0)
	if err != nil || len(events) != 0 {
		t.Fatalf("%v %v", events, err)
	}
}

func TestAnHTTPRequestWhoseBodyBreaksOffIsAnErrorOfItsOwn(t *testing.T) {
	r := request("", form)
	r.Body = io.NopCloser(&pieces{data: []byte(body[:40]), step: 40, err: io.ErrUnexpectedEOF})

	_, err := FromRequest(r, 0)

	var bad *newsman.InvalidArgumentError
	if err == nil || errors.As(err, &bad) || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("err = %v", err)
	}
}

func TestTheEventsOfABodyAlreadyReadIntoTheFormAreRead(t *testing.T) {
	r := request(body, form)
	if err := r.ParseForm(); err != nil {
		t.Fatal(err)
	}
	events, err := FromRequest(r, 0)
	if err != nil || len(events) != 6 {
		t.Fatalf("%d events, %v", len(events), err)
	}
}

func TestTheSecretOfTheURLIsChecked(t *testing.T) {
	equal(t, IsSecretValid("s3cret-long", "s3cret-long"), true)
	equal(t, IsSecretValid("s3cret-long", "s3cret-lonG"), false)
	equal(t, IsSecretValid("s3cret-long", "s3cret-long-and-more"), false)
	equal(t, IsSecretValid("s3cret-long", "s3"), false)
	equal(t, IsSecretValid("s3cret-long", ""), false)
	equal(t, IsSecretValid("", ""), false)
	equal(t, IsSecretValid("secret-ă", "secret-ă"), true)
	equal(t, IsSecretValid("secret-ă", "secret-a"), false)
}

func TestASecretThatIsNotValidUnicodeIsComparedNotAnError(t *testing.T) {
	half := "s3cret-\xed\xa0\xbd"

	equal(t, IsSecretValid("s3cret-long", half), false)
	equal(t, IsSecretValid(half, half), true)
}

func TestTheEventNamesWebhookSetListWebhookAcceptsAreListed(t *testing.T) {
	equal(t, ListEvents(), []string{"import", "subscribe", "newsletter_status", "unsub", "spam", "bounce", "view", "click", "whatsapp"})
	equal(t, TypeReject, "reject")
	equal(t, TypeSubscribeConfirm, "subscribe_confirm")
	equal(t, Field, "newsman_events")
	ListEvents()[0] = "changed"
	equal(t, ListEvents()[0], "import")
}

func TestTheFieldsOfAViewAndOfAClickAreGivenByName(t *testing.T) {
	events := mustParse(t, listEventsJSON)
	view, click := events[0], events[1]

	equal(t, view.Type(), "view")
	seconds, ok := view.Timestamp()
	equal(t, []any{seconds, ok}, []any{1765195320.0, true})
	date, ok := view.Date()
	if !ok || !date.Equal(time.Date(2025, 12, 8, 12, 2, 0, 0, time.UTC)) || date.Location() != time.UTC {
		t.Fatalf("Date() = %v %v", date, ok)
	}
	equal(t, date.Format(time.RFC3339), "2025-12-08T12:02:00Z")
	equal(t, view.NewsletterID(), "512345")
	equal(t, view.SubscriberID(), "98765432")
	equal(t, view.Subject(), "Reduceri de iarnă -30%")
	equal(t, view.ViewOnlineURL(), "https://short.example/aB3xY")
	equal(t, view.Email(), "ana.popescu@example.com")
	equal(t, view.Firstname(), "Ana")
	equal(t, view.Lastname(), "Popescu")
	equal(t, view.Link(), "")
	_, ok = view.NewsletterStatus()
	equal(t, ok, false)
	equal(t, view.ShouldStopSending(), false)

	seconds, _ = click.Timestamp()
	equal(t, seconds, 1765195377.0)
	equal(t, click.Link(), "https://shop.example.com/promo?utm_source=newsman")
	equal(t, click.NewsletterID(), "512345")
}

func TestTheStatusOfANewsletterStatusEventIsGivenAsANumber(t *testing.T) {
	status := mustParse(t, listEventsJSON)[2]

	equal(t, status.NewsletterID(), "512345")
	value, ok := status.NewsletterStatus()
	equal(t, []any{value, ok}, []any{5.0, true})
	equal(t, status.Email(), "")
	equal(t, status.SubscriberID(), "")
	for _, c := range []struct {
		typ    string
		status any
		want   float64
		ok     bool
	}{
		{"newsletter_status", "2", 2, true},
		{"newsletter_status", " 2 ", 2, true},
		{"newsletter_status", "", 0, false},
		{"newsletter_status", "sent", 0, false},
		{"newsletter_status", true, 0, false},
		{"newsletter_status", nil, 0, false},
		{"view", 5, 0, false},
	} {
		value, ok := NewEvent(c.typ, map[string]any{"status": c.status}, nil).NewsletterStatus()
		if value != c.want || ok != c.ok {
			t.Errorf("%s %#v: %v %v", c.typ, c.status, value, ok)
		}
	}
	if _, ok := NewEvent("newsletter_status", nil, nil).NewsletterStatus(); ok {
		t.Fatal("no status gave one")
	}
}

func timestampOf(v any) (float64, bool) {
	return NewEvent("view", nil, map[string]any{"type": "view", "timestamp": v}).Timestamp()
}

func TestAnEventThatCarriesNoneGivesNoTimeAndEmptyFields(t *testing.T) {
	event := NewEvent("subscribe", map[string]any{"email": "a@example.org"}, nil)

	if _, ok := event.Timestamp(); ok {
		t.Fatal("a timestamp")
	}
	if _, ok := event.Date(); ok {
		t.Fatal("a date")
	}
	equal(t, []string{event.NewsletterID(), event.Subject(), event.ViewOnlineURL(), event.Firstname(), event.Lastname()}, []string{"", "", "", "", ""})
	// A time sent as text is read; one that is not a number is not.
	seconds, ok := timestampOf("1765195320")
	equal(t, []any{seconds, ok}, []any{1765195320.0, true})
	for _, v := range []any{"soon", "", "   ", true, math.Inf(1), "1_000", "nan"} {
		if _, ok := timestampOf(v); ok {
			t.Errorf("timestamp %#v was read", v)
		}
	}
}

func TestATimeWithAFractionOrOutOfTheCalendarIsHandled(t *testing.T) {
	half := NewEvent("view", nil, map[string]any{"type": "view", "timestamp": "1765195320.5"})
	far := NewEvent("view", nil, map[string]any{"type": "view", "timestamp": 1e20})

	seconds, _ := half.Timestamp()
	equal(t, seconds, 1765195320.5)
	date, ok := half.Date()
	if !ok || !date.Equal(time.Date(2025, 12, 8, 12, 2, 0, 500_000_000, time.UTC)) {
		t.Fatalf("Date() = %v %v", date, ok)
	}
	seconds, _ = far.Timestamp()
	equal(t, seconds, 1e20)
	if _, ok := far.Date(); ok {
		t.Fatal("a date out of the calendar")
	}
}

func TestTheSubjectOfATransactionalEventIsTakenFromItsMetaPart(t *testing.T) {
	events := mustParse(t, eventsJSON)

	equal(t, events[5].Subject(), "Hello")
	equal(t, NewEvent("view", map[string]any{"subject": " Own ", "meta": map[string]any{"subject": "Meta"}}, nil).Subject(), "Own")
	equal(t, NewEvent("view", map[string]any{"meta": map[string]any{"subject": 7}}, nil).Subject(), "")
	equal(t, NewEvent("view", map[string]any{"meta": "subject"}, nil).Meta("subject"), nil)
}

func TestWhatIsNotAnEventIsSkippedAndTheOthersAreKept(t *testing.T) {
	text := `[null, "open", ["open"], {"type": ""}, {"type": 5},
		{"type": "open", "data": ["not", "an", "object"]},
		{"type": "click", "data": {"send_id": 77, "url": "https://example.org"}},
		{"type": "bounce", "data": {"send_id": {"nested": true}}}]`
	events, err := FromForm(url.Values{Field: {text}})
	if err != nil {
		t.Fatal(err)
	}

	equal(t, types(events), []string{"open", "click", "bounce"})
	equal(t, events[0].Data(), map[string]any{})
	equal(t, events[1].SendID(), "77")
	equal(t, events[2].SendID(), "")
}

func TestASubscribeEventIsASubscriptionAndAnUnsubscribeIsNot(t *testing.T) {
	events, err := FromForm(url.Values{Field: {`[
		{"type": "subscribe", "data": {"email": "a@example.org"}},
		{"type": "subscribe_confirm", "data": {"email": "b@example.org"}},
		{"type": "unsub", "data": {"email": "c@example.org"}}]`}})
	if err != nil {
		t.Fatal(err)
	}
	var subscribe, unsubscribe []bool
	for _, e := range events {
		subscribe = append(subscribe, e.IsSubscribe())
		unsubscribe = append(unsubscribe, e.IsUnsubscribe())
	}
	equal(t, subscribe, []bool{true, true, false})
	equal(t, unsubscribe, []bool{false, false, true})
}

func TestANumberIsGivenAsTheTextTheOtherSDKsGive(t *testing.T) {
	event := NewEvent("view", map[string]any{
		"send_id": 77.0, "newsletter_id": 512345.0, "subscriber_id": 1.5,
		"firstname": true, "lastname": math.NaN(), "link": nil,
	}, nil)

	equal(t, event.SendID(), "77")
	equal(t, event.NewsletterID(), "512345")
	equal(t, event.SubscriberID(), "1.5")
	equal(t, event.Firstname(), "")
	equal(t, event.Lastname(), "")
	equal(t, event.Link(), "")
	for _, c := range []struct {
		value any
		want  string
	}{
		{true, ""}, {1e21, "1e+21"}, {math.NaN(), "NaN"}, {math.Inf(1), "Infinity"},
		{math.Inf(-1), "-Infinity"}, {json.Number("77.0"), "77"}, {json.Number("12345678901234567890"), "12345678901234567890"},
	} {
		equal(t, NewEvent("view", map[string]any{"send_id": c.value}, nil).SendID(), c.want)
	}
	equal(t, NewEvent("view", map[string]any{"newsletter_id": math.Inf(1)}, nil).NewsletterID(), "")
	equal(t, NewEvent("view", map[string]any{"email": 5}, nil).Email(), "")
}

func TestATimeSentAsTextIsReadAsTheOtherSDKsReadIt(t *testing.T) {
	for _, c := range []struct {
		text string
		want float64
		ok   bool
	}{
		{"1765195320", 1765195320, true},
		{" 1765195320\n", 1765195320, true},
		{"+7", 7, true},
		{"-7", -7, true},
		{"007", 7, true},
		{"1.5", 1.5, true},
		{".5", 0.5, true},
		{"5.", 5, true},
		{"1e3", 1000, true},
		{"0x10", 16, true},
		{"0b101", 5, true},
		{"0o17", 15, true},
		{"-0x10", 0, false},
		{"1,5", 0, false},
		{"1 5", 0, false},
		{"12px", 0, false},
		{"Infinity", 0, false},
		{"1e999", 0, false},
		{strings.Repeat("9", 5000), 0, false},
		{"٣", 0, false},
	} {
		got, ok := timestampOf(c.text)
		if got != c.want || ok != c.ok {
			t.Errorf("%.20q: %v %v, want %v %v", c.text, got, ok, c.want, c.ok)
		}
	}
}

func TestAnEventCannotBeChangedAndDoesNotFollowWhatItWasMadeFrom(t *testing.T) {
	data := map[string]any{"email": "a@example.org"}
	event := NewEvent("unsub", data, nil)
	data["email"] = "b@example.org"

	equal(t, event.Email(), "a@example.org")
	event.Data()["email"] = "c@example.org"
	event.Raw()["type"] = "subscribe"
	equal(t, event.Email(), "a@example.org")
	equal(t, event.Raw(), map[string]any{"type": "unsub", "data": map[string]any{"email": "a@example.org"}})
	nested := NewEvent("view", map[string]any{"meta": map[string]any{"ip": "1.2.3.4"}}, nil)
	nested.Get("meta").(map[string]any)["ip"] = "changed"
	equal(t, nested.Meta("ip"), any("1.2.3.4"))
}

func TestTwoEventsWithTheSameContentAreEqualAndAnEventPrintsItself(t *testing.T) {
	list := decoded(t, eventsJSON).([]any)
	one, _ := ParseValue([]any{list[0]})
	first, _ := json.Marshal([]any{list[0]})
	other := mustParse(t, string(first))
	second, _ := ParseValue([]any{list[1]})

	equal(t, one[0].Equal(other[0]), true)
	equal(t, one[0].Equal(second[0]), false)
	equal(t, NewEvent("unsub", map[string]any{"email": "a@example.org"}, nil).String(),
		`webhook.Event{type: "unsub", data: map[email:a@example.org]}`)
}

func TestTwoEventsOfTheSameTypeAboutDifferentPeopleAreNotEqual(t *testing.T) {
	events := mustParse(t, `[{"type": "unsub", "data": {"email": "ana@example.org"}},
		{"type": "unsub", "data": {"email": "ion@example.org"}}]`)
	same := mustParse(t, `[{"type": "unsub", "data": {"email": "ana@example.org"}}]`)[0]

	equal(t, events[0].Equal(events[1]), false)
	equal(t, events[0].Equal(same), true)
}

func TestTwoEventsMadeWithTheSameWholeEventButOtherDataAreNotEqual(t *testing.T) {
	raw := map[string]any{"type": "unsub", "data": map[string]any{"email": "ana@example.org"}}

	equal(t, NewEvent("unsub", map[string]any{"email": "ana@example.org"}, raw).Equal(
		NewEvent("unsub", map[string]any{"email": "ion@example.org"}, raw)), false)
	equal(t, NewEvent("unsub", nil, raw).Equal(NewEvent("spam", nil, raw)), false)
}

func serve(h *Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestTheHandlerCallsTheFunctionForEachEventInOrder(t *testing.T) {
	var seen []string
	h := &Handler{Secret: "s3cret", Handle: func(ctx context.Context, e Event) error {
		if ctx == nil {
			t.Error("no context")
		}
		seen = append(seen, e.Type())
		return nil
	}}

	w := serve(h, request(body, form))

	equal(t, w.Code, http.StatusOK)
	equal(t, seen, []string{"unsub", "bounce", "bounce", "bounce", "subscribe_confirm", "view"})
}

func TestTheHandlerRefusesAWrongSecretBeforeReadingTheBody(t *testing.T) {
	called := false
	h := &Handler{Secret: "s3cret", Handle: func(context.Context, Event) error { called = true; return nil }}
	for _, target := range []string{"/hook", "/hook?secret=wrong", "/hook?secret=s3cret-and-more"} {
		r := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
		r.Header.Set("Content-Type", form)
		stream := &pieces{data: []byte(body), step: 100}
		r.Body = io.NopCloser(stream)

		equal(t, serve(h, r).Code, http.StatusForbidden)
		equal(t, stream.reads, 0)
	}
	other := &Handler{Secret: "k", SecretParam: "key", Handle: func(context.Context, Event) error { return nil }}
	r := httptest.NewRequest(http.MethodPost, "/hook?key=k", strings.NewReader(body))
	equal(t, serve(other, r).Code, http.StatusOK)
	equal(t, called, false)
}

func TestTheHandlerAnswersAnErrorForABadBodyAndForAFailedEvent(t *testing.T) {
	ok := &Handler{Handle: func(context.Context, Event) error { return nil }, MaxBytes: 100}
	equal(t, serve(ok, request(body, form)).Code, http.StatusRequestEntityTooLarge)
	equal(t, serve(ok, request("newsman_events=x", form)).Code, http.StatusBadRequest)
	equal(t, serve(ok, request("a=1", form)).Code, http.StatusOK)

	calls := 0
	failing := &Handler{Handle: func(context.Context, Event) error { calls++; return errors.New("database down") }}
	w := serve(failing, request(body, form))
	equal(t, w.Code, http.StatusInternalServerError)
	equal(t, calls, 1)
	if strings.Contains(w.Body.String(), "database down") {
		t.Fatal("the error of the function reached the answer")
	}
}
