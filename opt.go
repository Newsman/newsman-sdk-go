package newsman

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Params are the parameters of a call by their API names, for Call, CallCSV and Paginate.
// A nil value is sent as null; a parameter that is left out is not sent.
type Params map[string]any

// Opt is an optional parameter: its zero value is "not sent". Value(v) sends v, Null[T]() sends
// null.
//
//	newsman.SubscriberSaveSubscribeParams{
//		ListID:    12345,
//		Email:     "ana@example.org",
//		Firstname: newsman.Value("Ana"),
//		IP:        "203.0.113.7",
//	}
//
// A parameter NewsMAN requires but accepts as null (Firstname above) is sent as null when it is
// left unset.
type Opt[T any] struct {
	value T
	state uint8 // 0: not sent, 1: value, 2: null
}

// Value is an optional parameter that is sent with the value v.
func Value[T any](v T) Opt[T] { return Opt[T]{value: v, state: 1} }

// Null is an optional parameter that is sent as null.
func Null[T any]() Opt[T] { return Opt[T]{state: 2} }

// Any is Value for a parameter of several JSON types (an Opt[any]):
// newsman.Any(12345) or newsman.Any("12345").
func Any(v any) Opt[any] { return Opt[any]{value: v, state: 1} }

// IsSet is true when the parameter is sent (with a value or as null).
func (o Opt[T]) IsSet() bool { return o.state != 0 }

// IsNull is true when the parameter is sent as null.
func (o Opt[T]) IsNull() bool { return o.state == 2 }

// Get returns the value and true when a value is set.
func (o Opt[T]) Get() (T, bool) { return o.value, o.state == 1 }

func (o Opt[T]) addTo(params Params, name string) {
	switch o.state {
	case 1:
		params[name] = o.value
	case 2:
		params[name] = nil
	}
}

func (o Opt[T]) String() string {
	switch o.state {
	case 1:
		return fmt.Sprint(o.value)
	case 2:
		return "null"
	}
	return "<not set>"
}

// Result is one answer of the API: the JSON NewsMAN sent, undecoded.
//
//	var lists []struct {
//		ListID   json.Number `json:"list_id"`
//		ListName string      `json:"list_name"`
//	}
//	err := result.Decode(&lists)
//
// Numbers are kept exact: Value gives json.Number for them.
type Result struct {
	raw []byte
}

// NewResult wraps JSON text as a Result (for tests and mocks).
func NewResult(raw []byte) Result { return Result{raw: raw} }

// Raw is the JSON text of the answer.
func (r Result) Raw() json.RawMessage { return json.RawMessage(r.raw) }

// Decode decodes the answer into v, as json.Unmarshal does, with numbers as json.Number where v
// holds an interface.
func (r Result) Decode(v any) error {
	dec := json.NewDecoder(bytes.NewReader(r.raw))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("newsman: the answer cannot be decoded into %T: %w", v, err)
	}
	return nil
}

// Value is the answer decoded into Go values: map[string]any, []any, string, json.Number, bool
// or nil.
func (r Result) Value() any {
	var v any
	if r.Decode(&v) != nil {
		return nil
	}
	return v
}

// Map is the answer as an object, or nil when it is not one.
func (r Result) Map() map[string]any {
	m, _ := r.Value().(map[string]any)
	return m
}

// List is the answer as a list, or nil when it is not one.
func (r Result) List() []any {
	l, _ := r.Value().([]any)
	return l
}

// IsNull is true when the answer is null (or empty).
func (r Result) IsNull() bool {
	t := bytes.TrimSpace(r.raw)
	return len(t) == 0 || string(t) == "null"
}

// Bool is the answer as a bool: true, or the text "true" or "1", or a number other than 0.
func (r Result) Bool() bool {
	switch v := r.Value().(type) {
	case bool:
		return v
	case string:
		return v == "true" || v == "1"
	case json.Number:
		f, err := v.Float64()
		return err == nil && f != 0
	}
	return false
}

// Int is the answer as an integer. NewsMAN sends ids as numbers or as text: both are read.
func (r Result) Int() (int64, error) {
	switch v := r.Value().(type) {
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return i, nil
		}
	case string:
		if i, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
			return i, nil
		}
	}
	return 0, fmt.Errorf("newsman: the answer is not an integer: %s", excerpt(r.raw))
}

// String is the answer as text: the text itself for a JSON string, the JSON otherwise.
func (r Result) String() string {
	if v, ok := r.Value().(string); ok {
		return v
	}
	return string(bytes.TrimSpace(r.raw))
}

// MarshalJSON writes the answer as it came.
func (r Result) MarshalJSON() ([]byte, error) {
	if len(bytes.TrimSpace(r.raw)) == 0 {
		return []byte("null"), nil
	}
	return r.raw, nil
}

// UnmarshalJSON keeps the JSON as it is.
func (r *Result) UnmarshalJSON(data []byte) error {
	r.raw = append([]byte(nil), data...)
	return nil
}
