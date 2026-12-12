package tracking

import (
	"bytes"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Newsman/newsman-sdk-go/internal/js"
)

// The values of a script are first turned into a tree that keeps the order of object members,
// then written as JavaScript's JSON.stringify writes them, made safe for a script element.

// object is a JSON object whose members keep their order.
type object struct {
	keys   []string
	values []any
}

// number is the text of a JSON number, already written as JavaScript writes it.
type number string

// null is JSON null.
type null struct{}

const maxDepth = 1000

var (
	timeType           = reflect.TypeOf(time.Time{})
	marshalerType      = reflect.TypeOf((*json.Marshaler)(nil)).Elem()
	textMarshalerType  = reflect.TypeOf((*encoding.TextMarshaler)(nil)).Elem()
	errContainsItself  = errors.New("it contains itself")
	errTooDeep         = errors.New("it is nested too deep")
	errNotValidJSONRaw = errors.New("a json.RawMessage that is not valid JSON")
)

// tree turns a Go value into the tree: nil, bool, number, string, []any or *object.
func tree(v any) (any, error) {
	return toTree(reflect.ValueOf(v), map[uintptr]bool{}, 0)
}

func toTree(v reflect.Value, parents map[uintptr]bool, depth int) (any, error) {
	if depth > maxDepth {
		return nil, errTooDeep
	}
	if !v.IsValid() {
		return null{}, nil
	}
	t := v.Type()
	switch {
	case t == timeType:
		return v.Interface().(time.Time).Format("2006-01-02 15:04:05"), nil
	case t == reflect.TypeOf(json.Number("")):
		text, ok := js.NumberText(v.Interface())
		if !ok {
			return nil, fmt.Errorf("the json.Number %q is not a number", v.String())
		}
		return numberOrNull(text), nil
	case t == reflect.TypeOf(json.RawMessage(nil)):
		return fromJSON(v.Bytes())
	}
	switch v.Kind() {
	case reflect.Interface:
		if v.IsNil() {
			return null{}, nil
		}
		return toTree(v.Elem(), parents, depth+1)
	case reflect.Pointer:
		if v.IsNil() {
			return null{}, nil
		}
		elem := t.Elem()
		pointerOnly := (t.Implements(marshalerType) && !elem.Implements(marshalerType)) ||
			(t.Implements(textMarshalerType) && !elem.Implements(textMarshalerType))
		if !pointerOnly || elem == timeType {
			p := v.Pointer()
			if parents[p] {
				return nil, errContainsItself
			}
			parents[p] = true
			defer delete(parents, p)
			return toTree(v.Elem(), parents, depth+1)
		}
	}
	if t.Implements(marshalerType) {
		raw, err := v.Interface().(json.Marshaler).MarshalJSON()
		if err != nil {
			return nil, err
		}
		return fromJSON(raw)
	}
	if t.Implements(textMarshalerType) {
		text, err := v.Interface().(encoding.TextMarshaler).MarshalText()
		if err != nil {
			return nil, err
		}
		return string(text), nil
	}
	switch v.Kind() {
	case reflect.Bool:
		return v.Bool(), nil
	case reflect.String:
		return v.String(), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return number(strconv.FormatInt(v.Int(), 10)), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return number(strconv.FormatUint(v.Uint(), 10)), nil
	case reflect.Float32, reflect.Float64:
		f := v.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return null{}, nil // as JSON.stringify writes them
		}
		var text string
		if v.Kind() == reflect.Float32 {
			text, _ = js.NumberText(float32(f))
		} else {
			text = js.FormatFloat(f)
		}
		return number(text), nil
	case reflect.Map:
		if v.IsNil() {
			return null{}, nil
		}
		p := v.Pointer()
		if parents[p] {
			return nil, errContainsItself
		}
		parents[p] = true
		defer delete(parents, p)
		o := &object{}
		type member struct {
			key   string
			value reflect.Value
		}
		members := make([]member, 0, v.Len())
		iter := v.MapRange()
		for iter.Next() {
			key, err := keyText(iter.Key())
			if err != nil {
				return nil, err
			}
			members = append(members, member{key, iter.Value()})
		}
		sort.Slice(members, func(i, j int) bool { return members[i].key < members[j].key })
		for _, m := range members {
			value, err := toTree(m.value, parents, depth+1)
			if err != nil {
				return nil, err
			}
			o.keys = append(o.keys, m.key)
			o.values = append(o.values, value)
		}
		return o, nil
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return nil, errors.New("bytes have no JSON form; pass a string")
		}
		if v.Kind() == reflect.Slice {
			if v.IsNil() {
				return null{}, nil
			}
			if v.Len() > 0 {
				p := v.Pointer()
				if parents[p] {
					return nil, errContainsItself
				}
				parents[p] = true
				defer delete(parents, p)
			}
		}
		items := make([]any, v.Len())
		for i := range items {
			item, err := toTree(v.Index(i), parents, depth+1)
			if err != nil {
				return nil, err
			}
			items[i] = item
		}
		return items, nil
	case reflect.Struct:
		// A struct is written as encoding/json writes it: its fields in their order, with
		// their json tags.
		raw, err := json.Marshal(v.Interface())
		if err != nil {
			return nil, err
		}
		return fromJSON(raw)
	}
	return nil, fmt.Errorf("a value of type %s has no JSON form", t)
}

func numberOrNull(text string) any {
	if text == "NaN" || text == "Infinity" || text == "-Infinity" {
		return null{}
	}
	return number(text)
}

func keyText(k reflect.Value) (string, error) {
	switch k.Kind() {
	case reflect.String:
		return k.String(), nil
	case reflect.Bool:
		return strconv.FormatBool(k.Bool()), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(k.Int(), 10), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(k.Uint(), 10), nil
	case reflect.Float32, reflect.Float64:
		return js.FormatFloat(k.Float()), nil
	case reflect.Interface:
		if k.IsNil() {
			return "null", nil
		}
		return keyText(k.Elem())
	}
	return "", fmt.Errorf("a key of type %s has no JSON form", k.Type())
}

// fromJSON reads JSON text into the tree, keeping the order of object members.
func fromJSON(raw []byte) (any, error) {
	if !json.Valid(raw) {
		return nil, errNotValidJSONRaw
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return readValue(dec, 0)
}

func readValue(dec *json.Decoder, depth int) (any, error) {
	if depth > maxDepth {
		return nil, errTooDeep
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		if t == '[' {
			items := []any{}
			for dec.More() {
				item, err := readValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				items = append(items, item)
			}
			_, err := dec.Token()
			return items, err
		}
		o := &object{}
		index := map[string]int{}
		for dec.More() {
			keyTok, err := dec.Token()
			if err != nil {
				return nil, err
			}
			key, _ := keyTok.(string)
			value, err := readValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
			if i, seen := index[key]; seen {
				o.values[i] = value
				continue
			}
			index[key] = len(o.keys)
			o.keys = append(o.keys, key)
			o.values = append(o.values, value)
		}
		_, err := dec.Token()
		return o, err
	case json.Number:
		text, _ := js.NumberText(t)
		return numberOrNull(text), nil
	case nil:
		return null{}, nil
	}
	return tok, nil // bool or string
}

// write writes the tree as compact JSON, safe inside a script element and plain ASCII.
func write(b *strings.Builder, v any) {
	switch t := v.(type) {
	case null:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(t))
	case number:
		b.WriteString(string(t))
	case string:
		writeString(b, t)
	case []any:
		b.WriteByte('[')
		for i, item := range t {
			if i > 0 {
				b.WriteByte(',')
			}
			write(b, item)
		}
		b.WriteByte(']')
	case *object:
		b.WriteByte('{')
		for i, key := range t.keys {
			if i > 0 {
				b.WriteByte(',')
			}
			writeString(b, key)
			b.WriteByte(':')
			write(b, t.values[i])
		}
		b.WriteByte('}')
	}
}

const hexDigits = "0123456789abcdef"

// writeString writes a JSON string as the other NewsMAN SDKs write it: every character outside
// ASCII as \uXXXX (lowercase), the characters that could close the element or a string (< > &
// ' ") as < > & ' ", control characters as their short escapes or
// \u00XX. DEL (0x7f) is left as it is, as JavaScript leaves it. Bytes that are not UTF-8 are
// written as \ufffd.
func writeString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		switch {
		case r == '"':
			b.WriteString(`\u0022`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '<':
			b.WriteString(`\u003C`)
		case r == '>':
			b.WriteString(`\u003E`)
		case r == '&':
			b.WriteString(`\u0026`)
		case r == '\'':
			b.WriteString(`\u0027`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r < 0x20:
			writeEscape(b, r)
		case r < 0x80:
			b.WriteByte(byte(r))
		case r > 0xffff:
			hi, lo := surrogates(r)
			writeEscape(b, hi)
			writeEscape(b, lo)
		default:
			writeEscape(b, r) // utf8.RuneError for bytes that are not UTF-8: \ufffd
		}
	}
	b.WriteByte('"')
}

func writeEscape(b *strings.Builder, r rune) {
	b.WriteString(`\u`)
	b.WriteByte(hexDigits[r>>12&0xf])
	b.WriteByte(hexDigits[r>>8&0xf])
	b.WriteByte(hexDigits[r>>4&0xf])
	b.WriteByte(hexDigits[r&0xf])
}

func surrogates(r rune) (rune, rune) {
	r -= 0x10000
	return 0xd800 + (r>>10)&0x3ff, 0xdc00 + r&0x3ff
}
