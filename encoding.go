package newsman

// How the parameters of a call become what goes on the wire.
//
// NewsMAN passes every top-level scalar parameter through a JSON decode step, whatever the
// channel: the text "1e3" arrives as the number 1000 and the text "null" as null. For a
// parameter the API types as text only, a value that would be changed that way is sent
// JSON-encoded once more, so that the decode step gives back the original text.

import (
	"bytes"
	"encoding/json"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// dateTimeLayout is how a time.Time is written: NewsMAN's dates have no time zone.
const dateTimeLayout = "2006-01-02 15:04:05"

// Parameters NewsMAN does not pass through the JSON decode step.
var textProtectionExempt = map[string]bool{"ip": true, "telephone": true, "phone": true}

// namedParam is one parameter in the order it is written.
type namedParam struct {
	name  string
	value any
}

// orderParams puts the parameters in the registry's order (required first), then the ones the
// registry does not know, sorted, so the bytes sent are always the same.
func orderParams(operation string, params Params) []namedParam {
	out := make([]namedParam, 0, len(params))
	seen := make(map[string]bool, len(params))
	if entry := registry[operation]; entry != nil {
		for _, p := range entry.params {
			if v, ok := params[p.name]; ok {
				out = append(out, namedParam{p.name, v})
				seen[p.name] = true
			}
		}
	}
	var rest []string
	for name := range params {
		if !seen[name] {
			rest = append(rest, name)
		}
	}
	sort.Strings(rest)
	for _, name := range rest {
		out = append(out, namedParam{name, params[name]})
	}
	return out
}

// protectText protects the text values the server would change.
func protectText(params []namedParam, types map[string]string) ([]namedParam, error) {
	propName, _ := lookup(params, "prop_name").(string)
	out := make([]namedParam, len(params))
	copy(out, params)
	for i, p := range params {
		s, ok := p.value.(string)
		if !ok || s == "" {
			continue
		}
		if t := types[p.name]; t != "string" && t != "null|string" {
			continue
		}
		if textProtectionExempt[p.name] || (p.name == "prop_value" && textProtectionExempt[propName]) {
			continue
		}
		if json.Valid([]byte(s)) {
			text, err := toJSON(s)
			if err != nil {
				return nil, err
			}
			out[i].value = text
		}
	}
	return out, nil
}

func lookup(params []namedParam, name string) any {
	for _, p := range params {
		if p.name == name {
			return p.value
		}
	}
	return nil
}

// toQueryString writes the parameters as a query string, percent-encoded as RFC 3986 says.
func toQueryString(params []namedParam) (string, error) {
	var b strings.Builder
	for i, p := range params {
		var text string
		switch v := p.value.(type) {
		case nil:
			text = "null"
		case bool:
			text = strconv.FormatBool(v)
		case string:
			if !utf8.ValidString(v) {
				return "", invalidArgument("The parameter %s cannot be sent: it is not valid UTF-8 text.", p.name)
			}
			text = v
		case time.Time:
			// A date is text for NewsMAN: "2026-12-08 09:05:07", with no quotes.
			text = v.Format(dateTimeLayout)
		default:
			// Numbers, and the structured values NewsMAN wants JSON-encoded in the query string.
			j, err := toJSON(v)
			if err != nil {
				return "", err
			}
			text = j
		}
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(percentEncode(p.name))
		b.WriteByte('=')
		b.WriteString(percentEncode(text))
	}
	return b.String(), nil
}

// percentEncode encodes everything except letters, digits and "-", "_", ".", "~".
func percentEncode(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&15])
	}
	return b.String()
}

// toJSONObject writes the parameters as one JSON object, in their order.
func toJSONObject(params []namedParam) ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, p := range params {
		if i > 0 {
			b.WriteByte(',')
		}
		if err := writeJSON(&b, p.name); err != nil {
			return nil, err
		}
		b.WriteByte(':')
		if err := writeJSON(&b, p.value); err != nil {
			return nil, err
		}
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// toJSON is compact JSON, the same text the other NewsMAN SDKs send (no HTML escaping).
func toJSON(v any) (string, error) {
	var b bytes.Buffer
	if err := writeJSON(&b, v); err != nil {
		return "", err
	}
	return b.String(), nil
}

// writeJSON writes v as compact JSON. time.Time is written as "2006-01-02 15:04:05" at any
// depth; text that is not valid UTF-8, NaN and the infinities are refused.
func writeJSON(b *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
		return nil
	case string:
		if !utf8.ValidString(x) {
			return invalidArgument("The parameters cannot be sent: a value is not valid UTF-8 text.")
		}
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return invalidArgument("The parameters cannot be encoded as JSON: %v is not a number JSON can hold.", x)
		}
	case float32:
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return invalidArgument("The parameters cannot be encoded as JSON: %v is not a number JSON can hold.", x)
		}
	case time.Time:
		v = x.Format(dateTimeLayout)
	case []any:
		b.WriteByte('[')
		for i, item := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := writeJSON(b, item); err != nil {
				return err
			}
		}
		b.WriteByte(']')
		return nil
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := writeJSON(b, k); err != nil {
				return err
			}
			b.WriteByte(':')
			if err := writeJSON(b, x[k]); err != nil {
				return err
			}
		}
		b.WriteByte('}')
		return nil
	case Params:
		return writeJSON(b, map[string]any(x))
	case json.RawMessage:
		if !json.Valid(x) {
			return invalidArgument("The parameters cannot be encoded as JSON: a json.RawMessage is not valid JSON.")
		}
		return json.Compact(b, x)
	}
	if rv := reflect.ValueOf(v); rv.Kind() == reflect.Map || rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array {
		if rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() == reflect.Uint8 {
			return invalidArgument("The parameters cannot be encoded as JSON: pass text, not []byte.")
		}
		if rv.Kind() != reflect.Map || rv.Type().Key().Kind() == reflect.String {
			if converted, ok := plainContainer(rv); ok {
				return writeJSON(b, converted)
			}
		}
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return invalidArgument("The parameters cannot be encoded as JSON: %v.", err)
	}
	b.Write(bytes.TrimRight(out.Bytes(), "\n"))
	return nil
}

// plainContainer turns a typed slice or string-keyed map ([]string, map[string]int, ...) into
// []any / map[string]any, so time.Time inside it is written the same way.
func plainContainer(rv reflect.Value) (any, bool) {
	if rv.Kind() != reflect.Array && rv.IsNil() {
		return nil, true
	}
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		out := make([]any, rv.Len())
		for i := range out {
			out[i] = rv.Index(i).Interface()
		}
		return out, true
	case reflect.Map:
		out := make(map[string]any, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			out[iter.Key().String()] = iter.Value().Interface()
		}
		return out, true
	}
	return nil, false
}

// scalarText is the text of a scalar of the error envelope.
func scalarText(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case bool:
		return strconv.FormatBool(x), true
	case json.Number:
		if f, err := x.Float64(); err == nil && f == math.Trunc(f) && math.Abs(f) < 1e18 {
			return strconv.FormatInt(int64(f), 10), true
		}
		return x.String(), true
	}
	return "", false
}
