package agent_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	newsman "github.com/Newsman/newsman-sdk-go"
	"github.com/Newsman/newsman-sdk-go/agent"
	"github.com/Newsman/newsman-sdk-go/internal/fakeapi"
)

var readTools = []string{"newsman_list_operations", "newsman_describe_operation", "newsman_read"}

// deleteArgs are the arguments of a delete, with more arguments added.
func deleteArgs(more ...any) map[string]any {
	args := map[string]any{"operation": "segment.delete", "params": map[string]any{"segment_id": 9}}
	for i := 0; i+1 < len(more); i += 2 {
		args[more[i].(string)] = more[i+1]
	}
	return args
}

func toolsOf(t *testing.T, api *fakeapi.API, opts ...agent.Option) *agent.Tools {
	t.Helper()
	tools, err := agent.New(api.Client(t), opts...)
	if err != nil {
		t.Fatal(err)
	}
	return tools
}

// call is the answer of one tool call; the test fails on an error.
func call(t *testing.T, tools *agent.Tools, name string, args any) any {
	t.Helper()
	answer, err := tools.Call(context.Background(), name, args)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return answer
}

// refused is the message of the *ToolError one tool call returns.
func refused(t *testing.T, tools *agent.Tools, name string, args any) string {
	t.Helper()
	answer, err := tools.Call(context.Background(), name, args)
	var te *agent.ToolError
	if !errors.As(err, &te) {
		t.Fatalf("%s: answer %v, error %v; want a *ToolError", name, answer, err)
	}
	return te.Message
}

// decoded is a value as JSON decoded again: numbers as float64.
func decoded(t *testing.T, v any) any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// sameJSON fails the test when got, written as JSON, is not the JSON want.
func sameJSON(t *testing.T, got any, want string) {
	t.Helper()
	var w any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("bad want: %v", err)
	}
	if g := decoded(t, got); !reflect.DeepEqual(g, w) {
		data, _ := json.Marshal(got)
		t.Fatalf("got  %s\nwant %s", data, want)
	}
}

// keys are the keys of a JSON object, in order.
func keys(t *testing.T, raw []byte) []string {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		t.Fatal(err)
	}
	var out []string
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, tok.(string))
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func field(t *testing.T, raw []byte, path ...string) json.RawMessage {
	t.Helper()
	for _, name := range path {
		var m map[string]json.RawMessage
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		raw = m[name]
	}
	return raw
}

func asMap(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := decoded(t, v).(map[string]any)
	if !ok {
		t.Fatalf("%v is not an object", v)
	}
	return m
}

func param(r fakeapi.Request, name string) string { return fmt.Sprint(r.Params[name]) }

// -- what the model is given ----------------------------------------------------------------------

func TestDefinesThreeToolsWhenReadOnlyAndFourWhenItMayWrite(t *testing.T) {
	readOnly := toolsOf(t, fakeapi.New()).Definitions()
	writing := toolsOf(t, fakeapi.New(), agent.AllowWrites()).Definitions()

	var names []string
	for _, d := range readOnly {
		names = append(names, d.Name)
	}
	if !reflect.DeepEqual(names, readTools) {
		t.Fatalf("read-only tools = %v", names)
	}
	names = nil
	for _, d := range writing {
		names = append(names, d.Name)
		data, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		if got := keys(t, data); !reflect.DeepEqual(got, []string{"name", "description", "input_schema"}) {
			t.Errorf("keys = %v", got)
		}
		if len(d.Description) <= 40 {
			t.Errorf("%s: description %q", d.Name, d.Description)
		}
		if string(field(t, d.InputSchema, "type")) != `"object"` || string(field(t, d.InputSchema, "additionalProperties")) != "false" {
			t.Errorf("%s: schema %s", d.Name, d.InputSchema)
		}
	}
	if !reflect.DeepEqual(names, append(append([]string{}, readTools...), "newsman_write")) {
		t.Fatalf("writing tools = %v", names)
	}
}

func TestTheDefinitionsSayWhatEachToolTakes(t *testing.T) {
	defs := toolsOf(t, fakeapi.New(), agent.AllowWrites()).Definitions()
	listing, describing, reading, writing := defs[0], defs[1], defs[2], defs[3]

	if !strings.Contains(listing.Description, "Namespaces: ") || !strings.Contains(listing.Description, ", subscriber, ") {
		t.Errorf("list description = %q", listing.Description)
	}
	if got := keys(t, field(t, listing.InputSchema, "properties")); !reflect.DeepEqual(got, []string{"namespace", "search", "effect"}) {
		t.Errorf("list properties = %v", got)
	}
	sameJSON(t, field(t, listing.InputSchema, "properties", "effect", "enum"), `["read","write","send","delete"]`)
	if field(t, listing.InputSchema, "required") != nil {
		t.Errorf("the list tool requires something")
	}
	if got := keys(t, field(t, describing.InputSchema, "properties")); !reflect.DeepEqual(got, []string{"operation"}) {
		t.Errorf("describe properties = %v", got)
	}
	sameJSON(t, field(t, describing.InputSchema, "required"), `["operation"]`)
	if got := keys(t, field(t, reading.InputSchema, "properties")); !reflect.DeepEqual(got, []string{"operation", "params", "all", "max_items"}) {
		t.Errorf("read properties = %v", got)
	}
	sameJSON(t, field(t, reading.InputSchema, "properties", "max_items"),
		`{"type":"integer","minimum":1,"maximum":1000,"description":"The most items of a list to return. Default 100."}`)
	if string(field(t, reading.InputSchema, "properties", "params", "additionalProperties")) != "true" {
		t.Errorf("params do not take any name")
	}
	if !strings.Contains(reading.Description, "about 60,000 characters") {
		t.Errorf("read description = %q", reading.Description)
	}
	if got := keys(t, field(t, writing.InputSchema, "properties")); !reflect.DeepEqual(got, []string{"operation", "params", "confirm", "dry_run"}) {
		t.Errorf("write properties = %v", got)
	}
	sameJSON(t, field(t, writing.InputSchema, "required"), `["operation"]`)
}

func TestAChangeToADefinitionDoesNotReachTheNextOnes(t *testing.T) {
	tools := toolsOf(t, fakeapi.New(), agent.AllowWrites())
	first := tools.Definitions()
	original := string(first[2].InputSchema)
	copy(first[2].InputSchema, []byte(`{"changed"`))
	first[2].Description = "changed"

	again := tools.Definitions()

	if string(again[2].InputSchema) != original || again[2].Description == "changed" {
		t.Fatal("a change to the definitions reached the next ones")
	}
	if string(first[3].InputSchema) == string(first[2].InputSchema) {
		t.Fatal("two tools share a schema")
	}
}

func TestTheInstructionsSayHowToWorkAndWhatIsAllowed(t *testing.T) {
	readOnly := toolsOf(t, fakeapi.New()).Instructions()
	writing := toolsOf(t, fakeapi.New(), agent.AllowWrites()).Instructions()
	narrowed := toolsOf(t, fakeapi.New(), agent.Allow("subscriber.*")).Instructions()

	checks := []struct {
		ok   bool
		what string
	}{
		{strings.HasPrefix(readOnly, "NewsMAN is an email, SMS and WhatsApp marketing service."), "start"},
		{strings.Contains(readOnly, `get the lists with newsman_read {"operation": "list.all"}.`), "list.all"},
		{strings.HasSuffix(readOnly, " This server is read-only: operations that change something are not available."), "read-only end"},
		{!strings.Contains(readOnly, "newsman_write"), "no write tool"},
		{!strings.Contains(readOnly, "offers only a part of the API"), "not narrowed"},
		{strings.Contains(writing, `they need "confirm": true`), "confirm"},
		{strings.HasSuffix(writing, ` Use "dry_run": true to see a request without sending it.`), "dry run"},
		{strings.Contains(narrowed, "ask the user for it."), "ask the user"},
		{strings.Contains(narrowed, " This server offers only a part of the API: newsman_list_operations shows which operations."), "narrowed"},
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("instructions: %s", c.what)
		}
	}
}

// -- the two tools that make no call --------------------------------------------------------------

func TestListsTheOperationsByNamespaceEffectAndSearchText(t *testing.T) {
	api := fakeapi.New()
	tools := toolsOf(t, api)

	everything, err1 := tools.ListOperations(agent.ListFilter{})
	segments, err2 := tools.ListOperations(agent.ListFilter{Namespace: "segment"})
	smsSends, err3 := tools.ListOperations(agent.ListFilter{Effect: newsman.RiskSend, Search: "SMS"})
	if err := errors.Join(err1, err2, err3); err != nil {
		t.Fatal(err)
	}

	if everything.Count != len(everything.Operations) || everything.Count <= 200 {
		t.Errorf("count %d of %d", everything.Count, len(everything.Operations))
	}
	want := agent.ListedOperation{Operation: "segment.delete", Effect: "delete", Summary: "Removes a segment from the database"}
	found := false
	for _, entry := range segments.Operations {
		found = found || entry == want
		if !strings.HasPrefix(entry.Operation, "segment.") {
			t.Errorf("%s is listed", entry.Operation)
		}
	}
	if !found {
		t.Errorf("segment.delete is not listed")
	}
	if smsSends.Count == 0 || smsSends.Count >= everything.Count {
		t.Errorf("sms sends: %d", smsSends.Count)
	}
	for _, entry := range smsSends.Operations {
		if entry.Effect != newsman.RiskSend || !strings.Contains(strings.ToLower(entry.Operation+" "+entry.Summary), "sms") {
			t.Errorf("%+v is listed", entry)
		}
	}
	if got := call(t, tools, "newsman_list_operations", map[string]any{"namespace": "segment"}); !reflect.DeepEqual(got, segments) {
		t.Errorf("Call gave %v", got)
	}
	if len(api.Requests()) != 0 {
		t.Fatal("a request was sent")
	}
}

func TestListsOnlyTheOperationsTheAllowPatternsOffer(t *testing.T) {
	listed, err := toolsOf(t, fakeapi.New(), agent.Allow("list.all", " subscriber.* ", "")).ListOperations(agent.ListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, entry := range listed.Operations {
		names[entry.Operation] = true
		if entry.Operation != "list.all" && !strings.HasPrefix(entry.Operation, "subscriber.") {
			t.Errorf("%s is listed", entry.Operation)
		}
	}
	if !names["list.all"] || !names["subscriber.getByEmail"] {
		t.Fatalf("listed: %v", names)
	}
}

func TestAnUnknownNamespaceIsAToolErrorThatNamesTheNamespaces(t *testing.T) {
	tools := toolsOf(t, fakeapi.New())

	_, err := tools.ListOperations(agent.ListFilter{Namespace: "nope"})

	var te *agent.ToolError
	if !errors.As(err, &te) || !strings.HasPrefix(te.Message, `Unknown namespace "nope". The namespaces: `) || !strings.Contains(te.Message, ", subscriber, ") {
		t.Fatalf("error = %v", err)
	}
	if got := refused(t, tools, "newsman_list_operations", map[string]any{"namespace": "nope"}); got != te.Message {
		t.Fatalf("Call: %q", got)
	}
}

func TestAFilterThatIsNotATextIsLeftOut(t *testing.T) {
	tools := toolsOf(t, fakeapi.New())
	everything, _ := tools.ListOperations(agent.ListFilter{})

	got := call(t, tools, "newsman_list_operations", map[string]any{"namespace": 5, "search": nil, "effect": []any{}})

	if !reflect.DeepEqual(got, everything) {
		t.Fatal("a filter that is not a text narrowed the list")
	}
}

func TestDescribesAnOperationAndNamesTheToolToCallItWith(t *testing.T) {
	api := fakeapi.New()
	writing, err1 := toolsOf(t, api, agent.AllowWrites()).DescribeOperation("segment.delete")
	readOnly, err2 := toolsOf(t, api).DescribeOperation("segment.delete")
	paged, err3 := toolsOf(t, api).DescribeOperation("subscriber.search")
	noted, err4 := toolsOf(t, api).DescribeOperation("subscriber.saveSubscribe")
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		t.Fatal(err)
	}

	segmentID, _ := writing.Params.Get("segment_id")
	if writing.Operation != "segment.delete" || writing.Effect != "delete" || writing.CallWith != "newsman_write" ||
		!writing.NeedsConfirm || !segmentID.Required || writing.Paged {
		t.Errorf("writing = %+v", writing)
	}
	if readOnly.CallWith != "not available: this server is read-only" {
		t.Errorf("read-only call_with = %q", readOnly.CallWith)
	}
	if paged.Effect != "read" || paged.CallWith != "newsman_read" || paged.NeedsConfirm || !paged.Paged {
		t.Errorf("paged = %+v", paged)
	}
	if !strings.Contains(strings.Join(noted.Notes, " "), "127.0.0.1") {
		t.Errorf("notes = %v", noted.Notes)
	}
	got := call(t, toolsOf(t, api), "newsman_describe_operation", map[string]any{"operation": "segment.delete"})
	if !reflect.DeepEqual(decoded(t, got), decoded(t, readOnly)) {
		t.Errorf("Call gave %v", got)
	}
	if len(api.Requests()) != 0 {
		t.Fatal("a request was sent")
	}
}

func TestDescribingAnOperationThatIsUnknownOrNotOfferedIsRefused(t *testing.T) {
	tools := toolsOf(t, fakeapi.New(), agent.Allow("subscriber.*"))
	message := func(operation string) string {
		_, err := tools.DescribeOperation(operation)
		var te *agent.ToolError
		if !errors.As(err, &te) {
			t.Fatalf("%s: %v", operation, err)
		}
		return te.Message
	}

	if got := message("list.al"); got != `Unknown operation "list.al". Did you mean "list.all"? Find operations with newsman_list_operations.` {
		t.Errorf("mistyped: %q", got)
	}
	if got := message("list.all"); got != "list.all is not among the operations this server offers." {
		t.Errorf("hidden: %q", got)
	}
	if got := message(strings.Repeat("x", 300)); strings.Contains(got, "Did you mean") {
		t.Errorf("far: %q", got)
	}
	if got := refused(t, tools, "newsman_describe_operation", nil); got != `Give the operation, as "namespace.method".` {
		t.Errorf("no operation: %q", got)
	}
}

// -- Call -----------------------------------------------------------------------------------------

func TestAToolErrorCarriesItsMessageForTheAgent(t *testing.T) {
	_, err := toolsOf(t, fakeapi.New()).Call(context.Background(), "newsman_read", map[string]any{})

	var te *agent.ToolError
	if !errors.As(err, &te) || te.Message != `Give the operation, as "namespace.method".` || err.Error() != te.Message {
		t.Fatalf("error = %v", err)
	}
	if f, ok := agent.FailureOf(err); !ok || f.Message != te.Message {
		t.Fatalf("FailureOf = %+v, %v", f, ok)
	}
}

func TestAnUnknownToolAndTheWriteToolWhenReadOnlyAreRefused(t *testing.T) {
	for _, name := range []string{"nope", "", "newsman_write"} {
		api := fakeapi.New()
		if got := refused(t, toolsOf(t, api), name, deleteArgs("confirm", true)); got != "Unknown tool: "+name {
			t.Errorf("%q: %q", name, got)
		}
		if len(api.Requests()) != 0 {
			t.Fatal("a request was sent")
		}
	}
}

func TestArgumentsThatAreNotAnObjectAreReadAsNone(t *testing.T) {
	tools := toolsOf(t, fakeapi.New())
	for _, args := range []any{nil, []any{1}, 5, json.RawMessage("[1]"), json.RawMessage("5"), []byte("null"), "", " \n"} {
		listed, _ := call(t, tools, "newsman_list_operations", args).(agent.OperationList)
		if listed.Count <= 200 {
			t.Errorf("%v: count %d", args, listed.Count)
		}
		if got := refused(t, tools, "newsman_read", args); got != `Give the operation, as "namespace.method".` {
			t.Errorf("%v: %q", args, got)
		}
	}
}

func TestArgumentsGivenAsJSONTextAreRead(t *testing.T) {
	api := fakeapi.New().Reply(map[string]any{"email": "a@x.ro"})
	tools := toolsOf(t, api)

	answer := call(t, tools, "newsman_read", json.RawMessage(`{"operation":"subscriber.getByEmail","params":{"list_id":5,"email":"a@x.ro"}}`))

	sameJSON(t, answer, `{"email":"a@x.ro"}`)
	if got := refused(t, tools, "newsman_read", `{"operation":`); got != "The arguments are not valid JSON." {
		t.Fatalf("broken JSON: %q", got)
	}
}

// -- newsman_read ---------------------------------------------------------------------------------

func TestReadsAnOperationAndReturnsItsAnswer(t *testing.T) {
	api := fakeapi.New().Reply(map[string]any{"email": "a@x.ro", "status": "subscribed"})

	answer := call(t, toolsOf(t, api), "newsman_read", map[string]any{
		"operation": "subscriber.getByEmail", "params": map[string]any{"list_id": 5, "email": "a@x.ro"},
	})

	sameJSON(t, answer, `{"email":"a@x.ro","status":"subscribed"}`)
	last := api.Last(t)
	if last.Operation != "subscriber.getByEmail" || !reflect.DeepEqual(last.Params, map[string]any{"list_id": "5", "email": "a@x.ro"}) {
		t.Fatalf("request = %+v", last)
	}
}

func TestAReadThatCannotBeRunIsRefusedWithoutCallingTheAPI(t *testing.T) {
	cases := []struct {
		name    string
		args    map[string]any
		message string
	}{
		{"a write operation", map[string]any{"operation": "subscriber.saveSubscribe", "params": map[string]any{}},
			`subscriber.saveSubscribe changes data (effect "write"), so newsman_read does not run it. This server is read-only.`},
		{"missing required parameters", map[string]any{"operation": "subscriber.getByEmail", "params": map[string]any{"list_id": 5}},
			"subscriber.getByEmail needs: email. See newsman_describe_operation."},
		{"an unknown parameter", map[string]any{"operation": "subscriber.getByEmail", "params": map[string]any{"list_id": 5, "emial": "a@x.ro"}},
			`subscriber.getByEmail has no parameter "emial". Its parameters: list_id, email.`},
		{"a parameter of an operation that has none", map[string]any{"operation": "list.all", "params": map[string]any{"x": 1}},
			`list.all has no parameter "x". Its parameters: none.`},
		{`"all" on an operation that is not paged`, map[string]any{"operation": "list.all", "all": true},
			`list.all is not a paged operation: call it without "all".`},
		{"parameters that are not an object", map[string]any{"operation": "list.all", "params": []any{1}},
			`"params" must be an object: {"name": value, ...}.`},
		{"no operation", map[string]any{}, `Give the operation, as "namespace.method".`},
		{"an operation that is not a text", map[string]any{"operation": 5}, `Give the operation, as "namespace.method".`},
		{"an operation this version does not know", map[string]any{"operation": "future.thing"},
			`Unknown operation "future.thing". Find operations with newsman_list_operations.`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			api := fakeapi.New()
			if got := refused(t, toolsOf(t, api), "newsman_read", c.args); got != c.message {
				t.Errorf("got  %q\nwant %q", got, c.message)
			}
			if len(api.Requests()) != 0 {
				t.Fatal("a request was sent")
			}
		})
	}
}

func TestAReadOfAnOperationThatChangesDataPointsToTheWriteTool(t *testing.T) {
	got := refused(t, toolsOf(t, fakeapi.New(), agent.AllowWrites()), "newsman_read", map[string]any{"operation": "segment.delete"})

	if got != `segment.delete changes data (effect "delete"), so newsman_read does not run it. Use newsman_write.` {
		t.Fatalf("%q", got)
	}
}

func numbered(n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = map[string]any{"n": i}
	}
	return out
}

func TestCutsALongListToTheItemLimitAndSaysHowManyItemsItHad(t *testing.T) {
	api := fakeapi.New().Always(func(fakeapi.Request) any { return numbered(250) })
	tools := toolsOf(t, api)

	cut := call(t, tools, "newsman_read", map[string]any{"operation": "list.all"})
	three := call(t, tools, "newsman_read", map[string]any{"operation": "list.all", "max_items": 3})
	whole := call(t, tools, "newsman_read", map[string]any{"operation": "list.all", "max_items": 250})

	want, _ := json.Marshal(map[string]any{
		"items": numbered(100), "returned": 100, "in_answer": 250,
		"note": "The list was cut to max_items. Raise max_items (up to 1000) or narrow the call.",
	})
	sameJSON(t, cut, string(want))
	sameJSON(t, asMap(t, three)["items"], `[{"n":0},{"n":1},{"n":2}]`)
	if asMap(t, three)["returned"] != float64(3) {
		t.Errorf("three = %v", three)
	}
	all, _ := json.Marshal(numbered(250))
	sameJSON(t, whole, string(all))
}

func TestTakesTheItemLimitAsANumberOrATextWithinItsLimits(t *testing.T) {
	cases := []struct {
		asked    any
		returned int
	}{
		{3, 3}, {"3", 3}, {" 0x10 ", 16}, {2.9, 2}, {"2.9", 2}, {0, 1}, {-4, 1}, {99999, 1000}, {1e300, 1000},
		// As JSON decodes them.
		{json.Number("3"), 3}, {json.Number("2.9"), 2}, {json.Number("-4"), 1}, {json.Number("1e300"), 1000},
		{json.Number("1" + strings.Repeat("0", 400)), 1000}, {"1" + strings.Repeat("0", 400), 1000},
		// Not a number: the default.
		{nil, 100}, {true, 100}, {"abc", 100}, {"", 100}, {math.NaN(), 100}, {math.Inf(1), 100},
		{json.Number("1e999"), 100}, {"1e999", 100}, {[]any{3}, 100},
	}
	for _, c := range cases {
		api := fakeapi.New().Reply(numberedPlain(1500))
		answer := asMap(t, call(t, toolsOf(t, api), "newsman_read", map[string]any{"operation": "list.all", "max_items": c.asked}))

		items, _ := answer["items"].([]any)
		if len(items) != c.returned || answer["returned"] != float64(c.returned) || answer["in_answer"] != float64(1500) {
			t.Errorf("%#v: %d items, returned %v, in_answer %v", c.asked, len(items), answer["returned"], answer["in_answer"])
		}
		for i, item := range items {
			if item != float64(i) {
				t.Fatalf("%#v: item %d is %v", c.asked, i, item)
			}
		}
	}
}

func numberedPlain(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

func TestCutsAListTooLargeForOneResultBySize(t *testing.T) {
	big := make([]any, 50)
	for n := range big {
		big[n] = map[string]any{"n": n, "text": strings.Repeat("x", 5000)}
	}
	api := fakeapi.New().
		Reply(big).
		Reply([]any{map[string]any{"text": strings.Repeat("x", 200_000)}, map[string]any{"text": "y"}}).
		// The size is counted in bytes: "ț" takes two, so three of these five items fit.
		Reply([]string{strings.Repeat("ț", 9996), strings.Repeat("ț", 9996), strings.Repeat("ț", 9996), strings.Repeat("ț", 9996), strings.Repeat("ț", 9996)})
	tools := toolsOf(t, api)

	cut := asMap(t, call(t, tools, "newsman_read", map[string]any{"operation": "list.all"}))
	huge := asMap(t, call(t, tools, "newsman_read", map[string]any{"operation": "list.all"}))
	wide := asMap(t, call(t, tools, "newsman_read", map[string]any{"operation": "list.all"}))

	if len(cut["items"].([]any)) != 11 || cut["returned"] != float64(11) || cut["in_answer"] != float64(50) {
		t.Errorf("cut: returned %v, in_answer %v", cut["returned"], cut["in_answer"])
	}
	if cut["note"] != "The list was cut to fit about 60,000 characters in one result. Narrow the call (a"+
		" filter, a date, a smaller page) or read the rest page by page with the paging"+
		" parameters of the operation." {
		t.Errorf("note = %q", cut["note"])
	}
	if len(huge["items"].([]any)) != 1 || huge["in_answer"] != float64(2) {
		t.Errorf("huge: %d items, in_answer %v", len(huge["items"].([]any)), huge["in_answer"])
	}
	if wide["returned"] != float64(3) || wide["in_answer"] != float64(5) {
		t.Errorf("wide: returned %v, in_answer %v", wide["returned"], wide["in_answer"])
	}
}

func TestCountsEachItemWithTheCommaAfterItAgainstTheSizeOfOneResult(t *testing.T) {
	// An item of n characters is n + 2 bytes of JSON (its quotes), and one more for the comma:
	// 30,003 + 29,997 is exactly the 60,000 bytes one result takes, one byte more is too many.
	x := strings.Repeat("x", 30_000)
	api := fakeapi.New().Reply([]string{x, strings.Repeat("y", 29_994)}).Reply([]string{x, strings.Repeat("y", 29_995)})
	tools := toolsOf(t, api)

	fits := call(t, tools, "newsman_read", map[string]any{"operation": "list.all"})
	over := asMap(t, call(t, tools, "newsman_read", map[string]any{"operation": "list.all"}))

	if list, ok := fits.([]any); !ok || len(list) != 2 {
		t.Errorf("fits = %T", fits)
	}
	if items := over["items"].([]any); len(items) != 1 || items[0] != x || over["in_answer"] != float64(2) {
		t.Errorf("over: %d items, in_answer %v", len(items), over["in_answer"])
	}
}

func TestReturnsATextOrAnObjectLongerThanTheItemLimitAsItIs(t *testing.T) {
	text := strings.Repeat("x", 150)
	object := map[string]any{}
	for n := range 150 {
		object[fmt.Sprintf("k%d", n)] = n
	}
	api := fakeapi.New().Reply(text).Reply(object)
	tools := toolsOf(t, api)

	if got := call(t, tools, "newsman_read", map[string]any{"operation": "list.all"}); got != text {
		t.Errorf("text = %v", got)
	}
	want, _ := json.Marshal(object)
	sameJSON(t, call(t, tools, "newsman_read", map[string]any{"operation": "list.all"}), string(want))
}

func TestReturnsAShortListAnEmptyListAndWhatIsNotAListAsTheyAre(t *testing.T) {
	api := fakeapi.New().Reply([]any{map[string]any{"n": 1}}).Reply([]any{}).Reply(map[string]any{"items": 3}).Reply("text").Reply(nil)
	tools := toolsOf(t, api)

	var answers []any
	for range 5 {
		answers = append(answers, call(t, tools, "newsman_read", map[string]any{"operation": "list.all"}))
	}

	sameJSON(t, answers, `[[{"n":1}],[],{"items":3},"text",null]`)
}

func pageOf(total int) func(fakeapi.Request) any {
	return func(r fakeapi.Request) any {
		start, _ := strconv.Atoi(param(r, "start"))
		limit, _ := strconv.Atoi(param(r, "limit"))
		out := []any{}
		for n := start * limit; n < min(total, (start+1)*limit); n++ {
			out = append(out, map[string]any{"n": n})
		}
		return out
	}
}

func TestAPagedReadFollowsThePagesUpToTheItemLimit(t *testing.T) {
	api := fakeapi.New().Always(pageOf(12))
	tools := toolsOf(t, api)
	read := func(maxItems int) any {
		return call(t, tools, "newsman_read", map[string]any{
			"operation": "newsletter.all", "params": map[string]any{"list_id": 5}, "all": true, "max_items": maxItems,
		})
	}

	some := read(4)
	sent := len(api.Requests())
	everything := read(12)
	oneLess := asMap(t, read(11))

	// One item more than the limit is asked for, so one call tells whether there is more.
	sameJSON(t, some, `{"items":[{"n":0},{"n":1},{"n":2},{"n":3}],"returned":4,"more_available":true}`)
	if sent != 1 {
		t.Errorf("%d requests for 4 items", sent)
	}
	if got := api.Requests()[0].Params; !reflect.DeepEqual(got, map[string]any{"list_id": "5", "limit": "5", "start": "0"}) {
		t.Errorf("first request = %v", got)
	}
	want, _ := json.Marshal(map[string]any{"items": numbered(12), "returned": 12, "more_available": false})
	sameJSON(t, everything, string(want))
	if oneLess["returned"] != float64(11) || oneLess["more_available"] != true {
		t.Errorf("one less = %v", oneLess)
	}
}

func TestAPagedReadWalksSeveralPagesWhenTheLargestPageIsSmallerThanTheLimit(t *testing.T) {
	api := fakeapi.New().Always(func(r fakeapi.Request) any {
		start, _ := strconv.Atoi(param(r, "start"))
		limit, _ := strconv.Atoi(param(r, "limit"))
		out := []int{}
		for n := start * limit; n < min(1500, (start+1)*limit); n++ {
			out = append(out, n)
		}
		return out
	})

	answer := asMap(t, call(t, toolsOf(t, api), "newsman_read", map[string]any{
		"operation": "subscriber.search",
		"params":    map[string]any{"list_id": 5, "keywords": "", "status": "subscribed"},
		"all":       true, "max_items": 1000,
	}))

	items := answer["items"].([]any)
	if len(items) != 1000 || items[999] != float64(999) || answer["more_available"] != true {
		t.Errorf("%d items, more %v", len(items), answer["more_available"])
	}
	var starts []string
	for _, r := range api.Requests() {
		starts = append(starts, param(r, "start"))
		if param(r, "limit") != "1000" {
			t.Errorf("limit %s", param(r, "limit"))
		}
	}
	if !reflect.DeepEqual(starts, []string{"0", "1"}) {
		t.Errorf("starts = %v", starts)
	}
}

func TestAPagedReadIsCutBySizeAndKeepsToTheSmallestPageOfTheOperation(t *testing.T) {
	big := make([]any, 50)
	for n := range big {
		big[n] = map[string]any{"n": n, "text": strings.Repeat("x", 5000)}
	}
	api := fakeapi.New().Reply(big).Reply([]any{})
	tools := toolsOf(t, api)

	large := asMap(t, call(t, tools, "newsman_read", map[string]any{
		"operation": "newsletter.all", "params": map[string]any{"list_id": 5}, "all": true,
	}))
	call(t, tools, "newsman_read", map[string]any{
		"operation": "transactional.emailHistory", "params": map[string]any{"list_id": 5, "email": "a@x.ro"},
		"all": true, "max_items": 3,
	})

	if len(large["items"].([]any)) != 11 || large["returned"] != float64(11) || large["more_available"] != true ||
		!strings.Contains(large["note"].(string), "cut to fit") {
		t.Errorf("large: returned %v, more %v, note %v", large["returned"], large["more_available"], large["note"])
	}
	if got := param(api.Last(t), "count"); got != "50" {
		t.Errorf("count = %s", got)
	}
}

func TestAnErrorOfNewsmanIsTheAnswerOfTheToolNotAnError(t *testing.T) {
	api := fakeapi.New().ReplyError(121, "Could not load subscriber").ReplyError(403, "Invalid API Key")
	tools := toolsOf(t, api)

	plain := call(t, tools, "newsman_read", map[string]any{
		"operation": "subscriber.getByEmail", "params": map[string]any{"list_id": 5, "email": "a@x.ro"},
	})
	paged := call(t, tools, "newsman_read", map[string]any{
		"operation": "newsletter.all", "params": map[string]any{"list_id": 5}, "all": true,
	})

	sameJSON(t, plain, `{"error":"Could not load subscriber","code":121,"operation":"subscriber.getByEmail"}`)
	sameJSON(t, paged, `{"error":"Invalid API Key","code":403,"operation":"newsletter.all"}`)
	if f, ok := plain.(agent.Failure); !ok || f.Code != 121 {
		t.Errorf("plain = %#v", plain)
	}
}

func TestAFailureToReachNewsmanIsTheAnswerOfTheToolToo(t *testing.T) {
	api := fakeapi.New().
		Fail(&newsman.TransportError{Message: "connect ECONNREFUSED", Code: "CONNECT", ConnectionFailed: true}).
		ReplyRaw(200, "<html>not JSON</html>")
	tools, err := agent.New(api.Client(t, newsman.WithMaxRetries(0)))
	if err != nil {
		t.Fatal(err)
	}

	unreachable := call(t, tools, "newsman_read", map[string]any{"operation": "list.all"})
	unreadable := asMap(t, call(t, tools, "newsman_read", map[string]any{"operation": "list.all"}))

	sameJSON(t, unreachable, `{"error":"connect ECONNREFUSED"}`)
	if len(unreadable) != 1 || unreadable["error"] == "" {
		t.Fatalf("unreadable = %v", unreadable)
	}
}

type brokenLimiter struct{ err error }

func (b brokenLimiter) Acquire(context.Context, string) error { return b.err }

func TestAFailureThatIsNotOfTheSDKIsReturnedAsItIs(t *testing.T) {
	notOurs := errors.New("not ours")
	api := fakeapi.New()
	tools, _ := agent.New(api.Client(t, newsman.WithRateLimiter(brokenLimiter{notOurs})))

	answer, err := tools.Call(context.Background(), "newsman_read", map[string]any{"operation": "list.all"})

	if answer != nil || !errors.Is(err, notOurs) {
		t.Fatalf("answer %v, error %v", answer, err)
	}
	if _, ok := agent.FailureOf(err); ok {
		t.Fatal("the error was taken for one of the SDK")
	}
}

func TestAnEndedContextIsReturnedAsItIs(t *testing.T) {
	api := fakeapi.New().ReplyRaw(500, `{"err":true,"code":500,"message":"Internal error"}`)
	tools, _ := agent.New(api.Client(t, newsman.WithSleep(func(ctx context.Context, _ time.Duration) error { return context.Canceled })))

	_, err := tools.Call(context.Background(), "newsman_read", map[string]any{"operation": "list.all"})

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v", err)
	}
}

func TestRefusesAnOperationOutsideTheAllowPatterns(t *testing.T) {
	api := fakeapi.New()

	got := refused(t, toolsOf(t, api, agent.Allow("subscriber.*")), "newsman_read", map[string]any{"operation": "list.all"})

	if got != "list.all is not among the operations this server offers." || len(api.Requests()) != 0 {
		t.Fatalf("%q, %d requests", got, len(api.Requests()))
	}
}

// -- newsman_write --------------------------------------------------------------------------------

func TestADeleteWithoutConfirmIsRefusedAndExplainsHowToConfirm(t *testing.T) {
	api := fakeapi.New()
	tools := toolsOf(t, api, agent.AllowWrites())

	if got := refused(t, tools, "newsman_write", deleteArgs()); got != `Not run: segment.delete has the effect "delete" (it removes data, unsubscribes or`+
		` cancels). Call again with "confirm": true only if the user asked for exactly this.` {
		t.Errorf("%q", got)
	}
	if got := refused(t, tools, "newsman_write", deleteArgs("confirm", false)); got == "" {
		t.Error("confirm false was not refused")
	}
	if len(api.Requests()) != 0 {
		t.Fatal("a request was sent")
	}
}

func TestASendWithoutConfirmIsRefusedAndSaysItSendsMessages(t *testing.T) {
	api := fakeapi.New()
	args := map[string]any{"operation": "newsletter.confirm", "params": map[string]any{"newsletter_id": 7}}

	got := refused(t, toolsOf(t, api, agent.AllowWrites()), "newsman_write", args)

	if got != `Not run: newsletter.confirm has the effect "send" (it makes NewsMAN send messages to`+
		` people). Call again with "confirm": true only if the user asked for exactly this.` || len(api.Requests()) != 0 {
		t.Fatalf("%q", got)
	}
}

func TestADryRunSendsNothingAndShowsWhatWouldBeSent(t *testing.T) {
	api := fakeapi.New()
	tools := toolsOf(t, api, agent.AllowWrites())

	plain := call(t, tools, "newsman_write", map[string]any{
		"operation": "subscriber.saveSubscribe",
		"params":    map[string]any{"list_id": 5, "email": "a@newsman.dev", "ip": "0.0.0.0"},
		"dry_run":   true,
	})
	del := call(t, tools, "newsman_write", deleteArgs("dry_run", true, "confirm", true))

	sameJSON(t, plain, `{"dry_run":true,"sent":false,"operation":"subscriber.saveSubscribe","effect":"write","needs_confirm":false,`+
		`"params":{"list_id":5,"email":"a@newsman.dev","ip":"0.0.0.0","firstname":null,"lastname":null,"props":null}}`)
	sameJSON(t, del, `{"dry_run":true,"sent":false,"operation":"segment.delete","effect":"delete","needs_confirm":true,"params":{"segment_id":9}}`)
	if len(api.Requests()) != 0 {
		t.Fatal("a request was sent")
	}
}

func TestAWriteOfAnOperationThatOnlyReadsIsRefused(t *testing.T) {
	got := refused(t, toolsOf(t, fakeapi.New(), agent.AllowWrites()), "newsman_write", map[string]any{"operation": "list.all"})

	if got != "list.all only reads: use newsman_read." {
		t.Fatalf("%q", got)
	}
}

func TestAFlagThatIsNotABooleanIsRefusedAndNothingIsSent(t *testing.T) {
	cases := []struct {
		flag  string
		value any
		kind  string
	}{
		{"confirm", "true", "string"}, {"confirm", 1, "number"}, {"confirm", nil, "null"},
		{"dry_run", "true", "string"}, {"dry_run", 1, "number"}, {"dry_run", 1.0, "number"},
		{"dry_run", json.Number("1"), "number"}, {"dry_run", "false", "string"}, {"dry_run", nil, "null"},
		{"dry_run", []any{true}, "object"}, {"dry_run", map[string]any{"a": 1}, "object"},
	}
	for _, c := range cases {
		api := fakeapi.New()
		got := refused(t, toolsOf(t, api, agent.AllowWrites()), "newsman_write", deleteArgs("confirm", true, c.flag, c.value))
		want := fmt.Sprintf(`"%s" must be the JSON value true or false, not %s. Nothing was sent.`, c.flag, c.kind)
		if got != want || len(api.Requests()) != 0 {
			t.Errorf("%s=%#v: %q", c.flag, c.value, got)
		}
	}
}

func TestSendsAConfirmedDelete(t *testing.T) {
	api := fakeapi.New().Reply(true)

	answer := call(t, toolsOf(t, api, agent.AllowWrites()), "newsman_write", deleteArgs("confirm", true))

	sameJSON(t, answer, `{"operation":"segment.delete","result":true}`)
	if last := api.Last(t); last.Operation != "segment.delete" {
		t.Fatalf("request = %+v", last)
	}
	sameJSON(t, api.Last(t).Params, `{"segment_id":9}`)
}

func TestAPlainWriteNeedsNoConfirmationAndFillsTheParametersThatMayBeNull(t *testing.T) {
	api := fakeapi.New().Reply(77)

	answer := call(t, toolsOf(t, api, agent.AllowWrites()), "newsman_write", map[string]any{
		"operation": "subscriber.saveSubscribe",
		"params":    map[string]any{"list_id": 5, "email": "a@newsman.dev", "ip": "0.0.0.0"},
	})

	sameJSON(t, answer, `{"operation":"subscriber.saveSubscribe","result":77}`)
	sameJSON(t, api.Last(t).Params, `{"list_id":5,"email":"a@newsman.dev","ip":"0.0.0.0","firstname":null,"lastname":null,"props":null}`)
}

func TestAnErrorOfNewsmanOnAWriteIsTheAnswerOfTheTool(t *testing.T) {
	api := fakeapi.New().ReplyError(404, "Segment not found")

	answer := call(t, toolsOf(t, api, agent.AllowWrites()), "newsman_write", deleteArgs("confirm", true))

	sameJSON(t, answer, `{"error":"Segment not found","code":404,"operation":"segment.delete"}`)
	if len(api.Requests()) != 1 {
		t.Fatalf("%d requests", len(api.Requests()))
	}
}

func TestRefusesAWriteOutsideTheAllowPatterns(t *testing.T) {
	api := fakeapi.New()

	got := refused(t, toolsOf(t, api, agent.AllowWrites(), agent.Allow("subscriber.*")), "newsman_write", deleteArgs("confirm", true))

	if got != "segment.delete is not among the operations this server offers." || len(api.Requests()) != 0 {
		t.Fatalf("%q", got)
	}
}

// -- the tools as methods -------------------------------------------------------------------------

func TestReadAsAMethodTakesTheArgumentsAsGoValues(t *testing.T) {
	api := fakeapi.New().Reply(map[string]any{"email": "a@x.ro"}).Reply(numberedPlain(250)).Reply(numbered(3))
	tools := toolsOf(t, api)
	ctx := context.Background()

	one, err1 := tools.Read(ctx, "subscriber.getByEmail", newsman.Params{"list_id": 5, "email": "a@x.ro"}, agent.ReadOptions{})
	cut, err2 := tools.Read(ctx, "list.all", nil, agent.ReadOptions{MaxItems: 2})
	paged, err3 := tools.Read(ctx, "newsletter.all", newsman.Params{"list_id": 5}, agent.ReadOptions{All: true, MaxItems: 2})
	if err := errors.Join(err1, err2, err3); err != nil {
		t.Fatal(err)
	}

	sameJSON(t, one, `{"email":"a@x.ro"}`)
	sameJSON(t, asMap(t, cut)["items"], `[0,1]`)
	if asMap(t, cut)["in_answer"] != float64(250) {
		t.Errorf("cut = %v", cut)
	}
	sameJSON(t, paged, `{"items":[{"n":0},{"n":1}],"returned":2,"more_available":true}`)
	if got := param(api.Last(t), "limit"); got != "3" {
		t.Errorf("limit = %s", got)
	}
}

func TestWriteAsAMethodAsksForTheConfirmation(t *testing.T) {
	api := fakeapi.New().Reply(true)
	tools := toolsOf(t, api, agent.AllowWrites())
	ctx := context.Background()
	params := newsman.Params{"segment_id": 9}

	_, unconfirmed := tools.Write(ctx, "segment.delete", params, agent.WriteOptions{})
	dry, err1 := tools.Write(ctx, "segment.delete", params, agent.WriteOptions{DryRun: true})
	sentBefore := len(api.Requests())
	done, err2 := tools.Write(ctx, "segment.delete", params, agent.WriteOptions{Confirm: true})
	if err := errors.Join(err1, err2); err != nil {
		t.Fatal(err)
	}

	var te *agent.ToolError
	if !errors.As(unconfirmed, &te) || !strings.HasPrefix(te.Message, `Not run: segment.delete has the effect "delete"`) {
		t.Errorf("unconfirmed = %v", unconfirmed)
	}
	if d, ok := dry.(agent.DryRun); !ok || !d.DryRun || !reflect.DeepEqual(d.Params, params) {
		t.Errorf("dry = %#v", dry)
	}
	if sentBefore != 0 {
		t.Errorf("%d requests before the confirmed call", sentBefore)
	}
	sameJSON(t, done, `{"operation":"segment.delete","result":true}`)
}

func TestTheMethodsRefuseWhatCallRefuses(t *testing.T) {
	api := fakeapi.New()
	readOnly := toolsOf(t, api)
	narrowed := toolsOf(t, api, agent.AllowWrites(), agent.Allow("subscriber.*"))
	ctx := context.Background()
	message := func(_ any, err error) string {
		var te *agent.ToolError
		if !errors.As(err, &te) {
			t.Fatalf("error = %v", err)
		}
		return te.Message
	}

	if got := message(readOnly.Write(ctx, "segment.delete", newsman.Params{"segment_id": 9}, agent.WriteOptions{Confirm: true})); got != "Unknown tool: newsman_write" {
		t.Errorf("no write tool: %q", got)
	}
	if got := message(narrowed.Read(ctx, "list.all", nil, agent.ReadOptions{})); got != "list.all is not among the operations this server offers." {
		t.Errorf("hidden: %q", got)
	}
	if got := message(narrowed.Read(ctx, "subscriber.saveSubscribe", nil, agent.ReadOptions{})); !strings.HasSuffix(got, " Use newsman_write.") {
		t.Errorf("wrong tool: %q", got)
	}
	if len(api.Requests()) != 0 {
		t.Fatal("a request was sent")
	}
}

// -- the settings ---------------------------------------------------------------------------------

func TestTheToolsNeedAClient(t *testing.T) {
	_, err := agent.New(nil)

	var ie *newsman.InvalidArgumentError
	if !errors.As(err, &ie) || ie.Message != "The agent tools need a NewsMAN client." {
		t.Fatalf("error = %v", err)
	}
}

func TestAllowLeavesOutBlankPatterns(t *testing.T) {
	fromList := toolsOf(t, fakeapi.New(), agent.Allow(" list.all ", "", "  "))
	star := toolsOf(t, fakeapi.New(), agent.Allow("*"))
	blank := toolsOf(t, fakeapi.New(), agent.Allow("", " "))

	listed, _ := fromList.ListOperations(agent.ListFilter{})
	if len(listed.Operations) != 1 || listed.Operations[0].Operation != "list.all" {
		t.Errorf("listed = %v", listed.Operations)
	}
	all, _ := star.ListOperations(agent.ListFilter{})
	none, _ := blank.ListOperations(agent.ListFilter{})
	if all.Count != none.Count || all.Count <= 200 {
		t.Errorf("counts %d and %d", all.Count, none.Count)
	}
	// Only blank patterns: nothing was narrowed.
	if strings.Contains(blank.Instructions(), "offers only a part of the API") {
		t.Error("blank patterns narrowed the tools")
	}
}

func TestPatternMatches(t *testing.T) {
	cases := []struct {
		pattern, operation string
		want               bool
	}{
		{"list.all", "list.all", true}, {"list.*", "list.all", true}, {"*", "list.all", true},
		{"list.*", "newsletter.all", false}, {"list", "list.all", false}, {"lis.*", "list.all", false},
		{"list.a*", "list.all", false}, {".*", "list.all", false}, {"", "list.all", false},
	}
	for _, c := range cases {
		if got := agent.PatternMatches(c.pattern, c.operation); got != c.want {
			t.Errorf("PatternMatches(%q, %q) = %v", c.pattern, c.operation, got)
		}
	}
}
