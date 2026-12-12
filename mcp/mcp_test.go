package mcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	newsman "github.com/Newsman/newsman-sdk-go"
	"github.com/Newsman/newsman-sdk-go/agent"
	"github.com/Newsman/newsman-sdk-go/internal/fakeapi"
	"github.com/Newsman/newsman-sdk-go/mcp"
)

func serverOf(t *testing.T, api *fakeapi.API, opts ...agent.Option) *mcp.Server {
	t.Helper()
	tools, err := agent.New(api.Client(t), opts...)
	if err != nil {
		t.Fatal(err)
	}
	s, err := mcp.NewServer(tools)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func mcpOf(t *testing.T, opts ...agent.Option) *mcp.Server {
	return serverOf(t, fakeapi.New(), opts...)
}

func handle(s *mcp.Server, message string) string {
	return string(s.Handle(context.Background(), []byte(message)))
}

// rpc sends one JSON-RPC request and gives the decoded response.
func rpc(t *testing.T, s *mcp.Server, method string, params any, id any) map[string]any {
	t.Helper()
	message := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		message["params"] = params
	}
	data, _ := json.Marshal(message)
	return decode(t, handle(s, string(data)))
}

func decode(t *testing.T, line string) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(line), &out); err != nil {
		t.Fatalf("%q: %v", line, err)
	}
	return out
}

func result(t *testing.T, response map[string]any) map[string]any {
	t.Helper()
	r, ok := response["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result in %v", response)
	}
	return r
}

type answer struct {
	value    any
	isError  bool
	response map[string]any
}

// tool calls a tool and decodes the text of its content.
func tool(t *testing.T, s *mcp.Server, name string, args map[string]any) answer {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	response := rpc(t, s, "tools/call", map[string]any{"name": name, "arguments": args}, 1)
	r := result(t, response)
	text := r["content"].([]any)[0].(map[string]any)["text"].(string)
	var value any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		t.Fatalf("%q: %v", text, err)
	}
	return answer{value: value, isError: r["isError"] == true, response: response}
}

func object(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("%v is not an object", v)
	}
	return m
}

func sameJSON(t *testing.T, got any, want string) {
	t.Helper()
	var w any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(got)
	var g any
	_ = json.Unmarshal(data, &g)
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("got  %s\nwant %s", data, want)
	}
}

func names(tools []any) []string {
	var out []string
	for _, entry := range tools {
		out = append(out, entry.(map[string]any)["name"].(string))
	}
	return out
}

// -- the protocol ---------------------------------------------------------------------------------

func TestAnswersInitializeWithTheRequestedProtocolVersionAndTheServerInfo(t *testing.T) {
	response := rpc(t, mcpOf(t), "initialize", map[string]any{"protocolVersion": "2025-03-26"}, "a1")

	r := result(t, response)
	if response["jsonrpc"] != "2.0" || response["id"] != "a1" || r["protocolVersion"] != "2025-03-26" {
		t.Fatalf("response = %v", response)
	}
	sameJSON(t, r["capabilities"], `{"tools":{"listChanged":false}}`)
	sameJSON(t, r["serverInfo"], fmt.Sprintf(`{"name":"newsman","title":"NewsMAN","version":%q}`, newsman.Version))
}

func TestSaysSoWhenItIsReadOnly(t *testing.T) {
	instructions := result(t, rpc(t, mcpOf(t), "initialize", map[string]any{}, 1))["instructions"].(string)

	if !strings.Contains(instructions, "This server is read-only") || strings.Contains(instructions, "newsman_write") {
		t.Fatalf("instructions = %q", instructions)
	}
}

func TestAsksForConfirmationWhenItMayWriteAndFallsBackToAVersionItKnows(t *testing.T) {
	r := result(t, rpc(t, mcpOf(t, agent.AllowWrites()), "initialize", map[string]any{"protocolVersion": "1999-01-01"}, 1))

	if r["protocolVersion"] != "2025-06-18" || r["protocolVersion"] != mcp.ProtocolVersions()[0] {
		t.Errorf("version = %v", r["protocolVersion"])
	}
	instructions := r["instructions"].(string)
	if !strings.Contains(instructions, `they need "confirm": true`) || !strings.Contains(instructions, `"dry_run": true`) {
		t.Errorf("instructions = %q", instructions)
	}
}

func TestPointsAtListAllOnlyWhenItIsOffered(t *testing.T) {
	if got := result(t, rpc(t, mcpOf(t), "initialize", map[string]any{}, 1))["instructions"].(string); !strings.Contains(got, `get the lists with newsman_read {"operation": "list.all"}`) {
		t.Errorf("instructions = %q", got)
	}
	narrowed := result(t, rpc(t, mcpOf(t, agent.Allow("subscriber.*")), "initialize", map[string]any{}, 1))["instructions"].(string)
	if !strings.Contains(narrowed, "ask the user for it.") || !strings.Contains(narrowed, "offers only a part of the API") {
		t.Errorf("narrowed = %q", narrowed)
	}
}

func TestGivesNoAnswerToANotificationKnownOrNot(t *testing.T) {
	s := mcpOf(t)

	for _, message := range []string{
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","method":"notifications/whatever"}`,
		`{"jsonrpc":"2.0","method":"nope/nope"}`,
	} {
		if got := s.Handle(context.Background(), []byte(message)); got != nil {
			t.Errorf("%s: %s", message, got)
		}
	}
}

func TestAnswersAPingWithAnEmptyResultAndTheSameID(t *testing.T) {
	if got := handle(mcpOf(t), `{"jsonrpc":"2.0","id":7,"method":"ping"}`); got != `{"jsonrpc":"2.0","id":7,"result":{}}` {
		t.Fatalf("%s", got)
	}
}

func TestIsAJSONRPCError(t *testing.T) {
	cases := []struct {
		name, message string
		code          float64
	}{
		{"invalid JSON", "{not json", -32700},
		{"a message that is not an object", "[1,2]", -32600},
		{"a request without a method", `{"jsonrpc":"2.0","id":1}`, -32600},
		{"an id that is an object", `{"jsonrpc":"2.0","id":{},"method":"ping"}`, -32600},
		{"an unknown method", `{"jsonrpc":"2.0","id":1,"method":"nope/nope"}`, -32601},
		{"a tool call without a name", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{}}`, -32602},
		{"an unknown tool", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"nope"}}`, -32602},
	}
	for _, c := range cases {
		response := decode(t, handle(mcpOf(t), c.message))
		e, _ := response["error"].(map[string]any)
		if e["code"] != c.code {
			t.Errorf("%s: %v", c.name, response)
		}
		if _, ok := response["result"]; ok {
			t.Errorf("%s: a result too", c.name)
		}
	}
}

func TestServesAStreamOfMessagesLineByLineOnOneLineEach(t *testing.T) {
	api := fakeapi.New().Reply([]any{map[string]any{"list_id": 5, "list_name": "Line\nbreak"}})
	source := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		"",
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"newsman_read","arguments":{"operation":"list.all"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"ping"}`,
	}, "\n")
	var out bytes.Buffer
	tools, _ := agent.New(api.Client(t))

	if err := mcp.Serve(context.Background(), tools, strings.NewReader(source), &out); err != nil {
		t.Fatal(err)
	}

	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("%d lines: %q", len(lines), out.String())
	}
	for i, l := range lines {
		if decode(t, l)["id"] != float64(i+1) {
			t.Errorf("line %d: %s", i, l)
		}
	}
	text := result(t, decode(t, lines[1]))["content"].([]any)[0].(map[string]any)["text"].(string)
	var value any
	_ = json.Unmarshal([]byte(text), &value)
	sameJSON(t, value, `[{"list_id":5,"list_name":"Line\nbreak"}]`)
}

// -- the protocol: the exact text -----------------------------------------------------------------

func TestTheSameAnswersByteForByteAsTheOtherSDKs(t *testing.T) {
	s := mcpOf(t)
	cases := []struct{ in, out string }{
		{"{not json", `{"jsonrpc":"2.0","id":null,"error":{"code":-32700,"message":"Parse error"}}`},
		{`{"jsonrpc":"2.0","id":"a","method":"nope/nope"}`, `{"jsonrpc":"2.0","id":"a","error":{"code":-32601,"message":"Method not found: nope/nope"}}`},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{}}`, `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"Invalid params: the tool name is missing"}}`},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"nope"}}`, `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"Unknown tool: nope"}}`},
		{`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"newsman_read","arguments":{"operation":"list.al"}}}`,
			`{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":` +
				`"{\"error\":\"Unknown operation \\\"list.al\\\". Did you mean \\\"list.all\\\"? Find operations with newsman_list_operations.\"}"}],"isError":true}}`},
	}
	for _, c := range cases {
		if got := handle(s, c.in); got != c.out {
			t.Errorf("%s\ngot  %s\nwant %s", c.in, got, c.out)
		}
	}
}

func TestWritesTextAsItIsNotAsEscapes(t *testing.T) {
	s := serverOf(t, fakeapi.New().Reply(map[string]any{"name": "Ștefan Țăran <b>&"}))

	line := handle(s, `{"jsonrpc":"2.0","id":"é","method":"tools/call","params":{"name":"newsman_read","arguments":{"operation":"list.all"}}}`)

	if !strings.Contains(line, `"id":"é"`) || !strings.Contains(line, "Ștefan Țăran <b>&") {
		t.Fatalf("%s", line)
	}
}

func TestTakesAnIDThatIsNullATextOrAWholeNumber(t *testing.T) {
	for _, c := range [][2]string{{"null", "null"}, {"7.0", "7"}, {"1e2", "100"}, {`"7"`, `"7"`}, {"-3", "-3"}, {"12345678901234567890123", "12345678901234567890123"}} {
		got := handle(mcpOf(t), fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"method":"ping"}`, c[0]))
		if want := fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{}}`, c[1]); got != want {
			t.Errorf("%s: %s", c[0], got)
		}
	}
}

func TestRefusesAnIDOfAnotherKind(t *testing.T) {
	for _, id := range []string{"7.5", "true", "false", "[1]", "{}", "1e999"} {
		got := handle(mcpOf(t), fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"method":"ping"}`, id))
		if got != `{"jsonrpc":"2.0","id":null,"error":{"code":-32600,"message":"Invalid request"}}` {
			t.Errorf("%s: %s", id, got)
		}
	}
}

func TestTextThatIsNotJSONIsAParseError(t *testing.T) {
	for _, message := range []string{"NaN", `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":Infinity}}`, "", strings.Repeat("[", 100000), `{"id":1} {"id":2}`} {
		response := decode(t, handle(mcpOf(t), message))
		sameJSON(t, response["error"], `{"code":-32700,"message":"Parse error"}`)
		if response["id"] != nil {
			t.Errorf("id = %v", response["id"])
		}
	}
}

func TestAMessageWhoseMethodIsNotATextIsRefused(t *testing.T) {
	response := decode(t, handle(mcpOf(t), `{"jsonrpc":"2.0","id":1,"method":5}`))

	if response["error"].(map[string]any)["code"] != float64(-32600) {
		t.Fatalf("%v", response)
	}
}

func TestParametersThatAreNotAnObjectAreReadAsNone(t *testing.T) {
	s := mcpOf(t)

	if got := result(t, rpc(t, s, "initialize", []any{1}, 1))["protocolVersion"]; got != mcp.ProtocolVersions()[0] {
		t.Errorf("version = %v", got)
	}
	if got := rpc(t, s, "tools/call", []any{1}, 1)["error"].(map[string]any)["code"]; got != float64(-32602) {
		t.Errorf("code = %v", got)
	}
	listed := rpc(t, s, "tools/call", map[string]any{"name": "newsman_list_operations", "arguments": []any{1}}, 1)
	text := result(t, listed)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, `"count":`) || object(t, decode(t, text))["count"].(float64) <= 100 {
		t.Errorf("listed = %.200s", text)
	}
}

func TestAnswersARequestUnderNotificationsWithAnEmptyResult(t *testing.T) {
	sameJSON(t, rpc(t, mcpOf(t), "notifications/whatever", nil, 1), `{"jsonrpc":"2.0","id":1,"result":{}}`)
}

type brokenLimiter struct{ calls atomic.Int32 }

type secretError struct{}

func (secretError) Error() string { return "secret detail" }

func (b *brokenLimiter) Acquire(context.Context, string) error {
	b.calls.Add(1)
	return secretError{}
}

func TestAFailureThatIsNotOfNewsmanIsAnInternalErrorThatNamesOnlyItsKind(t *testing.T) {
	limiter := &brokenLimiter{}
	tools, _ := agent.New(fakeapi.New().Client(t, newsman.WithRateLimiter(limiter)))
	s, _ := mcp.NewServer(tools)
	message := `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"newsman_read","arguments":{"operation":"list.all"}}}`

	if got := handle(s, message); got != `{"jsonrpc":"2.0","id":4,"error":{"code":-32603,"message":"Internal error: mcp_test.secretError"}}` {
		t.Errorf("%s", got)
	}
	// The same as a notification: nothing is answered.
	if got := s.Handle(context.Background(), []byte(strings.Replace(message, `"id":4,`, "", 1))); got != nil {
		t.Errorf("notification: %s", got)
	}
	if limiter.calls.Load() != 2 {
		t.Errorf("%d calls", limiter.calls.Load())
	}
}

func TestANumberThatIsNotFiniteIsWrittenAsNull(t *testing.T) {
	s := serverOf(t, fakeapi.New().ReplyRaw(200, `{"rate": 1e999, "rates": [-1e999, 0.5]}`))

	sameJSON(t, tool(t, s, "newsman_read", map[string]any{"operation": "list.all"}).value, `{"rate":null,"rates":[null,0.5]}`)
}

func TestWritesTextAsItIsAlsoInAnAnswerWithANumberThatIsNotFinite(t *testing.T) {
	s := serverOf(t, fakeapi.New().ReplyRaw(200, `{"name": "Ștefan Țăran", "rate": 1e999}`))

	line := handle(s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"newsman_read","arguments":{"operation":"list.all"}}}`)

	if !strings.Contains(line, "Ștefan Țăran") || !strings.Contains(line, `\"rate\":null`) {
		t.Fatalf("%s", line)
	}
}

func TestHalfASurrogatePairInTheIDIsWrittenBackAsItsEscapeAndTheLineIsValidUTF8(t *testing.T) {
	line := handle(mcpOf(t), `{"jsonrpc":"2.0","id":"\ud83d","method":"tools/call","params":`+
		`{"name":"newsman_describe_operation","arguments":{"operation":"x\udc00"}}}`)

	if !utf8.ValidString(line) || !strings.Contains(line, `"id":"\ud83d"`) {
		t.Fatalf("%s", line)
	}
	var back map[string]any
	if err := json.Unmarshal([]byte(line), &back); err != nil {
		t.Fatal(err)
	}
}

type flushWriter struct{ events []string }

func (w *flushWriter) Write(p []byte) (int, error) {
	w.events = append(w.events, string(p))
	return len(p), nil
}

func (w *flushWriter) Flush() error {
	w.events = append(w.events, "<flush>")
	return nil
}

func TestServeSkipsBlankLinesTakesAnyLineEndAndFlushesAfterEachAnswer(t *testing.T) {
	out := &flushWriter{}
	in := `{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\r\n" + "   \n" + "\ufeff\n" +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" + `{"jsonrpc":"2.0","id":2,"method":"ping"}`

	if err := mcpOf(t).Serve(context.Background(), strings.NewReader(in), out); err != nil {
		t.Fatal(err)
	}

	want := []string{`{"jsonrpc":"2.0","id":1,"result":{}}` + "\n", "<flush>", `{"jsonrpc":"2.0","id":2,"result":{}}` + "\n", "<flush>"}
	if !reflect.DeepEqual(out.events, want) {
		t.Fatalf("%q", out.events)
	}
}

func TestServeWritesToAnOutputThatHasNoFlush(t *testing.T) {
	var out strings.Builder

	if err := mcpOf(t).Serve(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`), &out); err != nil {
		t.Fatal(err)
	}

	if out.String() != `{"jsonrpc":"2.0","id":1,"result":{}}`+"\n" {
		t.Fatalf("%q", out.String())
	}
}

func TestServeReadsALineLongerThanABufferedScannerTakes(t *testing.T) {
	var out strings.Builder
	long := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"` + strings.Repeat("x", 200_000) + `"}}`

	if err := mcpOf(t).Serve(context.Background(), strings.NewReader(long+"\n"), &out); err != nil {
		t.Fatal(err)
	}

	if out.String() != `{"jsonrpc":"2.0","id":1,"result":{}}`+"\n" {
		t.Fatalf("%.200q", out.String())
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("broken pipe") }

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

func TestServeStopsOnAFailedReadOrWriteAndOnAnEndedContext(t *testing.T) {
	s := mcpOf(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := s.Serve(context.Background(), failingReader{}, &strings.Builder{}); err == nil || err.Error() != "broken pipe" {
		t.Errorf("read: %v", err)
	}
	if err := s.Serve(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`), failingWriter{}); err == nil || err.Error() != "closed" {
		t.Errorf("write: %v", err)
	}
	var out strings.Builder
	if err := s.Serve(ctx, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`), &out); !errors.Is(err, context.Canceled) || out.Len() != 0 {
		t.Errorf("context: %v, %q", err, out.String())
	}
}

func TestTakesOnlyTools(t *testing.T) {
	_, err := mcp.NewServer(nil)
	var ie *newsman.InvalidArgumentError
	if !errors.As(err, &ie) {
		t.Fatalf("NewServer(nil): %v", err)
	}
	if err := mcp.Serve(context.Background(), nil, strings.NewReader(""), &strings.Builder{}); !errors.As(err, &ie) {
		t.Fatalf("Serve(nil): %v", err)
	}
}

// -- the tools ------------------------------------------------------------------------------------

func TestTheToolsAreThreeOnAReadOnlyServer(t *testing.T) {
	tools := result(t, rpc(t, mcpOf(t), "tools/list", nil, 1))["tools"].([]any)

	if got := names(tools); !reflect.DeepEqual(got, []string{"newsman_list_operations", "newsman_describe_operation", "newsman_read"}) {
		t.Fatalf("%v", got)
	}
}

func TestTheToolsIncludeTheWriteToolOnAServerThatMayWrite(t *testing.T) {
	tools := result(t, rpc(t, mcpOf(t, agent.AllowWrites()), "tools/list", nil, 1))["tools"].([]any)

	if names(tools)[3] != "newsman_write" {
		t.Fatalf("%v", names(tools))
	}
	sameJSON(t, tools[3].(map[string]any)["annotations"], `{"readOnlyHint":false,"destructiveHint":true,"idempotentHint":false,"openWorldHint":true}`)
}

func TestTheToolsAreAnnotatedAndHaveInputSchemas(t *testing.T) {
	line := handle(mcpOf(t, agent.AllowWrites()), `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	var raw struct {
		Result struct {
			Tools []json.RawMessage `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(line), &raw); err != nil {
		t.Fatal(err)
	}

	for _, entry := range raw.Result.Tools {
		if got := keysOf(t, entry); !reflect.DeepEqual(got, []string{"name", "title", "description", "inputSchema", "annotations"}) {
			t.Errorf("keys = %v", got)
		}
		m := object(t, decodeAny(t, entry))
		schema := m["inputSchema"].(map[string]any)
		if m["title"] == "" || len(m["description"].(string)) <= 40 || schema["type"] != "object" || schema["additionalProperties"] != false {
			t.Errorf("%v", m)
		}
		if _, ok := schema["properties"].(map[string]any); !ok {
			t.Errorf("%v has no properties", m["name"])
		}
	}
	tools := result(t, decode(t, line))["tools"].([]any)
	if tools[0].(map[string]any)["annotations"].(map[string]any)["readOnlyHint"] != true {
		t.Error("the list tool is not read-only")
	}
	sameJSON(t, tools[2].(map[string]any)["inputSchema"].(map[string]any)["required"], `["operation"]`)
}

func TestTheToolsSayWhatTheyDoToAnAgent(t *testing.T) {
	tools := result(t, rpc(t, mcpOf(t), "tools/list", nil, 1))["tools"].([]any)

	sameJSON(t, tools[0].(map[string]any)["annotations"], `{"readOnlyHint":true,"openWorldHint":false}`)
	sameJSON(t, tools[1].(map[string]any)["annotations"], `{"readOnlyHint":true,"openWorldHint":false}`)
	sameJSON(t, tools[2].(map[string]any)["annotations"], `{"readOnlyHint":true,"openWorldHint":true}`)
	// The parameters of an operation are its own: any name must pass the schema.
	params := tools[2].(map[string]any)["inputSchema"].(map[string]any)["properties"].(map[string]any)["params"].(map[string]any)
	if params["additionalProperties"] != true {
		t.Fatal("params do not take any name")
	}
}

func TestDefinesTheToolsOfTheAgentWordForWord(t *testing.T) {
	api := fakeapi.New()
	tools, _ := agent.New(api.Client(t), agent.AllowWrites())
	s, _ := mcp.NewServer(tools)
	line := handle(s, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	var listed struct {
		Result struct {
			Tools []struct {
				Name        string          `json:"name"`
				Description string          `json:"description"`
				InputSchema json.RawMessage `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(line), &listed); err != nil {
		t.Fatal(err)
	}

	defs := tools.Definitions()
	if len(defs) != len(listed.Result.Tools) {
		t.Fatalf("%d definitions, %d tools", len(defs), len(listed.Result.Tools))
	}
	for i, d := range defs {
		l := listed.Result.Tools[i]
		if d.Name != l.Name || d.Description != l.Description || string(d.InputSchema) != string(l.InputSchema) {
			t.Errorf("%s differs", d.Name)
		}
	}
}

func TestTheWriteToolDoesNotExistOnAReadOnlyServer(t *testing.T) {
	api := fakeapi.New()
	response := rpc(t, serverOf(t, api), "tools/call", map[string]any{
		"name":      "newsman_write",
		"arguments": map[string]any{"operation": "segment.delete", "params": map[string]any{"segment_id": 1}, "confirm": true},
	}, 1)

	if response["error"].(map[string]any)["code"] != float64(-32602) || len(api.Requests()) != 0 {
		t.Fatalf("%v", response)
	}
}

func keysOf(t *testing.T, raw []byte) []string {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		t.Fatal(err)
	}
	var out []string
	for dec.More() {
		tok, _ := dec.Token()
		out = append(out, tok.(string))
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func decodeAny(t *testing.T, raw []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// -- newsman_list_operations ----------------------------------------------------------------------

func TestListOperationsListsANamespace(t *testing.T) {
	value := object(t, tool(t, mcpOf(t), "newsman_list_operations", map[string]any{"namespace": "segment"}).value)

	operations := value["operations"].([]any)
	if value["count"] != float64(len(operations)) {
		t.Errorf("count %v of %d", value["count"], len(operations))
	}
	found := false
	for _, entry := range operations {
		e := entry.(map[string]any)
		if !strings.HasPrefix(e["operation"].(string), "segment.") {
			t.Errorf("%v is listed", e["operation"])
		}
		found = found || reflect.DeepEqual(e, map[string]any{"operation": "segment.delete", "effect": "delete", "summary": "Removes a segment from the database"})
	}
	if !found {
		t.Error("segment.delete is not listed")
	}
}

func TestListOperationsFiltersByEffectAndBySearchText(t *testing.T) {
	everything := object(t, tool(t, mcpOf(t), "newsman_list_operations", nil).value)
	sends := object(t, tool(t, mcpOf(t), "newsman_list_operations", map[string]any{"effect": "send", "search": "SMS"}).value)
	sms := object(t, tool(t, mcpOf(t), "newsman_list_operations", map[string]any{"search": "SMS"}).value)

	if sends["count"].(float64) == 0 || sms["count"].(float64) == 0 || sms["count"].(float64) >= everything["count"].(float64) {
		t.Errorf("counts: %v, %v, %v", sends["count"], sms["count"], everything["count"])
	}
	for _, entry := range sends["operations"].([]any) {
		if entry.(map[string]any)["effect"] != "send" {
			t.Errorf("%v", entry)
		}
	}
	for _, entry := range sms["operations"].([]any) {
		e := entry.(map[string]any)
		if !strings.Contains(strings.ToLower(e["operation"].(string)+" "+e["summary"].(string)), "sms") {
			t.Errorf("%v", e)
		}
	}
}

func TestListOperationsAnUnknownNamespaceIsAToolError(t *testing.T) {
	a := tool(t, mcpOf(t), "newsman_list_operations", map[string]any{"namespace": "nope"})

	if !a.isError || !strings.Contains(object(t, a.value)["error"].(string), `Unknown namespace "nope".`) {
		t.Fatalf("%v", a.value)
	}
}

func TestListOperationsShowsOnlyTheOperationsAnAllowListOffers(t *testing.T) {
	value := object(t, tool(t, mcpOf(t, agent.Allow("list.all", " subscriber.* ", "")), "newsman_list_operations", nil).value)

	seen := map[string]bool{}
	for _, entry := range value["operations"].([]any) {
		name := entry.(map[string]any)["operation"].(string)
		seen[name] = true
		if name != "list.all" && !strings.HasPrefix(name, "subscriber.") {
			t.Errorf("%s is listed", name)
		}
	}
	if !seen["list.all"] || !seen["subscriber.getByEmail"] {
		t.Fatalf("%v", seen)
	}
}

// -- newsman_describe_operation -------------------------------------------------------------------

func TestDescribeOperationSaysADeleteOperationNeedsConfirmation(t *testing.T) {
	a := tool(t, mcpOf(t, agent.AllowWrites()), "newsman_describe_operation", map[string]any{"operation": "segment.delete"})
	value := object(t, a.value)

	if value["operation"] != "segment.delete" || value["effect"] != "delete" || value["call_with"] != "newsman_write" || value["needs_confirm"] != true ||
		value["params"].(map[string]any)["segment_id"].(map[string]any)["required"] != true {
		t.Errorf("%v", value)
	}
	text := result(t, a.response)["content"].([]any)[0].(map[string]any)["text"].(string)
	want := []string{"operation", "effect", "call_with", "needs_confirm", "summary", "description", "notes", "params", "returns", "errors", "rate_limit", "paged", "deprecated"}
	if got := keysOf(t, []byte(text)); !reflect.DeepEqual(got, want) {
		t.Errorf("keys = %v", got)
	}
}

func TestDescribeOperationSaysAWriteIsNotAvailableOnAReadOnlyServer(t *testing.T) {
	value := object(t, tool(t, mcpOf(t), "newsman_describe_operation", map[string]any{"operation": "segment.delete"}).value)

	if value["call_with"] != "not available: this server is read-only" {
		t.Fatalf("%v", value["call_with"])
	}
}

func TestDescribeOperationPointsAPagedReadOperationToTheReadTool(t *testing.T) {
	value := object(t, tool(t, mcpOf(t), "newsman_describe_operation", map[string]any{"operation": "subscriber.search"}).value)

	if value["effect"] != "read" || value["call_with"] != "newsman_read" || value["needs_confirm"] != false || value["paged"] != true {
		t.Fatalf("%v", value)
	}
}

func TestDescribeOperationGivesTheNotesFromPractice(t *testing.T) {
	value := object(t, tool(t, mcpOf(t), "newsman_describe_operation", map[string]any{"operation": "subscriber.saveSubscribe"}).value)

	notes, _ := json.Marshal(value["notes"])
	if !strings.Contains(string(notes), "127.0.0.1") {
		t.Fatalf("%s", notes)
	}
}

func TestDescribeOperationSuggestsTheOperationForAMistypedOne(t *testing.T) {
	a := tool(t, mcpOf(t), "newsman_describe_operation", map[string]any{"operation": "list.al"})

	if !a.isError || object(t, a.value)["error"] != `Unknown operation "list.al". Did you mean "list.all"? Find operations with newsman_list_operations.` {
		t.Fatalf("%v", a.value)
	}
}

// -- newsman_read ---------------------------------------------------------------------------------

func TestReadCallsAReadOperationAndReturnsTheResult(t *testing.T) {
	api := fakeapi.New().Reply(map[string]any{"email": "a@x.ro", "status": "subscribed"})

	a := tool(t, serverOf(t, api), "newsman_read", map[string]any{
		"operation": "subscriber.getByEmail", "params": map[string]any{"list_id": 5, "email": "a@x.ro"},
	})

	if a.isError {
		t.Fatal("isError")
	}
	if _, ok := result(t, a.response)["isError"]; ok {
		t.Error("isError is written for a success")
	}
	sameJSON(t, a.value, `{"email":"a@x.ro","status":"subscribed"}`)
	last := api.Last(t)
	if last.Operation != "subscriber.getByEmail" || !reflect.DeepEqual(last.Params, map[string]any{"list_id": "5", "email": "a@x.ro"}) {
		t.Fatalf("%+v", last)
	}
}

func TestReadRefusesWithoutCallingTheAPI(t *testing.T) {
	cases := []struct {
		name    string
		args    map[string]any
		message string
	}{
		{"a write operation", map[string]any{"operation": "subscriber.saveSubscribe", "params": map[string]any{}},
			`changes data (effect "write"), so newsman_read does not run it. This server is read-only.`},
		{"missing required parameters", map[string]any{"operation": "subscriber.getByEmail", "params": map[string]any{"list_id": 5}},
			"subscriber.getByEmail needs: email. See newsman_describe_operation."},
		{"an unknown parameter", map[string]any{"operation": "subscriber.getByEmail", "params": map[string]any{"list_id": 5, "emial": "a@x.ro"}},
			`subscriber.getByEmail has no parameter "emial". Its parameters: list_id, email.`},
		{`"all" on an operation that is not paged`, map[string]any{"operation": "list.all", "all": true},
			`list.all is not a paged operation: call it without "all".`},
		{"parameters that are not an object", map[string]any{"operation": "list.all", "params": []any{1}}, `"params" must be an object`},
		{"no operation", map[string]any{}, `Give the operation, as "namespace.method".`},
		{"an operation this version does not know", map[string]any{"operation": "future.thing"}, `Unknown operation "future.thing".`},
	}
	for _, c := range cases {
		api := fakeapi.New()
		a := tool(t, serverOf(t, api), "newsman_read", c.args)
		if !a.isError || !strings.Contains(object(t, a.value)["error"].(string), c.message) || len(api.Requests()) != 0 {
			t.Errorf("%s: %v", c.name, a.value)
		}
	}
}

func TestReadPointsToTheWriteToolOnAServerThatMayWrite(t *testing.T) {
	value := object(t, tool(t, mcpOf(t, agent.AllowWrites()), "newsman_read", map[string]any{"operation": "segment.delete"}).value)

	if !strings.Contains(value["error"].(string), "Use newsman_write.") {
		t.Fatalf("%v", value)
	}
}

func numbered(n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = map[string]any{"n": i}
	}
	return out
}

func plain(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

func TestReadCutsALongListAndSaysHowManyItemsItHad(t *testing.T) {
	value := object(t, tool(t, serverOf(t, fakeapi.New().Reply(numbered(250))), "newsman_read", map[string]any{"operation": "list.all"}).value)

	if len(value["items"].([]any)) != 100 || value["returned"] != float64(100) || value["in_answer"] != float64(250) ||
		!strings.Contains(value["note"].(string), "Raise max_items (up to 1000)") {
		t.Fatalf("returned %v, in_answer %v, note %v", value["returned"], value["in_answer"], value["note"])
	}
}

func TestReadTakesMaxItemsWithinItsLimits(t *testing.T) {
	three := object(t, tool(t, serverOf(t, fakeapi.New().Reply(plain(1500))), "newsman_read", map[string]any{"operation": "list.all", "max_items": 3}).value)
	most := object(t, tool(t, serverOf(t, fakeapi.New().Reply(plain(1500))), "newsman_read", map[string]any{"operation": "list.all", "max_items": 99999}).value)

	sameJSON(t, three["items"], `[0,1,2]`)
	if len(most["items"].([]any)) != 1000 {
		t.Fatalf("%d items", len(most["items"].([]any)))
	}
}

func TestReadTakesMaxItemsWrittenAsATextToo(t *testing.T) {
	// Some clients send every argument as text.
	three := object(t, tool(t, serverOf(t, fakeapi.New().Reply(plain(1500))), "newsman_read", map[string]any{"operation": "list.all", "max_items": "3"}).value)

	sameJSON(t, three["items"], `[0,1,2]`)
}

func TestReadCutsAListTooLargeForOneResultBySizeAndStillSaysHowManyItHad(t *testing.T) {
	big := make([]any, 50)
	for n := range big {
		big[n] = map[string]any{"n": n, "text": strings.Repeat("x", 5000)}
	}
	value := object(t, tool(t, serverOf(t, fakeapi.New().Reply(big)), "newsman_read", map[string]any{"operation": "list.all"}).value)

	n := len(value["items"].([]any))
	if n <= 5 || n >= 15 || value["returned"] != float64(n) || value["in_answer"] != float64(50) ||
		!strings.Contains(value["note"].(string), "cut to fit about 60,000 characters") {
		t.Fatalf("%d items, %v", n, value["note"])
	}
}

func TestReadStillReturnsOneHugeItem(t *testing.T) {
	api := fakeapi.New().Reply([]any{map[string]any{"text": strings.Repeat("x", 200_000)}, map[string]any{"text": "y"}})
	value := object(t, tool(t, serverOf(t, api), "newsman_read", map[string]any{"operation": "list.all"}).value)

	if len(value["items"].([]any)) != 1 || value["in_answer"] != float64(2) {
		t.Fatalf("%d items", len(value["items"].([]any)))
	}
}

func TestReadReturnsAShortListAnEmptyListAndAnObjectAsTheyAre(t *testing.T) {
	s := serverOf(t, fakeapi.New().Reply([]any{map[string]any{"n": 1}}).Reply([]any{}).Reply(map[string]any{"items": 3}))

	sameJSON(t, tool(t, s, "newsman_read", map[string]any{"operation": "list.all"}).value, `[{"n":1}]`)
	sameJSON(t, tool(t, s, "newsman_read", map[string]any{"operation": "list.all"}).value, `[]`)
	sameJSON(t, tool(t, s, "newsman_read", map[string]any{"operation": "list.all"}).value, `{"items":3}`)
}

func TestAPagedReadStopsAtTheItemLimitAndSaysMoreIsAvailable(t *testing.T) {
	// It asks for one item more than the limit, so one call tells whether there is more.
	api := fakeapi.New().Always(func(r fakeapi.Request) any {
		var limit int
		fmt.Sscan(fmt.Sprint(r.Params["limit"]), &limit)
		return numbered(limit)
	})
	value := object(t, tool(t, serverOf(t, api), "newsman_read", map[string]any{
		"operation": "newsletter.all", "params": map[string]any{"list_id": 5}, "all": true, "max_items": 4,
	}).value)

	if value["returned"] != float64(4) || value["more_available"] != true || len(value["items"].([]any)) != 4 {
		t.Errorf("%v", value)
	}
	if len(api.Requests()) != 1 || api.Requests()[0].Params["limit"] != "5" {
		t.Errorf("requests = %v", api.Requests())
	}
}

func TestAPagedReadSaysWhenThereIsNoMore(t *testing.T) {
	api := fakeapi.New().Reply([]any{map[string]any{"n": 1}, map[string]any{"n": 2}})
	value := tool(t, serverOf(t, api), "newsman_read", map[string]any{
		"operation": "newsletter.all", "params": map[string]any{"list_id": 5}, "all": true,
	}).value

	sameJSON(t, value, `{"items":[{"n":1},{"n":2}],"returned":2,"more_available":false}`)
}

func TestAPagedReadTooLargeForOneResultIsCutBySizeAndSaysMoreIsAvailable(t *testing.T) {
	big := make([]any, 50)
	for n := range big {
		big[n] = map[string]any{"n": n, "text": strings.Repeat("x", 5000)}
	}
	value := object(t, tool(t, serverOf(t, fakeapi.New().Reply(big)), "newsman_read", map[string]any{
		"operation": "newsletter.all", "params": map[string]any{"list_id": 5}, "all": true,
	}).value)

	if len(value["items"].([]any)) >= 15 || value["more_available"] != true || !strings.Contains(value["note"].(string), "cut to fit") {
		t.Fatalf("%v, %v", value["more_available"], value["note"])
	}
}

func TestAPagedReadNeverAsksForLessThanTheSmallestPageTheOperationTakes(t *testing.T) {
	api := fakeapi.New().Reply([]any{})
	tool(t, serverOf(t, api), "newsman_read", map[string]any{
		"operation": "transactional.emailHistory", "params": map[string]any{"list_id": 5, "email": "a@x.ro"},
		"all": true, "max_items": 3,
	})

	if got := fmt.Sprint(api.Last(t).Params["count"]); got != "50" {
		t.Fatalf("count = %s", got)
	}
}

func TestReadReportsAnAPIErrorAsAToolErrorWithTheCode(t *testing.T) {
	a := tool(t, serverOf(t, fakeapi.New().ReplyError(121, "Could not load subscriber")), "newsman_read", map[string]any{
		"operation": "subscriber.getByEmail", "params": map[string]any{"list_id": 5, "email": "a@x.ro"},
	})

	if !a.isError {
		t.Fatal("not an error")
	}
	sameJSON(t, a.value, `{"error":"Could not load subscriber","code":121,"operation":"subscriber.getByEmail"}`)
}

func TestReadReportsAFailureToReachNewsmanAsAToolError(t *testing.T) {
	api := fakeapi.New().Fail(&newsman.TransportError{Message: "connect ECONNREFUSED", Code: "CONNECT", ConnectionFailed: true})
	tools, _ := agent.New(api.Client(t, newsman.WithMaxRetries(0)))
	s, _ := mcp.NewServer(tools)

	a := tool(t, s, "newsman_read", map[string]any{"operation": "list.all"})

	if !a.isError {
		t.Fatal("not an error")
	}
	sameJSON(t, a.value, `{"error":"connect ECONNREFUSED"}`)
}

func TestReadRefusesAnOperationOutsideTheAllowList(t *testing.T) {
	api := fakeapi.New()
	a := tool(t, serverOf(t, api, agent.Allow("subscriber.*")), "newsman_read", map[string]any{"operation": "list.all"})

	if !a.isError || object(t, a.value)["error"] != "list.all is not among the operations this server offers." || len(api.Requests()) != 0 {
		t.Fatalf("%v", a.value)
	}
}

// -- newsman_write --------------------------------------------------------------------------------

func deleteArgs(more ...any) map[string]any {
	args := map[string]any{"operation": "segment.delete", "params": map[string]any{"segment_id": 9}}
	for i := 0; i+1 < len(more); i += 2 {
		args[more[i].(string)] = more[i+1]
	}
	return args
}

func TestWriteRefusesADeleteWithoutConfirmAndExplainsHowToConfirm(t *testing.T) {
	api := fakeapi.New()
	a := tool(t, serverOf(t, api, agent.AllowWrites()), "newsman_write", deleteArgs())

	want := `Not run: segment.delete has the effect "delete" (it removes data, unsubscribes or cancels). Call again with "confirm": true only if the user asked for exactly this.`
	if !a.isError || object(t, a.value)["error"] != want || len(api.Requests()) != 0 {
		t.Fatalf("%v", a.value)
	}
}

func TestADryRunSendsNothingAndShowsWhatWouldBeSent(t *testing.T) {
	api := fakeapi.New()
	a := tool(t, serverOf(t, api, agent.AllowWrites()), "newsman_write", map[string]any{
		"operation": "subscriber.saveSubscribe",
		"params":    map[string]any{"list_id": 5, "email": "a@newsman.dev", "ip": "0.0.0.0"},
		"dry_run":   true,
	})

	if a.isError || len(api.Requests()) != 0 {
		t.Fatal("refused or sent")
	}
	sameJSON(t, a.value, `{"dry_run":true,"sent":false,"operation":"subscriber.saveSubscribe","effect":"write","needs_confirm":false,`+
		`"params":{"list_id":5,"email":"a@newsman.dev","ip":"0.0.0.0","firstname":null,"lastname":null,"props":null}}`)
}

func TestWriteRefusesAReadOperation(t *testing.T) {
	a := tool(t, mcpOf(t, agent.AllowWrites()), "newsman_write", map[string]any{"operation": "list.all"})

	if !a.isError || object(t, a.value)["error"] != "list.all only reads: use newsman_read." {
		t.Fatalf("%v", a.value)
	}
}

func TestWriteWithAFlagThatIsNotABooleanSendsNothing(t *testing.T) {
	cases := []struct {
		flag  string
		value any
		kind  string
	}{
		{"confirm", "true", "string"}, {"confirm", 1, "number"}, {"confirm", nil, "null"},
		{"dry_run", "true", "string"}, {"dry_run", 1, "number"}, {"dry_run", "false", "string"}, {"dry_run", []any{true}, "object"},
	}
	for _, c := range cases {
		api := fakeapi.New()
		a := tool(t, serverOf(t, api, agent.AllowWrites()), "newsman_write", deleteArgs(c.flag, c.value))
		want := fmt.Sprintf(`"%s" must be the JSON value true or false, not %s. Nothing was sent.`, c.flag, c.kind)
		if !a.isError || object(t, a.value)["error"] != want || len(api.Requests()) != 0 {
			t.Errorf("%s=%v: %v", c.flag, c.value, a.value)
		}
	}
}

func TestWriteSendsAConfirmedDelete(t *testing.T) {
	api := fakeapi.New().Reply(true)
	a := tool(t, serverOf(t, api, agent.AllowWrites()), "newsman_write", deleteArgs("confirm", true))

	if a.isError {
		t.Fatal("refused")
	}
	sameJSON(t, a.value, `{"operation":"segment.delete","result":true}`)
	sameJSON(t, api.Last(t).Params, `{"segment_id":9}`)
}

func TestAPlainWriteNeedsNoConfirmationAndFillsTheParametersThatMayBeNull(t *testing.T) {
	api := fakeapi.New().Reply(77)
	value := tool(t, serverOf(t, api, agent.AllowWrites()), "newsman_write", map[string]any{
		"operation": "subscriber.saveSubscribe",
		"params":    map[string]any{"list_id": 5, "email": "a@newsman.dev", "ip": "0.0.0.0"},
	}).value

	sameJSON(t, value, `{"operation":"subscriber.saveSubscribe","result":77}`)
	sameJSON(t, api.Last(t).Params, `{"list_id":5,"email":"a@newsman.dev","ip":"0.0.0.0","firstname":null,"lastname":null,"props":null}`)
}

func TestWriteRefusesAWriteOutsideTheAllowList(t *testing.T) {
	api := fakeapi.New()
	a := tool(t, serverOf(t, api, agent.AllowWrites(), agent.Allow("subscriber.*")), "newsman_write", deleteArgs("confirm", true))

	if !a.isError || !strings.Contains(object(t, a.value)["error"].(string), "is not among the operations this server offers") || len(api.Requests()) != 0 {
		t.Fatalf("%v", a.value)
	}
}
