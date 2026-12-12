package agent

import (
	"bytes"
	"encoding/json"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// decodeJSON reads one JSON value, numbers as json.Number; false when the text is not exactly
// one JSON value.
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

// decodeAnswer is an answer of NewsMAN as Go values, with null in place of every number that
// does not fit a float64 (1e999): an agent's client could not read it.
func decodeAnswer(raw json.RawMessage) any {
	v, ok := decodeJSON(raw)
	if !ok {
		return nil
	}
	return finite(v)
}

// finite is the value with null in place of every number that is not finite.
func finite(v any) any {
	switch x := v.(type) {
	case json.Number:
		f, err := strconv.ParseFloat(string(x), 64)
		if err != nil && (math.IsInf(f, 0) || math.IsNaN(f)) {
			return nil
		}
		return x
	case float64:
		if math.IsInf(x, 0) || math.IsNaN(x) {
			return nil
		}
		return x
	case map[string]any:
		for k, item := range x {
			x[k] = finite(item)
		}
		return x
	case []any:
		for i, item := range x {
			x[i] = finite(item)
		}
		return x
	}
	return v
}

// marshal writes JSON on one line with every character as itself (no < for "<").
func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

// jsonText is a value as JSON; "null" for a value that cannot be written.
func jsonText(v any) []byte {
	data, err := marshal(v)
	if err != nil {
		return []byte("null")
	}
	return data
}

func text(v any) string {
	s, _ := v.(string)
	return s
}

// jsonType is what JSON calls the kind of a value that is not a boolean.
func jsonType(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case json.Number, float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return "number"
	}
	return "object"
}

var (
	wholeNumber   = regexp.MustCompile(`^[+-]?[0-9]+$`)
	decimalNumber = regexp.MustCompile(`^[+-]?(?:[0-9]+\.?[0-9]*|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)
	basedNumber   = regexp.MustCompile(`^0(?:[xX][0-9a-fA-F]+|[oO][0-7]+|[bB][01]+)$`)
)

// maxItemsOf is the item limit an agent asked for, within what is allowed. Some clients send it
// as text; what is not a finite number gives the default.
func maxItemsOf(asked any) int {
	switch x := asked.(type) {
	case int:
		return clampItems(big.NewInt(int64(x)))
	case int64:
		return clampItems(big.NewInt(x))
	case int32:
		return clampItems(big.NewInt(int64(x)))
	case float64:
		return clampFloat(x)
	case float32:
		return clampFloat(float64(x))
	case json.Number:
		// A whole number is read with all its digits, so a huge one is the largest limit.
		if wholeNumber.MatchString(string(x)) {
			n, _ := new(big.Int).SetString(string(x), 10)
			return clampItems(n)
		}
		f, err := strconv.ParseFloat(string(x), 64)
		if err != nil && !math.IsInf(f, 0) {
			return DefaultMaxItems
		}
		return clampFloat(f)
	case string:
		return clampNumberText(trim(x))
	}
	return DefaultMaxItems
}

// clampNumberText reads a text as JavaScript's Number() does; blank text is not a number.
func clampNumberText(s string) int {
	switch {
	case wholeNumber.MatchString(s):
		n, _ := new(big.Int).SetString(strings.TrimPrefix(s, "+"), 10)
		return clampItems(n)
	case decimalNumber.MatchString(s):
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return DefaultMaxItems
		}
		return clampFloat(f)
	case basedNumber.MatchString(s):
		n, ok := new(big.Int).SetString(s, 0)
		if !ok {
			return DefaultMaxItems
		}
		return clampItems(n)
	}
	return DefaultMaxItems
}

func clampFloat(f float64) int {
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return DefaultMaxItems
	}
	n, _ := big.NewFloat(math.Trunc(f)).Int(nil)
	return clampItems(n)
}

func clampItems(n *big.Int) int {
	if n == nil {
		return DefaultMaxItems
	}
	switch {
	case n.Cmp(big.NewInt(1)) < 0:
		return 1
	case n.Cmp(big.NewInt(MaxMaxItems)) > 0:
		return MaxMaxItems
	}
	return int(n.Int64())
}

// isSpace is the white space JavaScript's trim() removes: Python's and Node's SDKs trim the
// same.
func isSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

func trim(s string) string { return strings.TrimFunc(s, isSpace) }

// levenshtein is how many single-character changes turn one text into the other.
func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	previous := make([]int, len(rb)+1)
	for j := range previous {
		previous[j] = j
	}
	current := make([]int, len(rb)+1)
	for i := 1; i <= len(ra); i++ {
		current[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			current[j] = min(previous[j]+1, current[j-1]+1, previous[j-1]+cost)
		}
		previous, current = current, previous
	}
	return previous[len(rb)]
}
