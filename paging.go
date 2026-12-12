package newsman

// How each paged operation of the API pages, and the loop that walks its pages.
//
// NewsMAN pages in three ways: by page number (starting at 0 or at 1), by offset, and by a
// "before this time" cursor. The table below is kept by hand from the parameter descriptions of
// the spec and from what the real API was seen to do.

import (
	"bytes"
	"context"
	"encoding/json"
	"iter"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// PagingStyle is how an operation pages.
type PagingStyle string

// The values of PagingStyle.
const (
	PageNumber PagingStyle = "page"   // the position parameter is a page number
	PageOffset PagingStyle = "offset" // it is the number of items to skip
	PageBefore PagingStyle = "before" // it is the time of the oldest item already seen
)

// Paging describes how one operation pages.
type Paging struct {
	Style         PagingStyle
	PositionParam string
	SizeParam     string
	// First is the first position.
	First       int
	DefaultSize int
	MinSize     int
	MaxSize     int
	// ItemsKey is the key of the items in the answer, "" when the answer is the list itself.
	ItemsKey string
}

var pagedOperations = map[string]Paging{
	"coupons.getCouponCodes":         {PageNumber, "start", "limit", 1, 1000, 1, 20000, ""},
	"feeds.getFeedProducts":          {PageOffset, "start", "limit", 0, 1000, 1, 5000, ""},
	"list.getSubscribers":            {PageNumber, "start_page", "limit", 0, 1000, 1, 1000, ""},
	"list.subscribersHistory":        {PageBefore, "before_timestamp", "count", 0, 1000, 1, 5000, ""},
	"newsletter.all":                 {PageNumber, "start", "limit", 0, 100, 1, 1000, ""},
	"newsletter.subscribersHistory":  {PageBefore, "before_timestamp", "count", 0, 1000, 1, 5000, ""},
	"segment.getSubscribers":         {PageNumber, "start", "limit", 0, 1000, 1, 1000, ""},
	"sms.allCampaigns":               {PageNumber, "start", "limit", 0, 100, 1, 1000, ""},
	"sms.campaignSubscribersHistory": {PageBefore, "before_timestamp", "count", 0, 1000, 1, 5000, ""},
	"subscriber.search":              {PageNumber, "start", "limit", 0, 1000, 1, 1000, ""},
	// Seen on the real API: "count must be between 50 and 10000".
	"transactional.accountHistory": {PageBefore, "before_timestamp", "count", 0, 1000, 50, 10000, ""},
	"transactional.emailHistory":   {PageBefore, "before_timestamp", "count", 0, 1000, 50, 10000, ""},
	"whatsapp.listCatalogProducts": {PageOffset, "offset", "limit", 0, 50, 1, 1000, "records"},
}

// PagedOperations lists the ids of the paged operations, sorted.
func PagedOperations() []string {
	var out []string
	for _, id := range Operations() {
		if _, ok := pagedOperations[id]; ok {
			out = append(out, id)
		}
	}
	return out
}

// PagingInfo describes how an operation pages; false when it does not.
func PagingInfo(operation string) (Paging, bool) {
	p, ok := pagedOperations[operation]
	return p, ok
}

// PageOption changes how Paginate walks.
type PageOption func(*pageSettings)

type pageSettings struct{ size int }

// PageSize sets how many items each call asks for (between Paging.MinSize and MaxSize).
func PageSize(n int) PageOption { return func(s *pageSettings) { s.size = n } }

// Paginate walks every page of a paged operation (PagedOperations) and gives the items one by
// one. It stops at the first error, which it gives as the last pair.
//
//	for row, err := range client.Paginate(ctx, "subscriber.search", newsman.Params{
//		"list_id": 12345, "keywords": "", "status": "subscribed",
//	}) {
//		if err != nil {
//			return err
//		}
//		fmt.Println(row.Map()["email"])
//	}
//
// A position parameter given in params is where the walk starts. The histories
// (subscribersHistory, accountHistory, ...) are walked newest first with the way-around for the
// faults of their cursor seen on the real API.
func (c *Client) Paginate(ctx context.Context, operation string, params Params, opts ...PageOption) iter.Seq2[Result, error] {
	return func(yield func(Result, error) bool) {
		desc, ok := pagedOperations[operation]
		if !ok {
			yield(Result{}, invalidArgument("%s is not a paged operation. The paged operations are: %s.", operation, strings.Join(PagedOperations(), ", ")))
			return
		}
		s := pageSettings{size: desc.DefaultSize}
		for _, o := range opts {
			o(&s)
		}
		if s.size < desc.MinSize || s.size > desc.MaxSize {
			yield(Result{}, invalidArgument("The page size of %s must be between %d and %d.", operation, desc.MinSize, desc.MaxSize))
			return
		}
		p := make(Params, len(params)+2)
		for k, v := range params {
			p[k] = v
		}
		w := walker{c: c, ctx: ctx, op: operation, desc: desc, params: p, size: s.size, yield: yield}
		if desc.Style == PageBefore {
			w.walkBefore()
		} else {
			w.walk()
		}
	}
}

type walker struct {
	c      *Client
	ctx    context.Context
	op     string
	desc   Paging
	params Params
	size   int
	yield  func(Result, error) bool
	// stopped is true once the caller stopped the loop.
	stopped bool
}

func (w *walker) page() ([]json.RawMessage, bool) {
	sent := make(Params, len(w.params))
	for k, v := range w.params {
		sent[k] = v
	}
	r, err := w.c.call(w.ctx, w.op, sent)
	if err != nil {
		w.yield(Result{}, err)
		return nil, false
	}
	raw := r.raw
	if w.desc.ItemsKey != "" {
		var m map[string]json.RawMessage
		if json.Unmarshal(raw, &m) != nil {
			return nil, true
		}
		raw = m[w.desc.ItemsKey]
	}
	return toItems(raw), true
}

func (w *walker) emit(item json.RawMessage) bool {
	if !w.yield(Result{raw: item}, nil) {
		w.stopped = true
		return false
	}
	return true
}

func (w *walker) walk() {
	// A caller may start further on by passing the position parameter.
	var position any = w.desc.First
	if start, ok := w.params[w.desc.PositionParam]; ok && isNumeric(start) {
		position = toNumber(start)
	}
	w.params[w.desc.SizeParam] = w.size
	for {
		w.params[w.desc.PositionParam] = position
		items, ok := w.page()
		if !ok || len(items) == 0 {
			return
		}
		for _, item := range items {
			if !w.emit(item) {
				return
			}
		}
		if len(items) < w.size {
			return
		}
		step := 1
		if w.desc.Style == PageOffset {
			step = len(items)
		}
		position = int64(math.Trunc(numberValue(position))) + int64(step)
	}
}

type seenEntry struct {
	timestamp   float64
	fingerprint string
}

// walkBefore pages newest first with "give me what is before this timestamp".
//
// Several entries can carry the timestamp a page ends on (a campaign writes many in the same
// instant, and NewsMAN may compare with more digits than it returns). Asking for "before the
// last timestamp" would then skip the ones that did not fit the page. So the next page is asked
// from just after the last timestamp, and the entries already handed over are left out. Should
// NewsMAN include the timestamp itself in "before", the same page comes back; the walk notices
// and asks from the last timestamp from then on.
//
// The histories of a list, a newsletter and an SMS campaign carry a microtime (four decimals).
// On the real API such a cursor was seen to behave in its own way, and the walk follows what
// was seen: a page holds one entry less than the count asked for, so only a page two short ends
// the walk; a whole number other than 0 is answered with nothing; the decimals are read as a
// number of 1/10000 s, so "5.777" is taken as 5.0777 (a cursor whose fourth decimal is 0 cannot
// be said, and the walk never sends one); the cut is about 1/10000 s earlier than the cursor,
// so the walk asks from 0.0002 after the last entry.
func (w *walker) walkBefore() {
	pos := w.desc.PositionParam
	w.params[w.desc.SizeParam] = w.size
	if start, ok := w.params[pos]; ok && isNumeric(start) {
		w.params[pos] = toNumber(start)
	} else if isRequired(w.op, pos) {
		w.params[pos] = w.desc.First
	} else {
		// Optional: left out, NewsMAN starts from now. A zero might be read as a real moment.
		delete(w.params, pos)
	}

	var window []seenEntry
	inclusive, steppedPast, fractional := false, false, false
	index := 0
	var anchor *float64
	rung := 0
	count := w.size

	for {
		items, ok := w.page()
		if !ok || len(items) == 0 {
			return
		}
		// An entry newer than the cursor means the cursor was not honoured: going on would hand
		// the same entries over again, without end.
		cursor, hasCursor := w.params[pos]
		newest := timestampOf(items[0])
		if index > 0 && hasCursor && isNumeric(cursor) && numberValue(cursor) > 0 && isNumeric(newest) &&
			numberValue(newest) > numberValue(cursor)+0.00001 {
			return
		}

		seen := map[string]int{}
		for _, e := range window {
			seen[e.fingerprint]++
		}
		fresh := 0
		var last json.RawMessage
		for _, item := range items {
			last = item
			fp := fingerprint(item)
			if seen[fp] > 0 {
				seen[fp]--
				continue
			}
			ts := timestampOf(item)
			if isNumeric(ts) {
				window = append(window, seenEntry{numberValue(ts), fp})
				fractional = fractional || hasFraction(ts)
			}
			fresh++
			index++
			if !w.emit(item) {
				return
			}
		}
		// A full page can come one entry short (see above), so only a page two short is the end.
		if len(items) < count-1 {
			return
		}
		lastTS := timestampOf(last)
		if !isNumeric(lastTS) {
			return
		}
		value := numberValue(lastTS)
		if fractional || hasFraction(lastTS) {
			fractional = true
			switch {
			case anchor == nil || value != *anchor:
				// The walk moved on.
				v := value
				anchor = &v
				rung = 0
				count = w.size
			case count < w.desc.MaxSize:
				// The entries around one moment fill the page: ask for more of them at once.
				count = min(w.desc.MaxSize, count*2)
			default:
				// More of them than the largest page holds: go past, a step at a time.
				rung++
			}
			micro, ok := microCursor(value, rung)
			if !ok {
				return
			}
			w.params[pos] = micro
			w.params[w.desc.SizeParam] = count
			window = keepWindow(window, value-0.00025, value+0.00045)
			continue
		}
		// Whole seconds: "before" leaves out the entries of the second itself.
		whole := toNumber(lastTS)
		switch {
		case fresh > 0:
			steppedPast = false
			if inclusive {
				w.params[pos] = whole
			} else {
				w.params[pos] = addOne(whole, 1)
			}
		case !inclusive:
			// The page came back as it was: "before" includes the moment itself.
			inclusive = true
			w.params[pos] = whole
		case !steppedPast:
			// A page full of entries with one timestamp, all handed over: go past that moment.
			steppedPast = true
			w.params[pos] = addOne(whole, -1)
		default:
			return
		}
		window = keepWindow(window, value-0.00001, value+1.00001)
	}
}

func keepWindow(window []seenEntry, low, high float64) []seenEntry {
	out := window[:0:0]
	for _, e := range window {
		if low <= e.timestamp && e.timestamp <= high {
			out = append(out, e)
		}
	}
	return out
}

// microSteps: how far from the last entry a microtime cursor is put, tried in this order: the
// first is the normal one, each next one is used when a page brought nothing new.
var microSteps = []int64{2, 1, 0, -1}

// microCursor is the cursor for the entries around and before a microtime; false when every
// step was tried. A cursor whose fourth decimal is 0 is never given.
func microCursor(last float64, rung int) (float64, bool) {
	units := int64(math.Floor(last*1e4 + 0.5))
	used := -1
	for _, offset := range microSteps {
		candidates := []int64{units + offset}
		if offset == 2 {
			// The normal step moves one further when it would end in a zero.
			candidates = []int64{units + 2, units + 3}
		}
		found := false
		var cursor int64
		for _, c := range candidates {
			if c%10 != 0 {
				cursor, found = c, true
				break
			}
		}
		if !found {
			continue
		}
		used++
		if used == rung {
			return float64(cursor) / 1e4, true
		}
	}
	return 0, false
}

func isRequired(op, name string) bool {
	e := registry[op]
	if e == nil {
		return false
	}
	for i, p := range e.params {
		if p.name == name {
			return i < e.required
		}
	}
	return false
}

// toItems: a list as it is; an object keyed by anything, as the list of its values in their
// order; the rest, empty.
func toItems(raw []byte) []json.RawMessage {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil
	}
	switch raw[0] {
	case '[':
		var list []json.RawMessage
		if json.Unmarshal(raw, &list) != nil {
			return nil
		}
		return list
	case '{':
		dec := json.NewDecoder(bytes.NewReader(raw))
		if _, err := dec.Token(); err != nil {
			return nil
		}
		var out []json.RawMessage
		for dec.More() {
			if _, err := dec.Token(); err != nil {
				return nil
			}
			var v json.RawMessage
			if dec.Decode(&v) != nil {
				return nil
			}
			out = append(out, v)
		}
		return out
	}
	return nil
}

func timestampOf(item json.RawMessage) any {
	var m map[string]json.RawMessage
	if json.Unmarshal(item, &m) != nil {
		return nil
	}
	ts, ok := m["timestamp"]
	if !ok {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(ts))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return nil
	}
	return v
}

func fingerprint(item json.RawMessage) string {
	var b bytes.Buffer
	if json.Compact(&b, item) != nil {
		return string(item)
	}
	return b.String()
}

var numericText = regexp.MustCompile(`(?i)^\s*[+-]?([0-9]+\.?[0-9]*|\.[0-9]+)(e[+-]?[0-9]+)?\s*$`)

func isNumeric(v any) bool {
	switch x := v.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return true
	case float64:
		return !math.IsNaN(x) && !math.IsInf(x, 0)
	case float32:
		return !math.IsNaN(float64(x)) && !math.IsInf(float64(x), 0)
	case json.Number:
		return isNumeric(string(x))
	case string:
		if !numericText.MatchString(x) {
			return false
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return err == nil && !math.IsInf(f, 0)
	}
	return false
}

func numberValue(v any) float64 {
	switch x := v.(type) {
	case int:
		return float64(x)
	case int8:
		return float64(x)
	case int16:
		return float64(x)
	case int32:
		return float64(x)
	case int64:
		return float64(x)
	case uint:
		return float64(x)
	case uint8:
		return float64(x)
	case uint16:
		return float64(x)
	case uint32:
		return float64(x)
	case uint64:
		return float64(x)
	case float32:
		return float64(x)
	case float64:
		return x
	case json.Number:
		f, _ := strconv.ParseFloat(string(x), 64)
		return f
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f
	}
	return 0
}

// toNumber is the number of a numeric value; a whole one becomes an int64, so it is sent as
// "5", not "5.0".
func toNumber(v any) any {
	switch x := v.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return x
	}
	f := numberValue(v)
	if f == math.Trunc(f) && math.Abs(f) < 1<<53 {
		return int64(f)
	}
	return f
}

func addOne(v any, delta int64) any {
	switch x := v.(type) {
	case int64:
		return x + delta
	case int:
		return int64(x) + delta
	}
	return numberValue(v) + float64(delta)
}

// hasFraction is true for a timestamp written with decimals (a microtime).
func hasFraction(v any) bool {
	switch x := v.(type) {
	case float64:
		return x != math.Trunc(x)
	case json.Number:
		f, err := x.Float64()
		return err == nil && f != math.Trunc(f)
	case string:
		return strings.Contains(x, ".")
	}
	return false
}
