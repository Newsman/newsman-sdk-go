// Package reference describes the operations of the NewsMAN API as data: what each one does, its
// parameters, its answer, its error codes, examples, its rate limit, how it pages, and the notes
// on what the real API was seen to do.
//
// It is what a command line tool prints and what the AI tools of package agent read. It makes no
// call to NewsMAN. The texts of the whole API (about half a megabyte) are read the first time
// they are asked for.
//
//	op, ok := reference.Describe("subscriber.saveSubscribe")
//	ip, _ := op.Params.Get("ip")
//	fmt.Println(op.GoName, ip.Description)
package reference

import (
	"bytes"
	"encoding/json"
	"sync"

	newsman "github.com/Newsman/newsman-sdk-go"
	"github.com/Newsman/newsman-sdk-go/internal/refdata"
)

// Operation is everything known about one operation.
type Operation struct {
	// ID is the API name, "namespace.method".
	ID string `json:"id"`
	// HTTP is the documented HTTP verb, "GET" or "POST".
	HTTP string `json:"http"`
	// GoName is the method on the client, for example "Subscriber.SaveSubscribe".
	GoName string `json:"go"`
	// Effect is what the operation does: read, write, send (makes NewsMAN send messages) or
	// delete.
	Effect      newsman.Risk `json:"effect"`
	Summary     string       `json:"summary"`
	Description string       `json:"description"`
	// Notes are what the API was seen to do, where NewsMAN's reference does not say.
	Notes []string `json:"notes"`
	// Params are the parameters, required ones first. As JSON, an object keyed by name.
	Params Params `json:"params"`
	// Returns describes the answer.
	Returns Returns `json:"returns"`
	// Errors are the error codes the reference lists.
	Errors []ErrorCode `json:"errors"`
	// RateLimit is the limit a call counts against, nil when it counts against none.
	RateLimit *RateLimit `json:"rate_limit"`
	// Paging is how the operation pages, nil when it does not.
	Paging *Paging `json:"paging"`
	// CSV is true when the operation can answer with CSV text.
	CSV bool `json:"csv"`
	// Deprecated is true when NewsMAN marks the operation as deprecated.
	Deprecated bool `json:"deprecated"`
}

// Param is one parameter of an operation.
type Param struct {
	// Name is the API name, for example "list_id".
	Name string `json:"-"`
	// Types are the JSON types the API accepts, joined by "|": "integer|string", "null|string".
	Types string `json:"types"`
	// Required is true when NewsMAN requires the parameter (it may still accept null: see
	// Types).
	Required bool `json:"required"`
	// Description is the text of the reference.
	Description string `json:"description"`
	// Example is the JSON of the example of the reference, nil when there is none.
	Example json.RawMessage `json:"example,omitempty"`
}

// Params are the parameters of an operation, in the order of the API (required ones first).
type Params []Param

// Get finds a parameter by its API name.
func (p Params) Get(name string) (Param, bool) {
	for _, param := range p {
		if param.Name == name {
			return param, true
		}
	}
	return Param{}, false
}

// Names are the API names of the parameters, in order.
func (p Params) Names() []string {
	names := make([]string, len(p))
	for i, param := range p {
		names[i] = param.Name
	}
	return names
}

// MarshalJSON writes the parameters as one object keyed by name, in their order.
func (p Params) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, param := range p {
		if i > 0 {
			b.WriteByte(',')
		}
		name, err := json.Marshal(param.Name)
		if err != nil {
			return nil, err
		}
		value, err := json.Marshal(param)
		if err != nil {
			return nil, err
		}
		b.Write(name)
		b.WriteByte(':')
		b.Write(value)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// Returns describes the answer of an operation.
type Returns struct {
	// Types is the JSON type of the answer, "unknown" when the reference does not say.
	Types       string `json:"types"`
	Description string `json:"description"`
	// Example is the JSON of the example answer, nil when there is none.
	Example json.RawMessage `json:"example,omitempty"`
}

// ErrorCode is one error the reference lists for an operation.
type ErrorCode struct {
	Code        int    `json:"code"`
	Message     string `json:"message"`
	Description string `json:"description"`
}

// RateLimit is the rate limit a call counts against. Operations that share a limit have the same
// Bucket ("account" for the limit of all operations together).
type RateLimit struct {
	Bucket  string `json:"bucket"`
	Calls   int    `json:"calls"`
	Seconds int    `json:"seconds"`
}

// Paging is how an operation pages (see newsman.PagingInfo).
type Paging struct {
	// Style is "page", "offset" or "before".
	Style         string `json:"style"`
	PositionParam string `json:"position_param"`
	SizeParam     string `json:"size_param"`
	First         int    `json:"first"`
	DefaultSize   int    `json:"default_size"`
	MinSize       int    `json:"min_size"`
	MaxSize       int    `json:"max_size"`
	// ItemsKey is the key of the items in the answer, nil when the answer is the list itself.
	ItemsKey *string `json:"items_key"`
}

type docParam struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Example     json.RawMessage `json:"example"`
}

type docEntry struct {
	ID          string      `json:"id"`
	Summary     string      `json:"summary"`
	Description string      `json:"description"`
	Params      []docParam  `json:"params"`
	Returns     *Returns    `json:"returns"`
	Errors      []ErrorCode `json:"errors"`
	CSV         bool        `json:"csv"`
	Deprecated  bool        `json:"deprecated"`
}

var docs = sync.OnceValue(func() map[string]*docEntry {
	var list []*docEntry
	if err := json.Unmarshal(refdata.DocsJSON, &list); err != nil {
		// The file is generated and embedded: it cannot be broken in a built SDK.
		panic("newsman/reference: the embedded docs.json cannot be read: " + err.Error())
	}
	byID := make(map[string]*docEntry, len(list))
	for _, d := range list {
		byID[d.ID] = d
	}
	return byID
})

// Summary is the one-line summary of an operation; "" for an operation this version does not
// know.
func Summary(operation string) string {
	if d := docs()[operation]; d != nil {
		return d.Summary
	}
	return ""
}

// Describe is everything known about one operation; false for an operation this version does not
// know. The result is the caller's own: changing it changes nothing else.
func Describe(operation string) (Operation, bool) {
	info, ok := newsman.OperationInfo(operation)
	if !ok {
		return Operation{}, false
	}
	doc := docs()[operation]
	if doc == nil {
		doc = &docEntry{}
	}
	paramDocs := make(map[string]docParam, len(doc.Params))
	for _, p := range doc.Params {
		paramDocs[p.Name] = p
	}

	op := Operation{
		ID:          operation,
		HTTP:        info.HTTPMethod,
		GoName:      info.GoName,
		Effect:      info.Risk,
		Summary:     doc.Summary,
		Description: doc.Description,
		Notes:       Notes(operation),
		Params:      Params{},
		Returns:     Returns{Types: "unknown"},
		Errors:      append([]ErrorCode{}, doc.Errors...),
		CSV:         doc.CSV,
		Deprecated:  doc.Deprecated,
	}
	for _, p := range info.Params {
		d := paramDocs[p.Name]
		op.Params = append(op.Params, Param{
			Name:        p.Name,
			Types:       p.Types,
			Required:    p.Required,
			Description: d.Description,
			Example:     clone(d.Example),
		})
	}
	if doc.Returns != nil {
		op.Returns = Returns{Types: doc.Returns.Types, Description: doc.Returns.Description, Example: clone(doc.Returns.Example)}
	}
	if limit := info.RateLimit; limit != nil {
		op.RateLimit = &RateLimit{Bucket: limit.Bucket, Calls: limit.Calls, Seconds: limit.Seconds}
	}
	if p, ok := newsman.PagingInfo(operation); ok {
		op.Paging = &Paging{
			Style:         string(p.Style),
			PositionParam: p.PositionParam,
			SizeParam:     p.SizeParam,
			First:         p.First,
			DefaultSize:   p.DefaultSize,
			MinSize:       p.MinSize,
			MaxSize:       p.MaxSize,
		}
		if p.ItemsKey != "" {
			key := p.ItemsKey
			op.Paging.ItemsKey = &key
		}
	}
	return op, true
}

func clone(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	return append(json.RawMessage{}, raw...)
}
