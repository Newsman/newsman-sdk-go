package agent

import (
	"encoding/json"
	"fmt"
	"strings"

	newsman "github.com/Newsman/newsman-sdk-go"
)

// Definition is one tool as it is described to a model. The JSON keys are the ones the Anthropic
// API takes; for an API that names them differently (OpenAI: "parameters"), build its entries
// from these.
type Definition struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// InputSchema is the JSON Schema of the arguments.
	InputSchema json.RawMessage `json:"input_schema"`
}

// Spec is one tool as the Model Context Protocol lists it.
type Spec struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description"`
	// InputSchema is the JSON Schema of the arguments.
	InputSchema json.RawMessage `json:"inputSchema"`
	Annotations Annotations     `json:"annotations"`
}

// Annotations tell an agent what a tool does (the hints of the Model Context Protocol).
type Annotations struct {
	ReadOnlyHint    bool  `json:"readOnlyHint"`
	DestructiveHint *bool `json:"destructiveHint,omitempty"`
	IdempotentHint  *bool `json:"idempotentHint,omitempty"`
	OpenWorldHint   bool  `json:"openWorldHint"`
}

// Definitions are the tools to give to the model: name, description and the JSON Schema of the
// arguments. The write tool is among them only with AllowWrites. Each call returns new values.
func (t *Tools) Definitions() []Definition {
	specs := t.Specs()
	out := make([]Definition, len(specs))
	for i, s := range specs {
		out[i] = Definition{Name: s.Name, Description: s.Description, InputSchema: s.InputSchema}
	}
	return out
}

// Specs are the tools as the Model Context Protocol lists them (tools/list): with a title and
// annotations. The write tool is among them only with AllowWrites. Each call returns new values.
func (t *Tools) Specs() []Spec {
	operation := `{"type":"string","description":"The operation, as \"namespace.method\", for example \"subscriber.getByEmail\"."}`
	params := `{"type":"object","description":"The parameters of the operation, by their API names` +
		` (see newsman_describe_operation).","additionalProperties":true}`
	no, yes := false, true

	specs := []Spec{
		{
			Name:  ToolListOperations,
			Title: "List NewsMAN API operations",
			Description: "Lists the operations of the NewsMAN API with a one-line summary and their" +
				" effect (read, write, send, delete). Narrow the list with a namespace or" +
				" with a search text. Namespaces: " + strings.Join(newsman.Namespaces(), ", ") + ".",
			InputSchema: schema(`{"type":"object","properties":{` +
				`"namespace":{"type":"string","description":"Only the operations of this namespace, for example \"subscriber\"."},` +
				`"search":{"type":"string","description":"Only the operations whose name or summary has this text."},` +
				`"effect":{"type":"string","enum":["read","write","send","delete"],"description":"Only the operations with this effect."}` +
				`},"additionalProperties":false}`),
			Annotations: Annotations{ReadOnlyHint: true, OpenWorldHint: false},
		},
		{
			Name:  ToolDescribeOperation,
			Title: "Describe a NewsMAN API operation",
			Description: "Shows one operation in full: what it does, each parameter with its type and" +
				" whether it is required, the answer, the error codes, the rate limit and" +
				" whether it is paged. Read it before calling an operation.",
			InputSchema: schema(`{"type":"object","properties":{"operation":` + operation +
				`},"required":["operation"],"additionalProperties":false}`),
			Annotations: Annotations{ReadOnlyHint: true, OpenWorldHint: false},
		},
		{
			Name:  ToolRead,
			Title: "Read from NewsMAN",
			Description: `Calls a NewsMAN API operation that only reads data (effect "read") and` +
				" returns its answer as JSON. A long list is cut to max_items and to about" +
				fmt.Sprintf(" %d,000 characters; a cut list comes as", MaxResultBytes/1000) +
				` {"items", "returned", "in_answer" or "more_available", "note"}, where` +
				" in_answer is how many items NewsMAN returned in all (to count, ask with" +
				` "max_items": 1). For a paged operation, "all": true follows the pages.`,
			InputSchema: schema(`{"type":"object","properties":{"operation":` + operation + `,"params":` + params + `,` +
				`"all":{"type":"boolean","description":"For a paged operation: follow the pages until max_items items are read."},` +
				fmt.Sprintf(`"max_items":{"type":"integer","minimum":1,"maximum":%d,"description":"The most items of a list to return. Default %d."}`, MaxMaxItems, DefaultMaxItems) +
				`},"required":["operation"],"additionalProperties":false}`),
			Annotations: Annotations{ReadOnlyHint: true, OpenWorldHint: true},
		},
	}
	if t.allowWrites {
		specs = append(specs, Spec{
			Name:  ToolWrite,
			Title: "Change data in NewsMAN",
			Description: "Calls a NewsMAN API operation that changes something. It acts on a real" +
				` account and real people. An operation with effect "send" (delivers` +
				` messages) or "delete" (removes, unsubscribes, cancels) runs only with` +
				` "confirm": true: set it only when the user asked for exactly this` +
				` action. "dry_run": true returns the request that would be sent and` +
				" sends nothing.",
			InputSchema: schema(`{"type":"object","properties":{"operation":` + operation + `,"params":` + params + `,` +
				`"confirm":{"type":"boolean","description":"Required as true for an operation with effect \"send\" or \"delete\"."},` +
				`"dry_run":{"type":"boolean","description":"Check the call and show the request; send nothing."}` +
				`},"required":["operation"],"additionalProperties":false}`),
			Annotations: Annotations{ReadOnlyHint: false, DestructiveHint: &yes, IdempotentHint: &no, OpenWorldHint: true},
		})
	}
	return specs
}

func schema(text string) json.RawMessage {
	if !json.Valid([]byte(text)) {
		panic("agent: a tool schema is not valid JSON: " + text)
	}
	return json.RawMessage(text)
}
