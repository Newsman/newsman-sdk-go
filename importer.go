package newsman

// Imports any number of subscribers into a list and follows the imports until they are done.
// NewsMAN accepts at most 100000 lines and 20 MB per call, and 30 import calls per hour.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The limits NewsMAN sets on one import call.
const (
	MaxImportLinesPerCall = 100_000
	MaxImportBytesPerCall = 20_000_000
)

// importBodyOverhead: bytes kept free in a call for what surrounds the lines in the request body
// (list, segments, delay).
const importBodyOverhead = 1024

// ImportState is the state of a background import.
type ImportState string

// The values of ImportState.
const (
	ImportStateNew      ImportState = "new"
	ImportStateRunning  ImportState = "running"
	ImportStateFinished ImportState = "finished"
	ImportStateError    ImportState = "error"
)

// ImportStatus is the state of a background import, as import.status returns it.
type ImportStatus struct {
	// Status is one of the ImportState values; "" when NewsMAN said nothing.
	Status ImportState
	// TotalRows is the number of rows of the import (NewsMAN sends it as a number or as text).
	TotalRows int64
	// Data holds the counters: new, updated, duplicate, invalid, optout, progress, error_b2b,
	// error_hardbounce, error_bad.
	Data json.RawMessage
	// Raw is the whole answer when it was an object, nil otherwise.
	Raw json.RawMessage
}

// UnmarshalJSON reads an answer of import.status: an object, or only the word of the state.
func (s *ImportStatus) UnmarshalJSON(data []byte) error {
	*s = ImportStatus{}
	data = bytes.TrimSpace(data)
	var word string
	if json.Unmarshal(data, &word) == nil {
		s.Status = ImportState(word)
		return nil
	}
	var m map[string]json.RawMessage
	if len(data) == 0 || data[0] != '{' || json.Unmarshal(data, &m) != nil {
		return nil // anything else says nothing
	}
	s.Raw = append(json.RawMessage(nil), data...)
	if v, ok := m["status"]; ok {
		var st string
		if json.Unmarshal(v, &st) == nil {
			s.Status = ImportState(st)
		}
	}
	if v, ok := m["total_rows"]; ok {
		s.TotalRows = lenientInt(v)
	}
	if v, ok := m["data"]; ok {
		s.Data = v
	}
	return nil
}

// lenientInt reads 123 and "123"; 0 for anything else.
func lenientInt(raw json.RawMessage) int64 {
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		if i, err := n.Int64(); err == nil {
			return i
		}
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if i, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
			return i
		}
	}
	return 0
}

// ImportsFinished is true when every status Wait returned says the import finished well (false
// when one failed or the time ran out).
func ImportsFinished(statuses map[string]ImportStatus) bool {
	for _, s := range statuses {
		if s.Status != ImportStateFinished {
			return false
		}
	}
	return true
}

// ImportInterruptedError means an import in several calls stopped part-way: the first calls
// went through and NewsMAN is importing their subscribers, then a row could not be sent, a call
// failed or the source of the rows failed. Follow ImportIDs as usual and send again only the
// subscribers after the first SubscribersSent. errors.Unwrap gives what stopped it.
type ImportInterruptedError struct {
	Message string
	// ImportIDs are the ids of the imports NewsMAN already queued.
	ImportIDs []string
	// SubscribersSent is how many subscribers, from the start of the input, were sent.
	SubscribersSent int
	// Err is what stopped the import (an *InvalidArgumentError for a bad row, the error of the
	// failed call, or the error of the source).
	Err error
}

func (e *ImportInterruptedError) Error() string { return "newsman: " + e.Message }
func (e *ImportInterruptedError) Unwrap() error { return e.Err }

func newImportInterruptedError(ids []string, sent int, cause error) *ImportInterruptedError {
	return &ImportInterruptedError{
		Message: fmt.Sprintf("The import stopped after %d subscriber(s) were sent in %d import(s): %s",
			sent, len(ids), strings.TrimPrefix(cause.Error(), "newsman: ")),
		ImportIDs:       slices.Clone(ids),
		SubscribersSent: sent,
		Err:             cause,
	}
}

// SubscriberImporter imports subscribers into a list in as few API calls as possible, and
// follows the imports. NewsMAN imports in the background: Import returns as soon as the
// subscribers are handed over, and Wait asks for the status of the imports until they are done.
//
//	importer, err := newsman.NewSubscriberImporter(client)
//	ids, err := importer.Import(ctx, 1000, []map[string]any{
//		{"email": "ana@example.org", "firstname": "Ana", "city": "Cluj"},
//	}, newsman.ImportSegments(7, "tag_vip"))
//	statuses, err := importer.Wait(ctx, ids)
//	if !newsman.ImportsFinished(statuses) { ... }
//
// It is safe for use by many goroutines at once.
type SubscriberImporter struct {
	c            *Client
	linesPerCall int
	bytesPerCall int
	now          func() time.Time
}

// ImporterOption changes a setting of NewSubscriberImporter.
type ImporterOption func(*SubscriberImporter) error

// ImportLinesPerCall sets the most subscribers sent in one API call (default 50000; NewsMAN
// accepts 100000).
func ImportLinesPerCall(n int) ImporterOption {
	return func(im *SubscriberImporter) error {
		if n < 1 || n > MaxImportLinesPerCall {
			return invalidArgument("Lines per call must be between 1 and %d.", MaxImportLinesPerCall)
		}
		im.linesPerCall = n
		return nil
	}
}

// ImportBytesPerCall sets the most bytes of one API call, counted as the request body is sent
// (default 15 MB; NewsMAN accepts 20 MB).
func ImportBytesPerCall(n int) ImporterOption {
	return func(im *SubscriberImporter) error {
		if n < 1024 || n > MaxImportBytesPerCall {
			return invalidArgument("Bytes per call must be between 1024 and %d.", MaxImportBytesPerCall)
		}
		im.bytesPerCall = n
		return nil
	}
}

// NewSubscriberImporter makes an importer that calls NewsMAN with client. Give
// client.With(newsman.WithTimeout(2*time.Minute)) to let its calls take longer than the other
// calls of the client. It returns an *InvalidArgumentError when client is nil or a limit is
// outside what NewsMAN accepts.
func NewSubscriberImporter(client *Client, opts ...ImporterOption) (*SubscriberImporter, error) {
	if client == nil {
		return nil, invalidArgument("SubscriberImporter takes a client; it is nil.")
	}
	im := &SubscriberImporter{c: client, linesPerCall: 50_000, bytesPerCall: 15_000_000, now: time.Now}
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		if err := opt(im); err != nil {
			return nil, err
		}
	}
	return im, nil
}

// ImportOption changes one Import call.
type ImportOption func(*importSettings) error

type importSettings struct {
	segments []any
	delay    int64
}

// ImportSegments adds the subscribers to these segments: segment ids (numbers or text), or tags
// with the "tag_" prefix, for example "tag_vip".
func ImportSegments(segments ...any) ImportOption {
	return func(s *importSettings) error {
		for _, seg := range segments {
			switch reflect.ValueOf(seg).Kind() {
			case reflect.String, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
				reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			default:
				return invalidArgument(`The segments must be a list of segment ids, for example [7, "tag_vip"].`)
			}
		}
		s.segments = segments
		return nil
	}
}

// ImportDelay starts the imports after this long (whole seconds; 0 for now).
func ImportDelay(d time.Duration) ImportOption {
	return func(s *importSettings) error {
		if d < 0 || d%time.Second != 0 {
			return invalidArgument("The delay must be a whole number of seconds, zero or more.")
		}
		s.delay = int64(d / time.Second)
		return nil
	}
}

// Import sends the subscribers to NewsMAN, which imports them in the background, and returns
// the ids of the imports NewsMAN queued (for Wait or client.Import.Status).
//
// Each subscriber is a map with an "email"; any key that is not a standard field (firstname,
// lastname, ip) is saved as a property of the subscriber. An Opt value that is not set is left
// out. The subscribers are sent in several calls when they do not fit in one.
//
// It returns an *InvalidArgumentError when a subscriber has no email or cannot be encoded and
// nothing was sent yet, the error of the first call when it fails, and an
// *ImportInterruptedError when anything fails after earlier calls went through.
func (im *SubscriberImporter) Import(ctx context.Context, listID any, subscribers []map[string]any, opts ...ImportOption) ([]string, error) {
	return im.ImportSeq(ctx, listID, func(yield func(map[string]any, error) bool) {
		for _, s := range subscribers {
			if !yield(s, nil) {
				return
			}
		}
	}, opts...)
}

// ImportSeq is Import for subscribers read one at a time, from a database cursor or a file of
// any length. A non-nil error from the sequence stops the import: it is returned as it is when
// nothing was sent yet, inside an *ImportInterruptedError otherwise.
//
//	rows := func(yield func(map[string]any, error) bool) {
//		for cursor.Next() {
//			var email string
//			err := cursor.Scan(&email)
//			if !yield(map[string]any{"email": email}, err) {
//				return
//			}
//		}
//	}
//	ids, err := importer.ImportSeq(ctx, 1000, rows)
func (im *SubscriberImporter) ImportSeq(ctx context.Context, listID any, subscribers iter.Seq2[map[string]any, error], opts ...ImportOption) ([]string, error) {
	if subscribers == nil {
		return nil, invalidArgument("The subscribers must be a list or a sequence of subscribers; it is nil.")
	}
	var s importSettings
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		if err := opt(&s); err != nil {
			return nil, err
		}
	}
	var segments any // nil: sent as null
	if len(s.segments) > 0 {
		segments = s.segments
	}

	importIDs := []string{}
	var lines []string
	size := importBodyOverhead
	row, sent := 0, 0

	fail := func(err error) ([]string, error) {
		// Whatever stopped it, the imports already queued must not be lost with it.
		if sent == 0 {
			return nil, err
		}
		return nil, newImportInterruptedError(importIDs, sent, err)
	}

	for subscriber, err := range subscribers {
		if err != nil {
			return fail(err)
		}
		row++
		line, length, err := encodeImportLine(subscriber, row)
		if err != nil {
			return fail(err)
		}
		if len(lines) > 0 && (len(lines) >= im.linesPerCall || size+length > im.bytesPerCall) {
			if err := im.queue(ctx, listID, segments, s.delay, lines, &importIDs); err != nil {
				return fail(err)
			}
			sent += len(lines)
			lines = nil
			size = importBodyOverhead
		}
		lines = append(lines, line)
		size += length
	}
	if len(lines) > 0 {
		if err := im.queue(ctx, listID, segments, s.delay, lines, &importIDs); err != nil {
			return fail(err)
		}
	}
	return importIDs, nil
}

// queue is one import call; the ids NewsMAN answers with are added to ids.
func (im *SubscriberImporter) queue(ctx context.Context, listID, segments any, delay int64, lines []string, ids *[]string) error {
	params := Params{"list_id": listID, "segments": segments, "json_lines": strings.Join(lines, "\n")}
	operation := "import.jsonl"
	if delay > 0 {
		operation = "import.schedulejsonl"
		params["delay"] = delay
	}
	result, err := im.c.call(ctx, operation, params)
	if err != nil {
		return err
	}
	answer := result.Value()
	list, ok := answer.([]any)
	if !ok {
		list = []any{answer}
	}
	for _, v := range list {
		if id, ok := v.(string); ok && id != "" && !slices.Contains(*ids, id) {
			*ids = append(*ids, id)
		}
	}
	return nil
}

// importFieldOrder: the standard fields are written first, in this order, then the other keys
// sorted.
var importFieldOrder = []string{"email", "firstname", "lastname", "ip"}

// encodeImportLine is the JSON line of one subscriber, and the bytes it takes in the request
// body: the lines travel inside one JSON text, where every quote and backslash of a line is
// escaped, and so is the line break after it.
func encodeImportLine(subscriber map[string]any, row int) (string, int, error) {
	email, ok := subscriber["email"].(string)
	if !ok || strings.TrimSpace(email) == "" {
		return "", 0, invalidArgument("Subscriber %d has no email.", row)
	}
	// Opt values: the ones that are not set are left out.
	fields := make(Params, len(subscriber))
	for k, v := range subscriber {
		if o, ok := v.(interface{ addTo(Params, string) }); ok {
			o.addTo(fields, k)
			continue
		}
		fields[k] = v
	}
	ordered := make([]namedParam, 0, len(fields))
	for _, name := range importFieldOrder {
		if v, ok := fields[name]; ok {
			ordered = append(ordered, namedParam{name, v})
		}
	}
	var rest []string
	for name := range fields {
		if !slices.Contains(importFieldOrder, name) {
			rest = append(rest, name)
		}
	}
	slices.Sort(rest)
	for _, name := range rest {
		ordered = append(ordered, namedParam{name, fields[name]})
	}
	data, err := toJSONObject(ordered)
	if err != nil {
		return "", 0, invalidArgument("Subscriber %d cannot be encoded as JSON: %s", row, reasonOf(err))
	}
	line := string(data)
	quoted, err := toJSON(line)
	if err != nil {
		return "", 0, invalidArgument("Subscriber %d cannot be encoded as JSON: %s", row, reasonOf(err))
	}
	// The line between its quotes, plus the two bytes of the escaped line break.
	return line, len(quoted) - 2 + 2, nil
}

// reasonOf is the message of an error without the "newsman: " prefix.
func reasonOf(err error) string {
	var ia *InvalidArgumentError
	if errors.As(err, &ia) {
		return ia.Message
	}
	return err.Error()
}

// WaitOption changes how Wait follows the imports.
type WaitOption func(*waitSettings) error

type waitSettings struct {
	timeout  time.Duration
	interval time.Duration
}

// ImportWaitTimeout sets how long Wait waits at most (default 10 minutes).
func ImportWaitTimeout(d time.Duration) WaitOption {
	return func(s *waitSettings) error {
		if d < 0 {
			return invalidArgument("The wait timeout cannot be negative.")
		}
		s.timeout = d
		return nil
	}
}

// ImportWaitInterval sets the wait between two rounds of status calls (default 5 seconds).
func ImportWaitInterval(d time.Duration) WaitOption {
	return func(s *waitSettings) error {
		if d <= 0 {
			return invalidArgument("The wait interval must be greater than zero.")
		}
		s.interval = d
		return nil
	}
}

// Wait asks for the status of the imports until all are finished or failed, or the time is up,
// and returns import id => the last status NewsMAN reported. Check the Status of each (or use
// ImportsFinished) when the time may have run out. It returns the error of a status call that
// fails, and the error of ctx when it ends.
//
//	statuses, err := importer.Wait(ctx, ids, newsman.ImportWaitTimeout(30*time.Minute))
func (im *SubscriberImporter) Wait(ctx context.Context, importIDs []string, opts ...WaitOption) (map[string]ImportStatus, error) {
	s := waitSettings{timeout: 10 * time.Minute, interval: 5 * time.Second}
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		if err := opt(&s); err != nil {
			return nil, err
		}
	}
	statuses := map[string]ImportStatus{}
	var pending []string
	for _, id := range importIDs {
		if !slices.Contains(pending, id) {
			pending = append(pending, id)
		}
	}
	deadline := im.now().Add(s.timeout)

	for {
		var still []string
		for _, id := range pending {
			result, err := im.c.call(ctx, "import.status", Params{"import_id": id})
			if err != nil {
				return nil, err
			}
			var status ImportStatus
			_ = status.UnmarshalJSON(result.raw)
			statuses[id] = status
			if status.Status != ImportStateFinished && status.Status != ImportStateError {
				still = append(still, id)
			}
		}
		pending = still
		if len(pending) == 0 || im.now().Add(s.interval).After(deadline) {
			return statuses, nil
		}
		if err := im.c.cfg.sleep(ctx, s.interval); err != nil {
			return nil, err
		}
	}
}
