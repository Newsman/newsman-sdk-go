package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Newsman/newsman-sdk-go/internal/js"
)

// The tool prints JSON the way the other NewsMAN tools do: the keys of an object in the order
// they came, numbers exactly as NewsMAN wrote them, text outside ASCII as it is, and either on
// one line or spread over lines with four spaces of indent.

// member is one key of a JSON object.
type member struct {
	Key   string
	Value any
}

// object is a JSON object that keeps the order of its keys.
type object []member

// get is the value of a key; ok is false when the object has no such key.
func (o object) get(key string) (any, bool) {
	for _, m := range o {
		if m.Key == key {
			return m.Value, true
		}
	}
	return nil, false
}

// obj builds an object from keys and values: obj("a", 1, "b", 2).
func obj(pairs ...any) object {
	out := make(object, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, member{pairs[i].(string), pairs[i+1]})
	}
	return out
}

// parseJSON reads JSON text into object, []any, string, json.Number, bool or nil. It returns an
// error naming the fault when the text is not JSON (NaN and Infinity are not).
func parseJSON(text []byte) (any, error) {
	if !json.Valid(text) {
		var v any
		err := json.Unmarshal(text, &v)
		if err == nil {
			err = errors.New("the text is not JSON")
		}
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(text))
	dec.UseNumber()
	v, err := readValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("more than one JSON value")
	}
	return v, nil
}

func readValue(dec *json.Decoder) (any, error) {
	token, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := token.(type) {
	case json.Delim:
		if t == '[' {
			list := []any{}
			for dec.More() {
				item, err := readValue(dec)
				if err != nil {
					return nil, err
				}
				list = append(list, item)
			}
			_, err := dec.Token()
			return list, err
		}
		o := object{}
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return nil, err
			}
			value, err := readValue(dec)
			if err != nil {
				return nil, err
			}
			o = append(o, member{key.(string), value})
		}
		_, err := dec.Token()
		return o, err
	}
	return token, nil
}

// toOrdered turns any value (a Result, a struct, a map, json.RawMessage) into the values
// parseJSON gives.
func toOrdered(v any) any {
	switch x := v.(type) {
	case nil, string, json.Number, bool, object:
		return x
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = toOrdered(item)
		}
		return out
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make(object, 0, len(x))
		for _, k := range keys {
			out = append(out, member{k, toOrdered(x[k])})
		}
		return out
	case json.RawMessage:
		if len(bytes.TrimSpace(x)) == 0 {
			return nil
		}
		parsed, err := parseJSON(x)
		if err != nil {
			return string(x)
		}
		return parsed
	}
	if text, ok := js.NumberText(v); ok {
		if f, isFloat := v.(float64); isFloat && (math.IsNaN(f) || math.IsInf(f, 0)) {
			return nil
		}
		return json.Number(text)
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.String {
		return rv.String()
	}
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	parsed, err := parseJSON(data)
	if err != nil {
		return string(data)
	}
	return parsed
}

// encode writes a value as JSON: on one line, or spread over lines with four spaces of indent.
func encode(v any, compact bool) string {
	var b strings.Builder
	writeValue(&b, toOrdered(v), compact, "")
	return b.String()
}

func writeValue(b *strings.Builder, v any, compact bool, indent string) {
	inner := indent + "    "
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(x))
	case json.Number:
		b.WriteString(string(x))
	case string:
		writeString(b, x)
	case []any:
		if len(x) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteByte('[')
		for i, item := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			if !compact {
				b.WriteString("\n" + inner)
			}
			writeValue(b, item, compact, inner)
		}
		if !compact {
			b.WriteString("\n" + indent)
		}
		b.WriteByte(']')
	case object:
		if len(x) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteByte('{')
		for i, m := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			if !compact {
				b.WriteString("\n" + inner)
			}
			writeString(b, m.Key)
			b.WriteByte(':')
			if !compact {
				b.WriteByte(' ')
			}
			writeValue(b, m.Value, compact, inner)
		}
		if !compact {
			b.WriteString("\n" + indent)
		}
		b.WriteByte('}')
	default:
		writeValue(b, toOrdered(x), compact, indent)
	}
}

// writeString writes text in quotes, escaping only what JSON requires.
func writeString(b *strings.Builder, s string) {
	const hex = "0123456789abcdef"
	s = strings.ToValidUTF8(s, string(utf8.RuneError))
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			if c < 0x20 {
				b.WriteString(`\u00`)
				b.WriteByte(hex[c>>4])
				b.WriteByte(hex[c&15])
			} else {
				b.WriteByte(c)
			}
		}
	}
	b.WriteByte('"')
}

// sdkValue is a parsed JSON value as a parameter of a call: objects and lists as their JSON
// text, so the order of their keys is kept.
func sdkValue(v any) any {
	switch v.(type) {
	case object, []any:
		return json.RawMessage(encode(v, true))
	}
	return v
}

// plain is a parsed JSON value with its objects as maps, for the importer.
func plain(v any) any {
	switch x := v.(type) {
	case object:
		m := make(map[string]any, len(x))
		for _, member := range x {
			m[member.Key] = plain(member.Value)
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = plain(item)
		}
		return out
	}
	return v
}
