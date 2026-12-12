package newsman

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"math"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// -- helpers -------------------------------------------------------------------------------------

// sentParams are the parameters of a request as the server would read them: the query string of
// a GET, the JSON body of a POST, every value as text.
func sentParams(req *HTTPRequest) map[string]string {
	out := map[string]string{}
	if req.Body != nil {
		var m map[string]json.RawMessage
		if json.Unmarshal(req.Body, &m) == nil {
			for k, v := range m {
				var s string
				if json.Unmarshal(v, &s) == nil {
					out[k] = s
				} else {
					out[k] = string(v)
				}
			}
		}
		return out
	}
	_, query, _ := strings.Cut(req.URL, "?")
	values, _ := url.ParseQuery(query)
	for k, v := range values {
		out[k] = v[0]
	}
	return out
}

// sent is the given parameters of every request, as the server would read them; "<none>" when
// one was not sent.
func sent(api *fakeAPI, names ...string) [][]string {
	api.mu.Lock()
	defer api.mu.Unlock()
	var out [][]string
	for _, req := range api.requests {
		params := sentParams(req)
		row := make([]string, len(names))
		for i, name := range names {
			v, ok := params[name]
			if !ok {
				v = "<none>"
			}
			row[i] = v
		}
		out = append(out, row)
	}
	return out
}

func rows(values ...string) [][]string {
	out := make([][]string, len(values))
	for i, v := range values {
		out[i] = strings.Split(v, " ")
	}
	return out
}

func requestAt(api *fakeAPI, i int) *HTTPRequest {
	api.mu.Lock()
	defer api.mu.Unlock()
	return api.requests[i]
}

func queued(api *fakeAPI) int {
	api.mu.Lock()
	defer api.mu.Unlock()
	return len(api.replies)
}

// always answers every request for which nothing is queued with the JSON of handler's result.
func always(api *fakeAPI, handler func(query map[string]string) any) {
	api.mu.Lock()
	defer api.mu.Unlock()
	api.lastReply = func(req *HTTPRequest) (*HTTPResponse, error) {
		data, err := json.Marshal(handler(sentParams(req)))
		if err != nil {
			return nil, err
		}
		return jsonResponse(200, string(data)), nil
	}
}

// collect is every item of a walk as compact JSON, or the first limit of them (0: all).
func collect(seq iter.Seq2[Result, error], limit int) ([]string, error) {
	var out []string
	for r, err := range seq {
		if err != nil {
			return out, err
		}
		var b bytes.Buffer
		if json.Compact(&b, r.Raw()) != nil {
			b.Reset()
			b.Write(r.Raw())
		}
		out = append(out, b.String())
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func mustCollect(t *testing.T, seq iter.Seq2[Result, error]) []string {
	t.Helper()
	items, err := collect(seq, 0)
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func emailsOf(t *testing.T, items []string) []string {
	t.Helper()
	out := make([]string, len(items))
	for i, item := range items {
		var m struct{ Email string }
		if err := json.Unmarshal([]byte(item), &m); err != nil {
			t.Fatal(err)
		}
		out[i] = m.Email
	}
	return out
}

func distinct(values []string) int {
	set := map[string]bool{}
	for _, v := range values {
		set[v] = true
	}
	return len(set)
}

func roundHalfUp(v float64) float64 { return math.Floor(v + 0.5) }

// asJavaScriptWrites is the text of a number without what a float adds to a whole one.
func asJavaScriptWrites(number string) string {
	v, _ := strconv.ParseFloat(number, 64)
	if v == math.Trunc(v) {
		return strconv.FormatInt(int64(v), 10)
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

type storedEntry struct {
	stored float64
	entry  map[string]any
}

// historyServer stands in for a NewsMAN history operation that pages with "before_timestamp":
// it answers with the first "count" entries before the cursor.
type historyServer struct {
	queries []map[string]string
	entries []storedEntry
	// inclusive: "before" also returns the entries at the cursor itself.
	inclusive bool
	// ignoresCursor: a broken server, always the newest entries.
	ignoresCursor bool
}

// add adds an entry; shown is the timestamp it carries in the answer, stored (when given) the
// moment the server compares with, when it has more digits.
func (s *historyServer) add(name string, shown any, stored ...float64) {
	at := numberValue(shown)
	if len(stored) > 0 {
		at = stored[0]
	}
	s.entries = append(s.entries, storedEntry{at, map[string]any{"email": name, "timestamp": shown}})
	sort.SliceStable(s.entries, func(i, j int) bool { return s.entries[i].stored > s.entries[j].stored })
}

func (s *historyServer) handle(query map[string]string) any {
	s.queries = append(s.queries, query)
	count := 100
	if v, ok := query["count"]; ok {
		count, _ = strconv.Atoi(v)
	}
	before := 0.0
	if v, ok := query["before_timestamp"]; ok {
		before, _ = strconv.ParseFloat(v, 64)
	}
	page := []map[string]any{}
	for _, e := range s.entries {
		newer := e.stored >= before
		if s.inclusive {
			newer = e.stored > before
		}
		if newer && before > 0 && !s.ignoresCursor {
			continue
		}
		page = append(page, e.entry)
		if len(page) >= count {
			break
		}
	}
	return page
}

// listHistoryServer stands in for list.subscribersHistory as the real API answers: a page holds
// one entry less than the count asked for; a whole number other than 0 as cursor is answered
// with nothing; the decimals of the cursor are read as a number of 1/10000 s; the cut is
// 1/10000 s earlier than the cursor.
type listHistoryServer struct {
	queries []map[string]string
	entries []storedEntry
}

func (s *listHistoryServer) add(name string, stored float64) {
	shown := roundHalfUp(stored*1e4) / 1e4
	s.entries = append(s.entries, storedEntry{stored, map[string]any{"email": name, "timestamp": shown}})
	sort.SliceStable(s.entries, func(i, j int) bool { return s.entries[i].stored > s.entries[j].stored })
}

func (s *listHistoryServer) emails() []string {
	out := make([]string, len(s.entries))
	for i, e := range s.entries {
		out[i] = e.entry["email"].(string)
	}
	return out
}

func (s *listHistoryServer) handle(query map[string]string) any {
	s.queries = append(s.queries, query)
	count, _ := strconv.Atoi(query["count"])
	cursor, ok := query["before_timestamp"]
	if !ok {
		cursor = "0"
	}
	text := asJavaScriptWrites(cursor)
	seconds, decimals, _ := strings.Cut(text, ".")
	entries := s.entries
	if text != "0" {
		cut := math.Inf(-1)
		if decimals != "" {
			sec, _ := strconv.ParseFloat(seconds, 64)
			dec, _ := strconv.ParseFloat(decimals, 64)
			cut = sec + dec/1e4 - 0.0001
		}
		var kept []storedEntry
		for _, e := range entries {
			if e.stored < cut {
				kept = append(kept, e)
			}
		}
		entries = kept
	}
	page := []map[string]any{}
	for i, e := range entries {
		if i >= count-1 {
			break
		}
		page = append(page, e.entry)
	}
	return page
}

// timeoutRecorder is a fakeAPI that also keeps the timeout of the last call.
type timeoutRecorder struct {
	*fakeAPI
	timeout time.Duration
}

func (r *timeoutRecorder) Do(ctx context.Context, req *HTTPRequest, timeout time.Duration) (*HTTPResponse, error) {
	r.timeout = timeout
	return r.fakeAPI.Do(ctx, req, timeout)
}

// both runs a test against a server whose "before" means "older than" and one whose "before"
// includes the moment itself.
func both(t *testing.T, test func(t *testing.T, inclusive bool)) {
	t.Run("before means older than", func(t *testing.T) { test(t, false) })
	t.Run("before includes the moment itself", func(t *testing.T) { test(t, true) })
}

// -- paging by page number and by offset ---------------------------------------------------------

func TestPagingReadsEveryPageAndSendsTheStartAndTheSize(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[{"r":1},{"r":2}]`).reply(200, `[{"r":3},{"r":4}]`).reply(200, `[{"r":5}]`)

	got := mustCollect(t, c.Paginate(bg, "subscriber.search", Params{"list_id": 1, "keywords": "", "status": "subscribed"}, PageSize(2)))

	if !slices.Equal(got, []string{`{"r":1}`, `{"r":2}`, `{"r":3}`, `{"r":4}`, `{"r":5}`}) {
		t.Fatal(got)
	}
	if s := sent(api, "start", "limit"); !slices.EqualFunc(s, rows("0 2", "1 2", "2 2"), slices.Equal) {
		t.Fatal(s)
	}
	for _, row := range sent(api, "list_id", "keywords", "status") {
		if !slices.Equal(row, []string{"1", "", "subscribed"}) {
			t.Fatal(row)
		}
	}
}

func TestPagingSendsTheParametersInTheOrderOfTheOperation(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[{"r":1}]`)

	got := mustCollect(t, c.Paginate(bg, "subscriber.search", Params{"list_id": 1, "keywords": "", "status": "subscribed"}, PageSize(2)))

	if !slices.Equal(got, []string{`{"r":1}`}) {
		t.Fatal(got)
	}
	want := "https://api.newsman.app/v2/subscriber/search?list_id=1&keywords=&status=subscribed&since=null&start=0&limit=2"
	if u := requestAt(api, 0).URL; u != want {
		t.Fatal(u)
	}
}

func TestPagingLeavesTheParamsOfTheCallerAsTheyWere(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[{"r":1},{"r":2}]`).reply(200, `[]`)
	given := Params{"list_id": 1}

	mustCollect(t, c.Paginate(bg, "subscriber.search", given, PageSize(2)))

	if len(given) != 1 || given["list_id"] != 1 {
		t.Fatal(given)
	}
}

func TestPagingAsksForTheDefaultSizeOfTheOperation(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[]`).reply(200, `[]`).reply(200, `{}`)

	mustCollect(t, c.Paginate(bg, "subscriber.search", Params{"list_id": 1}))
	mustCollect(t, c.Paginate(bg, "newsletter.all", Params{"list_id": 1}))
	mustCollect(t, c.Paginate(bg, "whatsapp.listCatalogProducts", Params{"list_id": 1}))

	if s := sent(api, "limit"); !slices.EqualFunc(s, rows("1000", "100", "50"), slices.Equal) {
		t.Fatal(s)
	}
}

func TestPagingStopsOnAnEmptyPage(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[{"r":1},{"r":2}]`).reply(200, `[]`)

	got := mustCollect(t, c.Paginate(bg, "subscriber.search", Params{"list_id": 1}, PageSize(2)))

	if len(got) != 2 || api.count() != 2 {
		t.Fatal(got, api.count())
	}
}

func TestPagingStopsOnAPageThatIsNotFull(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[{"r":1},{"r":2}]`).reply(200, `[{"r":3}]`).reply(200, `[{"r":"never asked"}]`)

	got := mustCollect(t, c.Paginate(bg, "subscriber.search", Params{"list_id": 1}, PageSize(2)))

	if !slices.Equal(got, []string{`{"r":1}`, `{"r":2}`, `{"r":3}`}) || api.count() != 2 {
		t.Fatal(got, api.count())
	}
}

func TestPagingStartsAtPage1WhereTheAPICountsFrom1AndWhereTheCallerSays(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[]`).reply(200, `[]`)

	mustCollect(t, c.Paginate(bg, "coupons.getCouponCodes", Params{"list_id": 1, "coupon_id": "c"}))
	first := sentParams(api.last())["start"]
	mustCollect(t, c.Paginate(bg, "subscriber.search", Params{"list_id": 1, "start": 7}))

	if first != "1" || sentParams(api.last())["start"] != "7" {
		t.Fatal(first, sentParams(api.last()))
	}
}

func TestPagingGoesOnFromThePageTheCallerStartedAt(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[{"r":1},{"r":2}]`).reply(200, `[{"r":3}]`)

	mustCollect(t, c.Paginate(bg, "subscriber.search", Params{"list_id": 1, "start": 7}, PageSize(2)))

	if s := sent(api, "start"); !slices.EqualFunc(s, rows("7", "8"), slices.Equal) {
		t.Fatal(s)
	}
}

func TestPagingAdvancesAnOffsetByThePageSize(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[{"r":1},{"r":2}]`).reply(200, `[{"r":3}]`)

	mustCollect(t, c.Paginate(bg, "feeds.getFeedProducts", Params{"list_id": 1, "feed_id": 2}, PageSize(2)))

	if s := sent(api, "start"); !slices.EqualFunc(s, rows("0", "2"), slices.Equal) {
		t.Fatal(s)
	}
}

func TestPagingReadsTheItemsFromAKeyOfTheAnswer(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `{"records":[{"r":1},{"r":2}],"total":3}`).reply(200, `{"records":[{"r":3}]}`)

	got := mustCollect(t, c.Paginate(bg, "whatsapp.listCatalogProducts", Params{"list_id": 1}, PageSize(2)))

	if !slices.Equal(got, []string{`{"r":1}`, `{"r":2}`, `{"r":3}`}) {
		t.Fatal(got)
	}
	if v := sentParams(requestAt(api, 1))["offset"]; v != "2" {
		t.Fatal(v)
	}
}

func TestPagingReadsNothingFromAnAnswerWithoutTheKeyOfTheItems(t *testing.T) {
	for _, answer := range []string{`{"total":0}`, `{"records":null}`, `{"records":"x"}`, `[]`, `null`} {
		t.Run(answer, func(t *testing.T) {
			c, api := newTestClient(t)
			api.reply(200, answer)

			got := mustCollect(t, c.Paginate(bg, "whatsapp.listCatalogProducts", Params{"list_id": 1}))

			if len(got) != 0 || api.count() != 1 {
				t.Fatal(got, api.count())
			}
		})
	}
}

func TestPagingRefusesAnOperationThatIsNotPagedAndAPageSizeOutOfRangeBeforeAnyCall(t *testing.T) {
	c, api := newTestClient(t)
	cases := []struct {
		operation string
		params    Params
		opts      []PageOption
		message   string
	}{
		{"list.all", nil, nil, "list.all is not a paged operation. The"},
		{"subscriber.search", Params{}, []PageOption{PageSize(5000)}, "must be between 1 and 1000"},
		{"transactional.accountHistory", Params{"list_id": 1}, []PageOption{PageSize(49)}, "between 50 and 10000"},
	}
	for _, tc := range cases {
		_, err := collect(c.Paginate(bg, tc.operation, tc.params, tc.opts...), 0)
		var invalid *InvalidArgumentError
		if !errors.As(err, &invalid) || !strings.Contains(err.Error(), tc.message) {
			t.Fatal(tc.operation, err)
		}
	}
	if api.count() != 0 {
		t.Fatal(api.count())
	}
	if d, ok := PagingInfo("transactional.emailHistory"); !ok || d.MinSize != 50 {
		t.Fatal(d)
	}
	if d, ok := PagingInfo("subscriber.search"); !ok || d.MinSize != 1 {
		t.Fatal(d)
	}
}

func TestPagingRefusesThePageSize(t *testing.T) {
	for _, size := range []int{0, -1, 1001} {
		c, api := newTestClient(t)
		_, err := collect(c.Paginate(bg, "subscriber.search", Params{"list_id": 1}, PageSize(size)), 0)
		var invalid *InvalidArgumentError
		if !errors.As(err, &invalid) || !strings.HasPrefix(invalid.Message, "The page size of subscriber.search must be") {
			t.Fatal(size, err)
		}
		if api.count() != 0 {
			t.Fatal(api.count())
		}
	}
}

func TestPagingTakesTheSmallestAndTheLargestPageSize(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[]`).reply(200, `[]`)

	mustCollect(t, c.Paginate(bg, "subscriber.search", Params{"list_id": 1}, PageSize(1)))
	mustCollect(t, c.Paginate(bg, "subscriber.search", Params{"list_id": 1}, PageSize(1000)))

	if s := sent(api, "limit"); !slices.EqualFunc(s, rows("1", "1000"), slices.Equal) {
		t.Fatal(s)
	}
}

func TestPagingNamesThePagedOperationsInTheRefusal(t *testing.T) {
	c, _ := newTestClient(t)

	_, err := collect(c.Paginate(bg, "nope.nope", nil), 0)

	var invalid *InvalidArgumentError
	want := "nope.nope is not a paged operation. The paged operations are: " + strings.Join(PagedOperations(), ", ") + "."
	if !errors.As(err, &invalid) || invalid.Message != want {
		t.Fatal(err)
	}
}

func TestPagingSendsNothingUntilItIsIterated(t *testing.T) {
	c, api := newTestClient(t)

	c.Paginate(bg, "subscriber.search", Params{"list_id": 1})

	if api.count() != 0 {
		t.Fatal(api.count())
	}
}

func TestPagingFetchesAPageOnlyWhenItsItemsAreNeeded(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[{"r":1},{"r":2}]`).reply(200, `[{"r":3},{"r":4}]`)

	got, err := collect(c.Paginate(bg, "subscriber.search", Params{"list_id": 1}, PageSize(2)), 2)

	// The caller stopped after the first page: the second was never asked for.
	if err != nil || !slices.Equal(got, []string{`{"r":1}`, `{"r":2}`}) {
		t.Fatal(got, err)
	}
	if api.count() != 1 || queued(api) != 1 {
		t.Fatal(api.count(), queued(api))
	}
}

func TestPagingGivesTheFailureOfAPageAfterHandingOverThePagesBeforeIt(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[{"r":1},{"r":2}]`).reply(400, `{"err":true,"message":"Invalid API Key","code":403}`)

	got, err := collect(c.Paginate(bg, "subscriber.search", Params{"list_id": 1}, PageSize(2)), 0)

	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Operation != "subscriber.search" {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{`{"r":1}`, `{"r":2}`}) {
		t.Fatal(got)
	}
}

func TestPagingTriesAPageThatFailedAgainLikeAnyRead(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[{"r":1},{"r":2}]`).fail(broken).reply(200, `[{"r":3}]`)

	got := mustCollect(t, c.Paginate(bg, "subscriber.search", Params{"list_id": 1}, PageSize(2)))

	if !slices.Equal(got, []string{`{"r":1}`, `{"r":2}`, `{"r":3}`}) {
		t.Fatal(got)
	}
	if s := sent(api, "start"); !slices.EqualFunc(s, rows("0", "1", "1"), slices.Equal) {
		t.Fatal(s)
	}
}

func TestPagingWalksWithTheSettingsOfACopyMadeByWith(t *testing.T) {
	rec := &timeoutRecorder{fakeAPI: &fakeAPI{}}
	c, _ := newTestClient(t, WithTransport(rec))
	rec.reply(200, `[{"r":1}]`)
	copied, err := c.With(WithTimeout(120 * time.Second))
	if err != nil {
		t.Fatal(err)
	}

	mustCollect(t, copied.Paginate(bg, "subscriber.search", Params{"list_id": 1}))

	if rec.timeout != 120*time.Second {
		t.Fatal(rec.timeout)
	}
}

func TestPagingKnowsThePagedOperations(t *testing.T) {
	if _, ok := PagingInfo("subscriber.search"); !ok {
		t.Fatal("subscriber.search")
	}
	if _, ok := PagingInfo("list.all"); ok {
		t.Fatal("list.all")
	}
	ops := PagedOperations()
	if !slices.Contains(ops, "transactional.emailHistory") || len(ops) != 13 {
		t.Fatal(ops)
	}
	for _, op := range ops {
		if _, ok := PagingInfo(op); !ok {
			t.Fatal(op)
		}
	}
}

// -- paging by "before this time" ----------------------------------------------------------------

func TestPagingReadsEveryPageAskingFromALittleAfterTheLastTimestamp(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[{"timestamp":30.5},{"timestamp":20.25}]`)
	api.reply(200, `[{"timestamp":10.0}]`).reply(200, `[]`)

	got := mustCollect(t, c.Paginate(bg, "list.subscribersHistory", Params{"list_id": 1}, PageSize(2)))

	if len(got) != 3 {
		t.Fatal(got)
	}
	if v := sentParams(requestAt(api, 0))["before_timestamp"]; v != "0" {
		t.Fatal(v)
	}
	// Two steps of 1/10000 s after the last entry: one step gives that entry only some of the
	// time on the real API.
	if v := sentParams(requestAt(api, 1))["before_timestamp"]; v != "20.2502" {
		t.Fatal(v)
	}
	// A page one short of the size is a full page on the real API: the walk asks once more.
	if api.count() != 3 {
		t.Fatal(api.count())
	}
}

func TestPagingAsksForThePageSizeEachTimeWhileTheWalkMovesOn(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[{"timestamp":30.5},{"timestamp":20.25}]`)
	api.reply(200, `[{"timestamp":15.5},{"timestamp":10.75}]`).reply(200, `[]`)

	mustCollect(t, c.Paginate(bg, "list.subscribersHistory", Params{"list_id": 1}, PageSize(2)))

	if s := sent(api, "before_timestamp", "count"); !slices.EqualFunc(s, rows("0 2", "20.2502 2", "10.7502 2"), slices.Equal) {
		t.Fatal(s)
	}
}

func TestPagingKeepsAMicrotimeCursorAfterPagesThatEndOnAWholeSecond(t *testing.T) {
	// Once an entry had decimals the history is in microtime, where a whole-number cursor is
	// answered with nothing.
	c, api := newTestClient(t)
	api.reply(200, `[{"timestamp":30.5},{"timestamp":20}]`)
	api.reply(200, `[{"timestamp":15},{"timestamp":10}]`).reply(200, `[]`)

	mustCollect(t, c.Paginate(bg, "list.subscribersHistory", Params{"list_id": 1}, PageSize(2)))

	if s := sent(api, "before_timestamp"); !slices.EqualFunc(s, rows("0", "20.0002", "10.0002"), slices.Equal) {
		t.Fatal(s)
	}
}

func TestPagingReadsTheHistoryOfAListWholeAsTheRealAPIAnswersIt(t *testing.T) {
	cursor := regexp.MustCompile(`^\d+\.\d{3}[1-9]$`)
	for _, size := range []int{4, 7, 10, 50} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			server := &listHistoryServer{}
			// A steady run of moments, the same every time: some a few microseconds apart, some
			// a second apart, many whose fourth decimal is 0.
			seed := 7.0
			following := func() float64 {
				seed = math.Mod(seed*1103515245.0+12345.0, 2147483648.0)
				return seed / 2147483648.0
			}
			moment := 1796734200.0
			for n := range 160 {
				chance := following()
				switch {
				case chance < 0.3:
					moment -= 0.00003
				case chance < 0.6:
					moment -= 0.0001
				case chance < 0.8:
					moment -= 0.001
				default:
					moment -= following() * 2
				}
				at := moment
				if n%9 == 0 {
					at = roundHalfUp(moment*1e3) / 1e3
				}
				server.add(fmt.Sprintf("e%d", n), at)
			}
			c, api := newTestClient(t)
			always(api, server.handle)

			emails := emailsOf(t, mustCollect(t, c.Paginate(bg, "list.subscribersHistory", Params{"list_id": 1}, PageSize(size))))

			if !slices.Equal(emails, server.emails()) || len(emails) != 160 {
				t.Fatal(len(emails), emails)
			}
			for _, q := range server.queries[1:] {
				// Never a whole number, never a fourth decimal of 0.
				if !cursor.MatchString(q["before_timestamp"]) {
					t.Fatal(q["before_timestamp"])
				}
			}
		})
	}
}

func TestPagingStopsWhenAHistoryOfAListIsAnsweredWithTheSamePageAgainAndAgain(t *testing.T) {
	c, api := newTestClient(t)
	for range 8 {
		api.reply(200, `[{"timestamp":30.5001},{"timestamp":30.5001},{"timestamp":30.5001}]`)
	}

	got := mustCollect(t, c.Paginate(bg, "list.subscribersHistory", Params{"list_id": 1}, PageSize(4)))

	if len(got) != 3 {
		t.Fatal(got)
	}
	// Nothing new in the second page: the third asks for twice as many, and comes short.
	if s := sent(api, "before_timestamp", "count"); !slices.EqualFunc(s, rows("0 4", "30.5003 4", "30.5003 8"), slices.Equal) {
		t.Fatal(s)
	}
}

func TestPagingLeavesTheCursorOutOfTheFirstCallWhereItIsOptional(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[]`)

	mustCollect(t, c.Paginate(bg, "transactional.emailHistory", Params{"list_id": 1, "email": "a@x.ro"}, PageSize(50)))

	p := sentParams(requestAt(api, 0))
	if _, ok := p["before_timestamp"]; ok || p["count"] != "50" {
		t.Fatal(p)
	}
}

func TestPagingStartsWhereTheCallerSays(t *testing.T) {
	for _, start := range []any{1700000000, "1700000000", 1700000000.0} {
		c, api := newTestClient(t)
		api.reply(200, `[]`)

		mustCollect(t, c.Paginate(bg, "transactional.emailHistory", Params{"list_id": 1, "email": "a@x.ro", "before_timestamp": start}, PageSize(50)))

		if v := sentParams(requestAt(api, 0))["before_timestamp"]; v != "1700000000" {
			t.Fatalf("%#v: %s", start, v)
		}
	}
}

func TestPagingStartsFromNowWhenTheGivenCursorIsNotANumber(t *testing.T) {
	for _, start := range []any{nil, "", "soon", true, []any{1700000000}} {
		c, api := newTestClient(t)
		api.reply(200, `[]`).reply(200, `[]`)

		mustCollect(t, c.Paginate(bg, "transactional.emailHistory", Params{"list_id": 1, "email": "a@x.ro", "before_timestamp": start}))
		mustCollect(t, c.Paginate(bg, "list.subscribersHistory", Params{"list_id": 1, "before_timestamp": start}))

		// Optional for one operation, required for the other.
		if _, ok := sentParams(requestAt(api, 0))["before_timestamp"]; ok {
			t.Fatalf("%#v", start)
		}
		if v := sentParams(requestAt(api, 1))["before_timestamp"]; v != "0" {
			t.Fatalf("%#v: %s", start, v)
		}
	}
}

func TestPagingNeitherLosesNorRepeatsEntriesThatShareATimestamp(t *testing.T) {
	both(t, func(t *testing.T, inclusive bool) {
		// 120 entries, 40 in each of three seconds, read 50 at a time: every page ends inside a
		// second.
		server := &historyServer{inclusive: inclusive}
		for _, second := range []int{1700000003, 1700000002, 1700000001} {
			for n := range 40 {
				server.add(fmt.Sprintf("%d-%d", second, n), second)
			}
		}
		c, api := newTestClient(t)
		always(api, server.handle)

		emails := emailsOf(t, mustCollect(t, c.Paginate(bg, "list.subscribersHistory", Params{"list_id": 1}, PageSize(50))))

		if len(emails) != 120 || distinct(emails) != 120 || len(server.queries) > 6 {
			t.Fatal(len(emails), distinct(emails), len(server.queries))
		}
	})
}

func TestPagingReadsAllMicrotimeEntries(t *testing.T) {
	both(t, func(t *testing.T, inclusive bool) {
		server := &historyServer{inclusive: inclusive}
		for n := range 95 {
			// Two entries share every other timestamp.
			server.add(fmt.Sprintf("e%d", n), roundHalfUp((1563894796.9118-float64(n/2)*0.0003)*1e4)/1e4)
		}
		c, api := newTestClient(t)
		always(api, server.handle)

		emails := emailsOf(t, mustCollect(t, c.Paginate(bg, "list.subscribersHistory", Params{"list_id": 1}, PageSize(10))))

		if len(emails) != 95 || distinct(emails) != 95 {
			t.Fatal(len(emails), distinct(emails))
		}
	})
}

func TestPagingLosesNothingWhenTheServerComparesWithMoreDigitsThanItShows(t *testing.T) {
	server := &historyServer{}
	server.add("newest", 1563894797.5, 1563894797.5)
	server.add("a", 1563894796.9118, 1563894796.911849)
	server.add("b", 1563894796.9118, 1563894796.911841)
	server.add("oldest", 1563894790.25, 1563894790.25)
	c, api := newTestClient(t)
	always(api, server.handle)

	emails := emailsOf(t, mustCollect(t, c.Paginate(bg, "list.subscribersHistory", Params{"list_id": 1}, PageSize(2))))

	if !slices.Equal(emails, []string{"newest", "a", "b", "oldest"}) {
		t.Fatal(emails)
	}
}

func TestPagingHandsOverBothOfTwoEntriesAlikeInEveryField(t *testing.T) {
	both(t, func(t *testing.T, inclusive bool) {
		server := &historyServer{inclusive: inclusive}
		server.add("newest", 1700000003)
		server.add("twin", 1700000002)
		server.add("twin", 1700000002)
		server.add("oldest", 1700000001)
		c, api := newTestClient(t)
		always(api, server.handle)

		emails := emailsOf(t, mustCollect(t, c.Paginate(bg, "list.subscribersHistory", Params{"list_id": 1}, PageSize(2))))

		if !slices.Equal(emails, []string{"newest", "twin", "twin", "oldest"}) {
			t.Fatal(emails)
		}
	})
}

func TestPagingCannotLoopForEverOnAServerThatIgnoresTheCursor(t *testing.T) {
	server := &historyServer{ignoresCursor: true}
	for _, second := range []int{30, 20, 10} {
		server.add(fmt.Sprintf("e%d", second), second)
	}
	c, api := newTestClient(t)
	always(api, server.handle)

	got := mustCollect(t, c.Paginate(bg, "list.subscribersHistory", Params{"list_id": 1}, PageSize(2)))

	if len(got) != 2 || len(server.queries) > 3 {
		t.Fatal(got, len(server.queries))
	}
}

func TestPagingGoesOnToOlderEntriesPastMoreEntriesWithOneTimestampThanAPageHolds(t *testing.T) {
	both(t, func(t *testing.T, inclusive bool) {
		server := &historyServer{inclusive: inclusive}
		for n := range 5 {
			server.add(fmt.Sprintf("same%d", n), 1700000002)
		}
		server.add("older", 1700000001)
		c, api := newTestClient(t)
		always(api, server.handle)

		emails := emailsOf(t, mustCollect(t, c.Paginate(bg, "list.subscribersHistory", Params{"list_id": 1}, PageSize(2))))

		if !slices.Contains(emails, "older") || distinct(emails) != len(emails) || len(server.queries) > 6 {
			t.Fatal(emails, len(server.queries))
		}
	})
}

// samePage is a JSON list of n entries with one timestamp.
func samePage(timestamp string, n int) string {
	entry := `{"timestamp":` + timestamp + `}`
	return "[" + strings.TrimSuffix(strings.Repeat(entry+",", n), ",") + "]"
}

func TestPagingStepsPastAMomentThatHoldsMoreEntriesThanTheLargestPageAndThenStops(t *testing.T) {
	// 5000 is the largest page of this operation; the real API then answers 4999 entries.
	c, api := newTestClient(t)
	for range 8 {
		api.reply(200, samePage("30.5002", 4999))
	}

	got := mustCollect(t, c.Paginate(bg, "list.subscribersHistory", Params{"list_id": 1}, PageSize(5000)))

	if len(got) != 4999 {
		t.Fatal(len(got))
	}
	// The same page every time: two steps after the moment, one step, the moment, one before.
	if s := sent(api, "before_timestamp"); !slices.EqualFunc(s, rows("0", "30.5004", "30.5003", "30.5002", "30.5001"), slices.Equal) {
		t.Fatal(s)
	}
}

func TestPagingNeverStepsToACursorWhoseFourthDecimalIs0(t *testing.T) {
	c, api := newTestClient(t)
	for range 8 {
		api.reply(200, samePage("30.5009", 4999))
	}

	got := mustCollect(t, c.Paginate(bg, "list.subscribersHistory", Params{"list_id": 1}, PageSize(5000)))

	if len(got) != 4999 {
		t.Fatal(len(got))
	}
	// One step after the moment would be 30.5010, which NewsMAN reads as 30.0501: left out.
	if s := sent(api, "before_timestamp"); !slices.EqualFunc(s, rows("0", "30.5011", "30.5009", "30.5008"), slices.Equal) {
		t.Fatal(s)
	}
}

func TestPagingStopsWhenEveryStepAroundAMomentBroughtNothingNew(t *testing.T) {
	// A server that answers every cursor with the same page, an older entry first.
	page := `[{"timestamp":30.5001},` + strings.TrimPrefix(samePage("30.5002", 4998), "[")
	c, api := newTestClient(t)
	for range 8 {
		api.reply(200, page)
	}

	got := mustCollect(t, c.Paginate(bg, "list.subscribersHistory", Params{"list_id": 1}, PageSize(5000)))

	if len(got) != 4999 || api.count() != 5 || queued(api) != 3 {
		t.Fatal(len(got), api.count(), queued(api))
	}
}

func TestPagingStopsWhenAHistoryInWholeSecondsIsAnsweredWithTheSamePageAgainAndAgain(t *testing.T) {
	for _, tc := range []struct {
		second  string
		cursors [][]string
	}{
		{"30", rows("0", "31", "30", "29")},
		{"1", rows("0", "2", "1", "0")},
	} {
		c, api := newTestClient(t)
		for range 8 {
			api.reply(200, samePage(tc.second, 2))
		}

		got := mustCollect(t, c.Paginate(bg, "list.subscribersHistory", Params{"list_id": 1}, PageSize(2)))

		// After the second, the second itself, then the one before: nothing new, so it ends.
		if s := sent(api, "before_timestamp"); len(got) != 2 || !slices.EqualFunc(s, tc.cursors, slices.Equal) {
			t.Fatal(tc.second, len(got), s)
		}
	}
}

func TestPagingAsksWithACursorOfFourDecimalsWhateverTheArithmeticLeavesBehind(t *testing.T) {
	// 1563894796.9118 + 0.0001 is 1563894796.9118998 in floating point. Two steps after it is
	// ...9120, whose last decimal is 0 and would be read as ...0912: one more step.
	c, api := newTestClient(t)
	api.reply(200, `[{"timestamp":1563894797.5},{"timestamp":1563894796.9118}]`).reply(200, `[]`)
	mustCollect(t, c.Paginate(bg, "list.subscribersHistory", Params{"list_id": 1}, PageSize(2)))

	if v := sentParams(requestAt(api, 1))["before_timestamp"]; v != "1563894796.9121" {
		t.Fatal(v)
	}

	// A moment that fills pages: five entries of one timestamp, by pages of two.
	server := &historyServer{inclusive: true}
	for n := range 5 {
		server.add(fmt.Sprintf("same%d", n), 5.3333)
	}
	server.add("older", 5.1)
	c, api = newTestClient(t)
	always(api, server.handle)

	emails := emailsOf(t, mustCollect(t, c.Paginate(bg, "list.subscribersHistory", Params{"list_id": 1}, PageSize(2))))

	if !slices.Contains(emails, "older") {
		t.Fatal(emails)
	}
	// The five entries of one moment do not fit a page of two: the walk asks for four, then for
	// eight, from the same cursor.
	var queries [][]string
	for _, q := range server.queries {
		queries = append(queries, []string{q["before_timestamp"], q["count"]})
	}
	if !slices.EqualFunc(queries, rows("0 2", "5.3335 2", "5.3335 4", "5.3335 8"), slices.Equal) {
		t.Fatal(queries)
	}
}

func TestPagingReadsTheTransactionalHistoryWholeWhenAPageEndsBetweenTwoEntriesOfASecond(t *testing.T) {
	// As the real API answers: whole seconds, "before" leaves out the
	// second itself, no cursor in the first call.
	server := &historyServer{}
	for n := range 130 {
		// Entries 49 and 50, the last of the first page and the first of the second, share a
		// second.
		back := n
		if n == 50 {
			back = 49
		}
		server.add(fmt.Sprintf("e%d", n), 1787000000-back)
	}
	c, api := newTestClient(t)
	always(api, server.handle)

	emails := emailsOf(t, mustCollect(t, c.Paginate(bg, "transactional.accountHistory", Params{"list_id": 1}, PageSize(50))))

	if len(emails) != 130 || distinct(emails) != 130 {
		t.Fatal(len(emails), distinct(emails))
	}
	if _, ok := server.queries[0]["before_timestamp"]; ok {
		t.Fatal(server.queries[0])
	}
	if v := server.queries[1]["before_timestamp"]; v != "1786999952" {
		t.Fatal(v)
	}
}

func TestPagingReadsAHistoryWhoseTimestampsComeAsText(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[{"timestamp":"1700000003"},{"timestamp":"1700000002"}]`)
	api.reply(200, `[{"timestamp":"1700000001.5000"}]`).reply(200, `[]`)

	got := mustCollect(t, c.Paginate(bg, "list.subscribersHistory", Params{"list_id": 1}, PageSize(2)))

	if len(got) != 3 {
		t.Fatal(got)
	}
	if s := sent(api, "before_timestamp"); !slices.EqualFunc(s, rows("0", "1700000003", "1700000001.5002"), slices.Equal) {
		t.Fatal(s)
	}
}

func TestPagingStopsAfterAFullPageWhoseLastEntryHasNoUsableTimestamp(t *testing.T) {
	for _, timestamp := range []string{`null`, `"soon"`, `true`, `[1]`, `"1e400"`} {
		c, api := newTestClient(t)
		api.reply(200, `[{"email":"a","timestamp":30},{"email":"b","timestamp":`+timestamp+`}]`)
		api.reply(200, `[{"email":"never asked"}]`)

		got := mustCollect(t, c.Paginate(bg, "list.subscribersHistory", Params{"list_id": 1}, PageSize(2)))

		if e := emailsOf(t, got); !slices.Equal(e, []string{"a", "b"}) || api.count() != 1 {
			t.Fatal(timestamp, e, api.count())
		}
	}
}

func TestPagingHandsOverEntriesThatAreNotObjectsAndStops(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `["a",5]`)

	got := mustCollect(t, c.Paginate(bg, "list.subscribersHistory", Params{"list_id": 1}, PageSize(2)))

	if !slices.Equal(got, []string{`"a"`, `5`}) || api.count() != 1 {
		t.Fatal(got, api.count())
	}
}
