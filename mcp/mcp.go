// Package mcp is a Model Context Protocol server over a pair of streams (the "stdio" transport):
// one JSON-RPC message per line in, one per line out. It lets an AI agent explore the NewsMAN
// API and call it, with the four tools of package agent:
//
//	newsman_list_operations      find operations
//	newsman_describe_operation   parameters, answer and errors of one operation
//	newsman_read                 call an operation that only reads
//	newsman_write                call an operation that changes something (only with writes allowed)
//
// Safety: without agent.AllowWrites there is no write tool at all. With it, an operation that
// sends messages or deletes runs only when the agent passes "confirm": true, and "dry_run": true
// shows the request without sending it. agent.Allow narrows the operations the agent can see and
// call.
//
// It is what the command "newsman mcp [--allow-writes] [--allow=PATTERN ...]" runs. In a program
// of your own:
//
//	tools, err := agent.New(client, agent.Allow("list.all", "subscriber.*"))
//	if err != nil {
//		return err
//	}
//	return mcp.Serve(ctx, tools, os.Stdin, os.Stdout) // serves until the input ends
//
// The streams carry UTF-8; every character is written as itself.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	newsman "github.com/Newsman/newsman-sdk-go"
	"github.com/Newsman/newsman-sdk-go/agent"
)

// ProtocolVersions are the versions of the protocol the server speaks, newest first.
func ProtocolVersions() []string { return []string{"2025-06-18", "2025-03-26", "2024-11-05"} }

// The JSON-RPC error codes the server answers with.
const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603
)

// Server answers the messages of an agent. Make one with NewServer; it is safe for use by many
// goroutines at once.
type Server struct {
	tools *agent.Tools
}

// NewServer is a server of the tools (see agent.New for read-only mode and the Allow patterns).
func NewServer(tools *agent.Tools) (*Server, error) {
	if tools == nil {
		return nil, &newsman.InvalidArgumentError{Message: "The MCP server needs the agent tools (agent.New)."}
	}
	return &Server{tools: tools}, nil
}

// Serve answers the messages read from in, writing the answers to out, until the input ends.
//
//	err := mcp.Serve(ctx, tools, os.Stdin, os.Stdout)
//
// See Server.Serve.
func Serve(ctx context.Context, tools *agent.Tools, in io.Reader, out io.Writer) error {
	s, err := NewServer(tools)
	if err != nil {
		return err
	}
	return s.Serve(ctx, in, out)
}

// Serve reads one message per line from in and writes each answer on one line to out. Blank
// lines are skipped. When out has a Flush method (a *bufio.Writer) it is called after each
// answer, so the agent is not kept waiting.
//
// It returns nil when the input ends, the error of a failed read or write, or the context's
// error when the context ends: it is checked between two messages, since a read that waits
// cannot be stopped without leaving a goroutine behind.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	reader := bufio.NewReader(in)
	flusher, _ := out.(interface{ Flush() error })
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 && len(bytes.TrimFunc(line, isSpace)) > 0 {
			if response := s.Handle(ctx, line); response != nil {
				if _, err := out.Write(append(response, '\n')); err != nil {
					return err
				}
				if flusher != nil {
					if err := flusher.Flush(); err != nil {
						return err
					}
				}
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return e.Message }

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// Handle answers one JSON-RPC message.
//
//	s.Handle(ctx, []byte(`{"jsonrpc":"2.0","id":7,"method":"ping"}`))
//	// {"jsonrpc":"2.0","id":7,"result":{}}
//
// It returns the answer as JSON on one line, without the line end; nil when the message is a
// notification, which gets no answer. A bad message or a failed call is an answer too.
func (s *Server) Handle(ctx context.Context, message []byte) []byte {
	request, ok := decodeObject(message)
	if !ok {
		if _, isJSON := decodeJSON(message); !isJSON {
			return errorLine(nil, CodeParseError, "Parse error")
		}
		return errorLine(nil, CodeInvalidRequest, "Invalid request")
	}
	method, isText := request.values["method"].(string)
	id, idOK := idOf(request)
	if !isText || !idOK {
		return errorLine(nil, CodeInvalidRequest, "Invalid request")
	}
	_, hasID := request.values["id"]
	notification := !hasID
	params, _ := request.values["params"].(map[string]any)
	if params == nil {
		params = map[string]any{}
	}

	result, err := s.dispatch(ctx, method, params)
	if notification {
		return nil
	}
	if err != nil {
		var re *rpcError
		if errors.As(err, &re) {
			return errorLine(id, re.Code, re.Message)
		}
		return errorLine(id, CodeInternalError, fmt.Sprintf("Internal error: %T", err))
	}
	return line(response{JSONRPC: "2.0", ID: id, Result: result})
}

type serverInfo struct {
	Name    string `json:"name"`
	Title   string `json:"title"`
	Version string `json:"version"`
}

type initializeResult struct {
	ProtocolVersion string `json:"protocolVersion"`
	Capabilities    struct {
		Tools struct {
			ListChanged bool `json:"listChanged"`
		} `json:"tools"`
	} `json:"capabilities"`
	ServerInfo   serverInfo `json:"serverInfo"`
	Instructions string     `json:"instructions"`
}

func (s *Server) dispatch(ctx context.Context, method string, params map[string]any) (any, error) {
	switch {
	case method == "initialize":
		r := initializeResult{
			ProtocolVersion: ProtocolVersions()[0],
			ServerInfo:      serverInfo{Name: "newsman", Title: "NewsMAN", Version: newsman.Version},
			Instructions:    s.tools.Instructions(),
		}
		if asked, ok := params["protocolVersion"].(string); ok && slices.Contains(ProtocolVersions(), asked) {
			r.ProtocolVersion = asked
		}
		return r, nil
	case method == "ping":
		return struct{}{}, nil
	case method == "tools/list":
		return map[string]any{"tools": s.tools.Specs()}, nil
	case method == "tools/call":
		name, ok := params["name"].(string)
		if !ok {
			return nil, &rpcError{CodeInvalidParams, "Invalid params: the tool name is missing"}
		}
		return s.callTool(ctx, name, params["arguments"])
	case strings.HasPrefix(method, "notifications/"):
		return struct{}{}, nil
	}
	return nil, &rpcError{CodeMethodNotFound, "Method not found: " + method}
}

type content struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type toolResult struct {
	Content []content `json:"content"`
	IsError bool      `json:"isError,omitempty"`
}

func (s *Server) callTool(ctx context.Context, name string, arguments any) (any, error) {
	if !s.tools.HasTool(name) {
		return nil, &rpcError{CodeInvalidParams, "Unknown tool: " + name}
	}
	args, _ := arguments.(map[string]any)
	if args == nil {
		args = map[string]any{}
	}
	value, err := s.tools.Call(ctx, name, args)
	if err != nil {
		// A call that cannot be run is reported to the agent as the result of the tool.
		f, ok := agent.FailureOf(err)
		if !ok {
			return nil, err
		}
		value = f
	}
	_, failed := value.(agent.Failure)
	text, err := encode(value)
	if err != nil {
		return nil, err
	}
	return toolResult{Content: []content{{Type: "text", Text: string(text)}}, IsError: failed}, nil
}

// request is a decoded JSON-RPC message: its values, and the JSON of each member.
type request struct {
	values map[string]any
	raw    map[string]json.RawMessage
}

func decodeObject(message []byte) (request, bool) {
	value, ok := decodeJSON(message)
	if !ok {
		return request{}, false
	}
	values, isObject := value.(map[string]any)
	if !isObject {
		return request{}, false
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(message, &raw) != nil {
		return request{}, false
	}
	return request{values: values, raw: raw}, true
}

var wholeNumber = regexp.MustCompile(`^-?[0-9]+$`)

// idOf is the id of a request as it is written back: a text as it was sent, a whole number
// without decimals, null when it is null or missing. False for an id of another kind.
func idOf(r request) (json.RawMessage, bool) {
	switch v := r.values["id"].(type) {
	case nil:
		return nil, true
	case string:
		// The text is written back as it came, escapes included (half a surrogate pair stays
		// "\ud83d", which Go's strings cannot hold).
		return bytes.TrimSpace(r.raw["id"]), true
	case json.Number:
		if wholeNumber.MatchString(string(v)) {
			return json.RawMessage(v), true
		}
		f, err := strconv.ParseFloat(string(v), 64)
		if err != nil || math.IsInf(f, 0) || f != math.Trunc(f) {
			return nil, false
		}
		return json.RawMessage(strconv.FormatFloat(f, 'f', -1, 64)), true
	}
	return nil, false
}

func errorLine(id json.RawMessage, code int, message string) []byte {
	return line(response{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: message}})
}

func line(r response) []byte {
	if r.ID == nil {
		r.ID = json.RawMessage("null")
	}
	text, err := encode(r)
	if err != nil {
		// Only a value that is not JSON fails to be written; the answers of the tools always are.
		text, _ = encode(response{JSONRPC: "2.0", ID: r.ID, Error: &rpcError{CodeInternalError, "Internal error: the answer cannot be written as JSON"}})
	}
	return text
}

// encode writes a value as JSON on one line with every character as itself (no < for "<").
func encode(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

func decodeJSON(text []byte) (any, bool) {
	dec := json.NewDecoder(bytes.NewReader(text))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	if _, err := dec.Token(); err == nil {
		return nil, false
	}
	return v, true
}

// isSpace is the white space JavaScript's trim() removes (line ends, no-break spaces and the byte
// order mark too): a line of only these is blank.
func isSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}
