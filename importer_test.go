package newsman

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func importRows(count int) []map[string]any {
	out := make([]map[string]any, count)
	for n := range count {
		out[n] = map[string]any{"email": fmt.Sprintf("s%d@newsman.dev", n)}
	}
	return out
}

func newImporter(t *testing.T, c *Client, opts ...ImporterOption) *SubscriberImporter {
	t.Helper()
	im, err := NewSubscriberImporter(c, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return im
}

// sentBody is the decoded JSON body of a request (numbers as json.Number).
func sentBody(t *testing.T, req *HTTPRequest) map[string]any {
	t.Helper()
	var m map[string]any
	if err := NewResult(req.Body).Decode(&m); err != nil {
		t.Fatal(err)
	}
	return m
}

func operationOf(req *HTTPRequest) string {
	path, _, _ := strings.Cut(req.URL, "?")
	parts := strings.Split(strings.TrimSuffix(path, ".csv"), "/")
	return parts[len(parts)-2] + "." + parts[len(parts)-1]
}

func linesOf(t *testing.T, api *fakeAPI) [][]string {
	t.Helper()
	var out [][]string
	for i := range api.count() {
		out = append(out, strings.Split(sentBody(t, requestAt(api, i))["json_lines"].(string), "\n"))
	}
	return out
}

func lineCounts(t *testing.T, api *fakeAPI) []int {
	var out []int
	for _, lines := range linesOf(t, api) {
		out = append(out, len(lines))
	}
	return out
}

// seqOf gives the items, then err when it is not nil.
func seqOf(items []map[string]any, err error) func(func(map[string]any, error) bool) {
	return func(yield func(map[string]any, error) bool) {
		for _, item := range items {
			if !yield(item, nil) {
				return
			}
		}
		if err != nil {
			yield(nil, err)
		}
	}
}

// importClock is a clock that moves only when the client waits.
type importClock struct {
	now   time.Duration
	slept []time.Duration
}

func (c *importClock) read() time.Time { return time.Unix(0, 0).Add(c.now) }

func (c *importClock) sleep(ctx context.Context, d time.Duration) error {
	c.slept = append(c.slept, d)
	c.now += d
	return ctx.Err()
}

// clockedImporter is an importer whose client waits on the clock and whose time is the clock's.
func clockedImporter(t *testing.T) (*SubscriberImporter, *fakeAPI, *importClock) {
	t.Helper()
	clock := &importClock{}
	c, api := newTestClient(t, WithSleep(clock.sleep))
	im := newImporter(t, c)
	im.now = clock.read
	return im, api, clock
}

func importIDsOf(t *testing.T, api *fakeAPI) []string {
	var out []string
	for i := range api.count() {
		out = append(out, sentParams(requestAt(api, i))["import_id"])
	}
	return out
}

// -- importing subscribers -------------------------------------------------------------------------

func TestImportSendsTheRowsInChunksAndCollectsTheImportIDs(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `["i1"]`).reply(200, `["i2","i3"]`).reply(200, `"i4"`)

	ids, err := newImporter(t, c, ImportLinesPerCall(2)).Import(bg, 1000, importRows(5))

	if err != nil || !slices.Equal(ids, []string{"i1", "i2", "i3", "i4"}) {
		t.Fatal(ids, err)
	}
	for i := range api.count() {
		if op := operationOf(requestAt(api, i)); op != "import.jsonl" {
			t.Fatal(op)
		}
	}
	if n := lineCounts(t, api); !slices.Equal(n, []int{2, 2, 1}) {
		t.Fatal(n)
	}
}

func TestImportSendsAChunkAsJSONLinesWithTheSegments(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `["i1"]`)

	_, err := newImporter(t, c).Import(bg, 1000, []map[string]any{
		{"email": "a@newsman.dev", "firstname": "Ana", "city": `Cluj "Napoca"`},
		{"email": "b@newsman.dev", "lastname": "Șerban/Țiriac"},
	}, ImportSegments(7, "tag_vip"))
	if err != nil {
		t.Fatal(err)
	}

	got := sentBody(t, api.last())
	want := map[string]any{
		"list_id":  json.Number("1000"),
		"segments": []any{json.Number("7"), "tag_vip"},
		"json_lines": `{"email":"a@newsman.dev","firstname":"Ana","city":"Cluj \"Napoca\""}` + "\n" +
			`{"email":"b@newsman.dev","lastname":"Șerban/Țiriac"}`,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

func TestImportSendsNullSegmentsWhenThereAreNoneAndNoLineBreakAfterASingleRow(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `["i1"]`)

	if _, err := newImporter(t, c).Import(bg, 1000, importRows(1)); err != nil {
		t.Fatal(err)
	}

	sent := sentBody(t, api.last())
	if v, ok := sent["segments"]; !ok || v != nil {
		t.Fatal(sent)
	}
	// One line alone is a JSON text: NewsMAN would decode it into an object. Text protection
	// sends it encoded once more, so it arrives as the line it is.
	if sent["json_lines"] != `"{\"email\":\"s0@newsman.dev\"}"` {
		t.Fatal(sent["json_lines"])
	}
	var decoded string
	if json.Unmarshal([]byte(sent["json_lines"].(string)), &decoded) != nil || decoded != `{"email":"s0@newsman.dev"}` {
		t.Fatal(decoded)
	}
}

func TestImportSendsNullSegmentsForAnEmptyListOfSegments(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `["i1"]`)

	if _, err := newImporter(t, c).Import(bg, 1000, importRows(2), ImportSegments()); err != nil {
		t.Fatal(err)
	}

	if v, ok := sentBody(t, api.last())["segments"]; !ok || v != nil {
		t.Fatal(v)
	}
}

func TestImportSchedulesTheImportWhenADelayIsGiven(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `["i1"]`)

	if _, err := newImporter(t, c).Import(bg, 1000, importRows(1), ImportDelay(time.Hour)); err != nil {
		t.Fatal(err)
	}

	sent := sentBody(t, api.last())
	if operationOf(api.last()) != "import.schedulejsonl" || sent["delay"] != json.Number("3600") || sent["segments"] != nil {
		t.Fatal(api.last().URL, sent)
	}
}

func TestImportReadsRowsFromASequence(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `["i1"]`).reply(200, `["i2"]`)

	ids, err := newImporter(t, c, ImportLinesPerCall(2)).ImportSeq(bg, 1000, seqOf(importRows(3), nil))

	if err != nil || !slices.Equal(ids, []string{"i1", "i2"}) {
		t.Fatal(ids, err)
	}
	if n := lineCounts(t, api); !slices.Equal(n, []int{2, 1}) {
		t.Fatal(n)
	}
}

func TestImportRefusesABadRowAndSendsNothing(t *testing.T) {
	cases := []struct {
		name    string
		bad     map[string]any
		message string
	}{
		{"no email", map[string]any{"firstname": "Ana"}, "Subscriber 2 has no email."},
		{"an empty email", map[string]any{"email": "  "}, "Subscriber 2 has no email."},
		{"an email that is not text", map[string]any{"email": 7}, "Subscriber 2 has no email."},
		{"a row that is nil", nil, "Subscriber 2 has no email."},
		{"a value JSON cannot hold", map[string]any{"email": "a@newsman.dev", "n": make(chan int)}, "Subscriber 2 cannot be encoded as JSON: "},
		{"a number that is not one", map[string]any{"email": "a@newsman.dev", "n": math.NaN()}, "Subscriber 2 cannot be encoded as JSON: "},
		{"text that is not valid UTF-8", map[string]any{"email": "a@newsman.dev", "n": "\xed\xa0\x80"}, "Subscriber 2 cannot be encoded as JSON: "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, api := newTestClient(t)

			_, err := newImporter(t, c).Import(bg, 1000, []map[string]any{{"email": "ok@newsman.dev"}, tc.bad})

			var invalid *InvalidArgumentError
			if !errors.As(err, &invalid) || !strings.HasPrefix(invalid.Message, tc.message) {
				t.Fatal(err)
			}
			if api.count() != 0 {
				t.Fatal(api.count())
			}
		})
	}
}

func TestImportWritesARowTheWayTheClientWritesParameters(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `["i1"]`)

	_, err := newImporter(t, c).Import(bg, 1000, []map[string]any{
		{
			"email":     "a@newsman.dev",
			"firstname": Opt[string]{},
			"lastname":  nil,
			"born":      time.Date(1990, 5, 17, 0, 0, 0, 0, time.UTC),
			"spent":     json.Number("12.5"),
			"city":      Value("Cluj"),
		},
		{"email": "b@newsman.dev"},
	})
	if err != nil {
		t.Fatal(err)
	}

	want := []string{
		`{"email":"a@newsman.dev","lastname":null,"born":"1990-05-17 00:00:00","city":"Cluj","spent":12.5}`,
		`{"email":"b@newsman.dev"}`,
	}
	if got := linesOf(t, api)[0]; !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

func TestImportKeepsTheImportsAlreadyQueuedWhenALaterRowIsBad(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `["i1"]`)

	_, err := newImporter(t, c, ImportLinesPerCall(2)).Import(bg, 1000, append(importRows(3), map[string]any{"email": ""}))

	var interrupted *ImportInterruptedError
	if !errors.As(err, &interrupted) {
		t.Fatal(err)
	}
	if !slices.Equal(interrupted.ImportIDs, []string{"i1"}) || interrupted.SubscribersSent != 2 {
		t.Fatal(interrupted)
	}
	var invalid *InvalidArgumentError
	if !errors.As(errors.Unwrap(err), &invalid) {
		t.Fatal(errors.Unwrap(err))
	}
	if interrupted.Message != "The import stopped after 2 subscriber(s) were sent in 1 import(s): Subscriber 4 has no email." {
		t.Fatal(interrupted.Message)
	}
	if err.Error() != "newsman: "+interrupted.Message {
		t.Fatal(err.Error())
	}
}

func TestImportKeepsTheImportsAlreadyQueuedWhenALaterCallFails(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `["i1"]`).reply(400, `{"err":true,"code":15,"message":"Api usage limit exceeded. For method import.jsonl max 30 calls / hour are allowed."}`)

	_, err := newImporter(t, c, ImportLinesPerCall(2)).Import(bg, 1000, importRows(4))

	var interrupted *ImportInterruptedError
	if !errors.As(err, &interrupted) || !slices.Equal(interrupted.ImportIDs, []string{"i1"}) || interrupted.SubscribersSent != 2 {
		t.Fatal(err)
	}
	var apiErr *APIError
	if !errors.As(interrupted.Err, &apiErr) || !errors.Is(err, ErrRateLimit) {
		t.Fatal(interrupted.Err)
	}
}

func TestImportKeepsTheImportsAlreadyQueuedWhenTheSourceOfTheRowsFails(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `["i1"]`)
	gone := errors.New("the database went away")

	_, err := newImporter(t, c, ImportLinesPerCall(2)).ImportSeq(bg, 1000, seqOf(importRows(3), gone))

	var interrupted *ImportInterruptedError
	if !errors.As(err, &interrupted) || !slices.Equal(interrupted.ImportIDs, []string{"i1"}) {
		t.Fatal(err)
	}
	if !errors.Is(err, gone) || interrupted.Err.Error() != "the database went away" {
		t.Fatal(interrupted.Err)
	}
}

func TestImportReportsASourceThatFailsBeforeAnythingWasSentAsItIs(t *testing.T) {
	c, api := newTestClient(t)
	gone := errors.New("the database went away")

	_, err := newImporter(t, c).ImportSeq(bg, 1000, seqOf(importRows(1), gone))

	if err != gone || api.count() != 0 {
		t.Fatal(err, api.count())
	}
}

func TestImportReportsTheFirstCallThatFailsAsItIs(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(400, `{"err":true,"code":403,"message":"No headers provided"}`)

	_, err := newImporter(t, c).Import(bg, 1000, importRows(2))

	var apiErr *APIError
	var interrupted *ImportInterruptedError
	if !errors.As(err, &apiErr) || errors.As(err, &interrupted) {
		t.Fatal(err)
	}
}

func TestImportCountsTheBytesOfTheRequestBodyNotOfTheRawLines(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `["i"]`)
	// Each line is about 230 bytes raw and about 330 in the body, where its quotes are escaped.
	quotes := strings.Repeat(`"`, 100)
	var many []map[string]any
	for n := range 30 {
		many = append(many, map[string]any{"email": fmt.Sprintf("s%d@newsman.dev", n), "note": quotes})
	}

	ids, err := newImporter(t, c, ImportBytesPerCall(4096)).Import(bg, 1000, many)

	if err != nil || !slices.Equal(ids, []string{"i"}) || api.count() <= 1 {
		t.Fatal(ids, err, api.count())
	}
	total := 0
	for i := range api.count() {
		if n := len(requestAt(api, i).Body); n > 4096 {
			t.Fatal(n)
		}
	}
	for _, lines := range linesOf(t, api) {
		total += len(lines)
	}
	if total != 30 {
		t.Fatal(total)
	}
}

func TestImportCountsTheBytesOfTextOutsideASCII(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `["i"]`)
	// 200 characters, 400 bytes.
	var many []map[string]any
	for n := range 30 {
		many = append(many, map[string]any{"email": fmt.Sprintf("s%d@newsman.dev", n), "note": strings.Repeat("ș", 200)})
	}

	if _, err := newImporter(t, c, ImportBytesPerCall(4096)).Import(bg, 1000, many); err != nil {
		t.Fatal(err)
	}

	if api.count() <= 4 {
		t.Fatal(api.count())
	}
	for i := range api.count() {
		if n := len(requestAt(api, i).Body); n > 4096 {
			t.Fatal(n)
		}
	}
}

func TestImportSendsNothingForAnImportOfNothing(t *testing.T) {
	c, api := newTestClient(t)

	ids, err := newImporter(t, c).Import(bg, 1000, nil)

	if err != nil || ids == nil || len(ids) != 0 || api.count() != 0 {
		t.Fatal(ids, err, api.count())
	}
}

func TestImportRefusesSettingsOutsideWhatNewsmanAccepts(t *testing.T) {
	c, _ := newTestClient(t)
	for _, opt := range []ImporterOption{
		ImportLinesPerCall(0), ImportLinesPerCall(100_001), ImportBytesPerCall(100), ImportBytesPerCall(20_000_001),
	} {
		_, err := NewSubscriberImporter(c, opt)
		var invalid *InvalidArgumentError
		if !errors.As(err, &invalid) || !strings.Contains(invalid.Message, "per call must be between") {
			t.Fatal(err)
		}
	}
	if _, err := NewSubscriberImporter(nil); err == nil {
		t.Fatal("a nil client was taken")
	}
}

func TestImportAcceptsTheLargestSettingsNewsmanAccepts(t *testing.T) {
	if MaxImportLinesPerCall != 100_000 || MaxImportBytesPerCall != 20_000_000 {
		t.Fatal(MaxImportLinesPerCall, MaxImportBytesPerCall)
	}
	c, _ := newTestClient(t)
	newImporter(t, c, ImportLinesPerCall(100_000), ImportBytesPerCall(20_000_000))
	newImporter(t, c, ImportLinesPerCall(1), ImportBytesPerCall(1024))
}

func TestImportRefusesADelayThatIsNotAWholeNumberOfSeconds(t *testing.T) {
	for _, delay := range []time.Duration{-time.Second, 1500 * time.Millisecond} {
		c, api := newTestClient(t)

		_, err := newImporter(t, c).Import(bg, 1, importRows(1), ImportDelay(delay))

		var invalid *InvalidArgumentError
		if !errors.As(err, &invalid) || invalid.Message != "The delay must be a whole number of seconds, zero or more." || api.count() != 0 {
			t.Fatal(delay, err, api.count())
		}
	}
}

func TestImportRefusesSegmentsThatAreNotSegmentIDs(t *testing.T) {
	for _, segment := range []any{map[string]any{"tag_vip": 1}, []int{7}, nil, 1.5} {
		c, api := newTestClient(t)

		_, err := newImporter(t, c).Import(bg, 1, importRows(1), ImportSegments(segment))

		var invalid *InvalidArgumentError
		if !errors.As(err, &invalid) || !strings.Contains(invalid.Message, "must be a list of segment ids") || api.count() != 0 {
			t.Fatal(segment, err, api.count())
		}
	}
}

func TestImportRefusesSubscribersThatCannotBeReadOneByOne(t *testing.T) {
	c, _ := newTestClient(t)

	_, err := newImporter(t, c).ImportSeq(bg, 1, nil)

	var invalid *InvalidArgumentError
	if !errors.As(err, &invalid) || !strings.HasPrefix(invalid.Message, "The subscribers must be a list") {
		t.Fatal(err)
	}
}

// -- waiting for imports ---------------------------------------------------------------------------

func TestImportWaitReportsTheStatusOfEveryImport(t *testing.T) {
	im, api, clock := clockedImporter(t)
	api.reply(200, `{"status":"finished","data":{"added":2}}`).reply(200, `{"status":"error","data":{}}`)

	statuses, err := im.Wait(bg, []string{"i1", "i2", "i1"})

	if err != nil || len(statuses) != 2 {
		t.Fatal(statuses, err)
	}
	if s := statuses["i1"]; s.Status != ImportStateFinished || string(s.Data) != `{"added":2}` || string(s.Raw) != `{"status":"finished","data":{"added":2}}` {
		t.Fatal(s)
	}
	if s := statuses["i2"]; s.Status != ImportStateError || string(s.Data) != `{}` {
		t.Fatal(s)
	}
	if ImportsFinished(statuses) || !ImportsFinished(map[string]ImportStatus{"i1": {Status: "finished"}}) {
		t.Fatal("ImportsFinished")
	}
	if ids := importIDsOf(t, api); !slices.Equal(ids, []string{"i1", "i2"}) {
		t.Fatal(ids)
	}
	for i := range api.count() {
		if op := operationOf(requestAt(api, i)); op != "import.status" {
			t.Fatal(op)
		}
	}
	if len(clock.slept) != 0 {
		t.Fatal(clock.slept)
	}
}

func TestImportWaitWaitsBetweenRoundsAndAsksAgainOnlyForTheImportsNotDone(t *testing.T) {
	im, api, clock := clockedImporter(t)
	api.reply(200, `{"status":"running"}`).reply(200, `{"status":"finished"}`)
	api.reply(200, `{"status":"new"}`).reply(200, `{"status":"finished"}`)

	statuses, err := im.Wait(bg, []string{"i1", "i2"}, ImportWaitInterval(2*time.Second))

	if err != nil || !ImportsFinished(statuses) {
		t.Fatal(statuses, err)
	}
	if !slices.Equal(clock.slept, []time.Duration{2 * time.Second, 2 * time.Second}) {
		t.Fatal(clock.slept)
	}
	if ids := importIDsOf(t, api); !slices.Equal(ids, []string{"i1", "i2", "i1", "i1"}) {
		t.Fatal(ids)
	}
}

func TestImportWaitGivesUpAtTheTimeoutAndReportsTheLastStatus(t *testing.T) {
	im, api, clock := clockedImporter(t)
	api.reply(200, `{"status":"running"}`)

	statuses, err := im.Wait(bg, []string{"i1"}, ImportWaitTimeout(10*time.Second), ImportWaitInterval(4*time.Second))

	if err != nil || len(statuses) != 1 || statuses["i1"].Status != ImportStateRunning || ImportsFinished(statuses) {
		t.Fatal(statuses, err)
	}
	if !slices.Equal(clock.slept, []time.Duration{4 * time.Second, 4 * time.Second}) {
		t.Fatal(clock.slept)
	}
}

func TestImportWaitWaitsTenMinutesAtMostFiveSecondsApartWhenNothingIsSaid(t *testing.T) {
	im, api, clock := clockedImporter(t)
	api.reply(200, `{"status":"running"}`)

	if _, err := im.Wait(bg, []string{"i1"}); err != nil {
		t.Fatal(err)
	}

	if len(clock.slept) != 120 || api.count() != 121 {
		t.Fatal(len(clock.slept), api.count())
	}
	for _, d := range clock.slept {
		if d != 5*time.Second {
			t.Fatal(d)
		}
	}
}

func TestImportWaitTakesTheStatusFromAnAnswerThatIsOnlyAWord(t *testing.T) {
	im, api, _ := clockedImporter(t)
	api.reply(200, `"finished"`)

	statuses, err := im.Wait(bg, []string{"i1"})

	if err != nil || !reflect.DeepEqual(statuses, map[string]ImportStatus{"i1": {Status: ImportStateFinished}}) {
		t.Fatal(statuses, err)
	}
}

func TestImportWaitReportsAnAnswerThatSaysNothingAsAnImportNotDone(t *testing.T) {
	im, api, clock := clockedImporter(t)
	api.reply(200, `null`).reply(200, `12`)

	statuses, err := im.Wait(bg, []string{"i1"}, ImportWaitTimeout(3*time.Second), ImportWaitInterval(2*time.Second))

	if err != nil || !reflect.DeepEqual(statuses, map[string]ImportStatus{"i1": {}}) || ImportsFinished(statuses) {
		t.Fatal(statuses, err)
	}
	if !slices.Equal(clock.slept, []time.Duration{2 * time.Second}) {
		t.Fatal(clock.slept)
	}
}

func TestImportWaitWaitsBetweenTwoLooksAtAnImportWithTheClockOfTheMachine(t *testing.T) {
	clock := &importClock{}
	c, api := newTestClient(t, WithSleep(clock.sleep))
	api.reply(200, `{"status":"pending"}`).reply(200, `{"status":"finished"}`)

	statuses, err := newImporter(t, c).Wait(bg, []string{"i1"}, ImportWaitInterval(2*time.Second))

	if err != nil || statuses["i1"].Status != ImportStateFinished {
		t.Fatal(statuses, err)
	}
	if !slices.Equal(clock.slept, []time.Duration{2 * time.Second}) || api.count() != 2 {
		t.Fatal(clock.slept, api.count())
	}
}

func TestImportWaitStopsWaitingWhenAStatusCallFails(t *testing.T) {
	im, api, _ := clockedImporter(t)
	api.reply(200, `{"status":"finished"}`).reply(400, `{"err":true,"code":404,"message":"Import not found"}`)

	_, err := im.Wait(bg, []string{"i1", "i2"})

	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Operation != "import.status" {
		t.Fatal(err)
	}
}

func TestImportWaitThatIsCancelledStopsAsking(t *testing.T) {
	c, api := newTestClient(t, WithSleep(func(context.Context, time.Duration) error { return context.Canceled }))
	api.reply(200, `{"status":"running"}`)

	_, err := newImporter(t, c).Wait(bg, []string{"i1", "i2"})

	if !errors.Is(err, context.Canceled) || api.count() != 2 {
		t.Fatal(err, api.count())
	}
}

func TestImportWaitAsksNothingForNoImports(t *testing.T) {
	im, api, _ := clockedImporter(t)

	statuses, err := im.Wait(bg, nil)

	if err != nil || statuses == nil || len(statuses) != 0 || api.count() != 0 {
		t.Fatal(statuses, err, api.count())
	}
}

func TestImportWaitRefusesATimeAndAnIntervalThatCannotBe(t *testing.T) {
	im, api, _ := clockedImporter(t)
	for _, opt := range []WaitOption{ImportWaitTimeout(-time.Second), ImportWaitInterval(0)} {
		_, err := im.Wait(bg, []string{"i1"}, opt)
		var invalid *InvalidArgumentError
		if !errors.As(err, &invalid) {
			t.Fatal(err)
		}
	}
	if api.count() != 0 {
		t.Fatal(api.count())
	}
}
