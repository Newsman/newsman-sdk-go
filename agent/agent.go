// Package agent gives the NewsMAN API to an AI agent as four tools, for any LLM API that has
// tool calling.
//
// The agent gets a few tools, not one per operation: it lists the operations, reads the
// description of the one it needs, then calls it.
//
//	newsman_list_operations      find operations
//	newsman_describe_operation   parameters, answer and errors of one operation
//	newsman_read                 call an operation that only reads
//	newsman_write                call an operation that changes something (only with writes allowed)
//
// How it is used:
//
//	tools, err := agent.New(client, agent.Allow("list.all", "subscriber.*"))
//
//	tools.Instructions()  // how to work with the tools: put it in the system prompt
//	tools.Definitions()   // name, description, input_schema of each tool: give them to the model
//
//	// For every tool call the model asks for (input is the JSON of its arguments):
//	answer, err := tools.Call(ctx, name, input)
//	var refused *agent.ToolError
//	if errors.As(err, &refused) {
//		answer = map[string]string{"error": refused.Message}
//	} else if err != nil {
//		return err // the context ended, or the rate limiter failed
//	}
//	text, _ := json.Marshal(answer)
//
// Safety: without AllowWrites there is no write tool at all. With it, an operation that sends
// messages or deletes runs only when the agent passes "confirm": true, and "dry_run": true shows
// the request without sending it. Allow narrows the operations the agent can see and call.
//
// The same tools are served over the Model Context Protocol by package mcp.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	newsman "github.com/Newsman/newsman-sdk-go"
)

// The names of the tools.
const (
	ToolListOperations    = "newsman_list_operations"
	ToolDescribeOperation = "newsman_describe_operation"
	ToolRead              = "newsman_read"
	ToolWrite             = "newsman_write"
)

// The limits of what newsman_read returns.
const (
	// DefaultMaxItems is how many items of a list newsman_read returns when max_items is not
	// given.
	DefaultMaxItems = 100
	// MaxMaxItems is the largest max_items.
	MaxMaxItems = 1000
	// MaxResultBytes is about how large, as JSON, a list may be: a longer one is cut, because an
	// agent's client refuses or truncates huge results.
	MaxResultBytes = 60_000
)

// ToolError means a tool call cannot be run: the tool or the operation is unknown or not
// offered, a parameter is wrong or missing, a confirmation is missing. Nothing was sent to
// NewsMAN. Its message is written for the agent: give it back to it.
type ToolError struct {
	Message string
}

// Error is the message, as it is written for the agent.
func (e *ToolError) Error() string { return e.Message }

func refuse(format string, args ...any) error {
	return &ToolError{Message: fmt.Sprintf(format, args...)}
}

// Failure is the answer of a tool when NewsMAN refused the call, could not be reached, or gave
// an answer that cannot be read: the agent reads it and goes on. As JSON it is
// {"error": message, "code": API code, "operation": operation} for an error of NewsMAN and
// {"error": message} otherwise.
type Failure struct {
	// Message is the message of the error.
	Message string
	// Code is the API error code; 0 when the failure is not an error of NewsMAN.
	Code int
	// Operation is the operation NewsMAN refused; "" when the failure is not an error of
	// NewsMAN.
	Operation string
	fromAPI   bool
}

// MarshalJSON writes {"error", "code", "operation"} or {"error"}.
func (f Failure) MarshalJSON() ([]byte, error) {
	if f.fromAPI {
		return marshal(struct {
			Error     string `json:"error"`
			Code      int    `json:"code"`
			Operation string `json:"operation"`
		}{f.Message, f.Code, f.Operation})
	}
	return marshal(struct {
		Error string `json:"error"`
	}{f.Message})
}

// FailureOf is the answer a tool gives for an error of the SDK (*newsman.APIError,
// *TransportError, *InvalidResponseError, *InvalidArgumentError, *ToolError); false for an
// error of another kind.
func FailureOf(err error) (Failure, bool) {
	var (
		api       *newsman.APIError
		transport *newsman.TransportError
		response  *newsman.InvalidResponseError
		argument  *newsman.InvalidArgumentError
		tool      *ToolError
	)
	switch {
	case errors.As(err, &api):
		return Failure{Message: api.Message, Code: api.Code, Operation: api.Operation, fromAPI: true}, true
	case errors.As(err, &transport):
		return Failure{Message: transport.Message}, true
	case errors.As(err, &response):
		return Failure{Message: response.Message}, true
	case errors.As(err, &argument):
		return Failure{Message: argument.Message}, true
	case errors.As(err, &tool):
		return Failure{Message: tool.Message}, true
	}
	return Failure{}, false
}

// PatternMatches is true when an Allow pattern (an operation id, "namespace.*" or "*") covers an
// operation.
//
//	agent.PatternMatches("subscriber.*", "subscriber.getByEmail") // true
func PatternMatches(pattern, operation string) bool {
	if pattern == operation || pattern == "*" {
		return true
	}
	return strings.HasSuffix(pattern, ".*") && strings.HasPrefix(operation, pattern[:len(pattern)-1])
}

// Option changes a setting of New.
type Option func(*Tools)

// AllowWrites offers the write tool. Without it the tools only read.
func AllowWrites() Option { return func(t *Tools) { t.allowWrites = true } }

// Allow offers only the operations these patterns cover: an operation id, or a namespace with a
// star ("subscriber.*"). Blank patterns are left out; without any, every operation is offered.
func Allow(patterns ...string) Option {
	return func(t *Tools) {
		for _, p := range patterns {
			if p = trim(p); p != "" {
				t.allow = append(t.allow, p)
			}
		}
	}
}

// Tools are the four tools over a client. Make them with New. They are safe for use by many
// goroutines at once.
type Tools struct {
	client      *newsman.Client
	allowWrites bool
	allow       []string
}

// New makes the tools; they act on the account of the client.
func New(client *newsman.Client, opts ...Option) (*Tools, error) {
	if client == nil {
		return nil, &newsman.InvalidArgumentError{Message: "The agent tools need a NewsMAN client."}
	}
	t := &Tools{client: client}
	for _, opt := range opts {
		if opt != nil {
			opt(t)
		}
	}
	return t, nil
}

// AllowsWrites is true when the write tool is offered.
func (t *Tools) AllowsWrites() bool { return t.allowWrites }

// HasTool is true for the name of a tool that is offered: the three that read, and
// newsman_write with AllowWrites.
func (t *Tools) HasTool(name string) bool {
	switch name {
	case ToolListOperations, ToolDescribeOperation, ToolRead:
		return true
	case ToolWrite:
		return t.allowWrites
	}
	return false
}

// Offers is true when the Allow patterns cover the operation (always without patterns).
func (t *Tools) Offers(operation string) bool {
	if len(t.allow) == 0 {
		return true
	}
	for _, p := range t.allow {
		if PatternMatches(p, operation) {
			return true
		}
	}
	return false
}

// Instructions say how an agent works with the tools, in words for the agent: put them in the
// system prompt.
func (t *Tools) Instructions() string {
	lists := "ask the user for it."
	if t.Offers("list.all") {
		lists = `get the lists with newsman_read {"operation": "list.all"}.`
	}
	text := "NewsMAN is an email, SMS and WhatsApp marketing service. This server calls the" +
		" NewsMAN API with the account configured on the server; you never need a key." +
		` Operations are named "namespace.method", for example "list.all". Work in three` +
		" steps: newsman_list_operations to find an operation, newsman_describe_operation to" +
		` read its parameters (its "notes" are what the API was seen to do; read them), then` +
		" newsman_read to call it. Most operations need a list_id: " + lists +
		" Every required parameter must be given, with null where a value may be null."
	if len(t.allow) > 0 {
		text += " This server offers only a part of the API: newsman_list_operations shows which" +
			" operations."
	}
	if t.allowWrites {
		return text + " Operations that change something go through newsman_write. They" +
			` act on real people: an "effect" of "send" delivers email, SMS or WhatsApp` +
			` messages, and "delete" removes data or unsubscribes people. Run those only when` +
			` the user asked for exactly that; they need "confirm": true. Use "dry_run": true` +
			" to see a request without sending it."
	}
	return text + " This server is read-only: operations that change something are not available."
}

// Call runs the tool call a model asked for.
//
//	answer, err := tools.Call(ctx, "newsman_read", json.RawMessage(`{"operation": "list.all"}`))
//
// arguments are the arguments the model gave: a map[string]any, newsman.Params, or the JSON
// text of an object (json.RawMessage, []byte, string). Anything else, null included, is read as
// no arguments.
//
// The answer is ready for json.Marshal. When NewsMAN refuses the call, cannot be reached, or
// answers what cannot be read, the answer is a Failure and the error is nil: the model reads it
// and goes on. The error is a *ToolError when the call cannot be run (an unknown tool, operation
// or parameter, a missing parameter or confirmation, an operation that is not offered: nothing
// was sent; give its message to the model), or another error when the context ended while
// waiting or the rate limiter of the client failed.
func (t *Tools) Call(ctx context.Context, name string, arguments any) (any, error) {
	if !t.HasTool(name) {
		return nil, refuse("Unknown tool: %s", name)
	}
	args, err := argumentsOf(arguments)
	if err != nil {
		return nil, err
	}
	var value any
	switch name {
	case ToolListOperations:
		value, err = t.listOperations(args)
	case ToolDescribeOperation:
		value, err = t.describeOperation(args)
	case ToolRead:
		value, err = t.read(ctx, args)
	default:
		value, err = t.write(ctx, args)
	}
	if err == nil {
		return value, nil
	}
	var tool *ToolError
	if errors.As(err, &tool) {
		return nil, err
	}
	if f, ok := FailureOf(err); ok {
		return f, nil
	}
	return nil, err
}

// ListFilter narrows ListOperations. Empty fields do not narrow.
type ListFilter struct {
	// Namespace keeps the operations of this namespace, for example "subscriber".
	Namespace string
	// Search keeps the operations whose name or summary has this text (case is ignored).
	Search string
	// Effect keeps the operations with this effect: read, write, send or delete.
	Effect newsman.Risk
}

// ListOperations is the tool newsman_list_operations: the operations, with a one-line summary
// and their effect. Only the operations Allow offers are listed. It makes no call to NewsMAN.
//
//	list, err := tools.ListOperations(agent.ListFilter{Namespace: "subscriber", Effect: newsman.RiskRead})
//
// The error is a *ToolError when the namespace is not one of the API.
func (t *Tools) ListOperations(filter ListFilter) (OperationList, error) {
	return t.listOperations(map[string]any{
		"namespace": filter.Namespace, "search": filter.Search, "effect": string(filter.Effect),
	})
}

// DescribeOperation is the tool newsman_describe_operation: one operation in full, with the tool
// to call it with. It makes no call to NewsMAN.
//
//	info, err := tools.DescribeOperation("segment.delete")
//	info.CallWith     // "newsman_write"
//	info.NeedsConfirm // true
//
// The error is a *ToolError when the operation is unknown or not among the ones offered.
func (t *Tools) DescribeOperation(operation string) (OperationDescription, error) {
	return t.describeOperation(map[string]any{"operation": operation})
}

// ReadOptions are the options of Read.
type ReadOptions struct {
	// All follows the pages of a paged operation until MaxItems items are read.
	All bool
	// MaxItems is the most items of a list to return: 0 for the default (100), at most 1000.
	MaxItems int
}

// Read is the tool newsman_read: it calls an operation that only reads and returns its answer.
//
//	answer, err := tools.Read(ctx, "subscriber.getByEmail", newsman.Params{"list_id": 1000, "email": "john@example.org"}, agent.ReadOptions{})
//	answer, err := tools.Read(ctx, "newsletter.all", newsman.Params{"list_id": 1000}, agent.ReadOptions{All: true, MaxItems: 300})
//
// A required parameter that may be null is sent as null when it is left out. A long list is cut
// to MaxItems and to about 60,000 characters, and comes as a CutList. The answer and the errors
// are those of Call.
func (t *Tools) Read(ctx context.Context, operation string, params newsman.Params, opts ReadOptions) (any, error) {
	args := map[string]any{"operation": operation, "params": params, "all": opts.All}
	if opts.MaxItems != 0 {
		args["max_items"] = opts.MaxItems
	}
	return t.Call(ctx, ToolRead, args)
}

// WriteOptions are the options of Write.
type WriteOptions struct {
	// Confirm must be true for an operation with the effect "send" or "delete".
	Confirm bool
	// DryRun checks the call and returns the request that would be sent (a DryRun); it sends
	// nothing.
	DryRun bool
}

// Write is the tool newsman_write: it calls an operation that changes something.
//
//	answer, err := tools.Write(ctx, "segment.delete", newsman.Params{"segment_id": 9}, agent.WriteOptions{DryRun: true}) // sends nothing
//	answer, err := tools.Write(ctx, "segment.delete", newsman.Params{"segment_id": 9}, agent.WriteOptions{Confirm: true})
//
// The answer is a WriteResult, a DryRun, or a Failure; the errors are those of Call, and a
// *ToolError when the tools were made without AllowWrites.
func (t *Tools) Write(ctx context.Context, operation string, params newsman.Params, opts WriteOptions) (any, error) {
	return t.Call(ctx, ToolWrite, map[string]any{
		"operation": operation, "params": params, "confirm": opts.Confirm, "dry_run": opts.DryRun,
	})
}

// argumentsOf reads the arguments of a tool call as a map.
func argumentsOf(arguments any) (map[string]any, error) {
	switch a := arguments.(type) {
	case map[string]any:
		return a, nil
	case newsman.Params:
		return map[string]any(a), nil
	case json.RawMessage:
		return decodeArguments(a)
	case []byte:
		return decodeArguments(a)
	case string:
		return decodeArguments([]byte(a))
	}
	return map[string]any{}, nil
}

func decodeArguments(text []byte) (map[string]any, error) {
	if trim(string(text)) == "" {
		return map[string]any{}, nil
	}
	value, ok := decodeJSON(text)
	if !ok {
		return nil, refuse("The arguments are not valid JSON.")
	}
	if m, isMap := value.(map[string]any); isMap {
		return m, nil
	}
	return map[string]any{}, nil
}
