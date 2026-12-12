// Package js reads and writes numbers and trims text the way JavaScript does, so that the
// sub-packages of the SDK give the same text as the other NewsMAN SDKs for the same input.
// It also reads form and query strings leniently, as the other SDKs do.
package js

import (
	"crypto/subtle"
	"encoding/json"
	"math"
	"math/big"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// isSpace is what JavaScript's trim() removes: its white space and its line ends.
func isSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

// Trim is the text without the white space around it, as JavaScript's trim() gives it.
func Trim(s string) string { return strings.TrimFunc(s, isSpace) }

// FormatFloat writes a number as JavaScript writes it: 1.0 is "1", 1e-07 is "1e-7", 1e21 is
// "1e+21", NaN is "NaN".
func FormatFloat(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case f == 0:
		return "0"
	}
	return formatDigits(strconv.FormatFloat(f, 'e', -1, 64))
}

// formatDigits places the point of a number written as "d.ddde±XX" as JavaScript does.
func formatDigits(e string) string {
	sign := ""
	if e[0] == '-' {
		sign, e = "-", e[1:]
	}
	mantissa, exp, _ := strings.Cut(e, "e")
	power, _ := strconv.Atoi(exp)
	digits := strings.TrimRight(strings.Replace(mantissa, ".", "", 1), "0")
	if digits == "" {
		return "0"
	}
	count := len(digits)
	point := power + 1 // the value is 0.<digits> x 10^point
	var body string
	switch {
	case count <= point && point <= 21:
		body = digits + strings.Repeat("0", point-count)
	case 0 < point && point <= 21:
		body = digits[:point] + "." + digits[point:]
	case -6 < point && point <= 0:
		body = "0." + strings.Repeat("0", -point) + digits
	default:
		p := point - 1
		body = digits[:1]
		if count > 1 {
			body += "." + digits[1:]
		}
		if p >= 0 {
			body += "e+" + strconv.Itoa(p)
		} else {
			body += "e-" + strconv.Itoa(-p)
		}
	}
	return sign + body
}

var wholeNumber = regexp.MustCompile(`^-?[0-9]+$`)

// NumberText is a number of any Go numeric type, or a json.Number, written as JavaScript writes
// it; a whole number (an integer type, or a json.Number without a point or an exponent) with
// all its digits. ok is false for anything that is not a number (a bool is not one).
func NumberText(v any) (text string, ok bool) {
	switch n := v.(type) {
	case int:
		return strconv.FormatInt(int64(n), 10), true
	case int8:
		return strconv.FormatInt(int64(n), 10), true
	case int16:
		return strconv.FormatInt(int64(n), 10), true
	case int32:
		return strconv.FormatInt(int64(n), 10), true
	case int64:
		return strconv.FormatInt(n, 10), true
	case uint:
		return strconv.FormatUint(uint64(n), 10), true
	case uint8:
		return strconv.FormatUint(uint64(n), 10), true
	case uint16:
		return strconv.FormatUint(uint64(n), 10), true
	case uint32:
		return strconv.FormatUint(uint64(n), 10), true
	case uint64:
		return strconv.FormatUint(n, 10), true
	case float32:
		f := float64(n)
		if math.IsNaN(f) || math.IsInf(f, 0) || f == 0 {
			return FormatFloat(f), true
		}
		return formatDigits(strconv.FormatFloat(f, 'e', -1, 32)), true
	case float64:
		return FormatFloat(n), true
	case json.Number:
		s := string(n)
		if wholeNumber.MatchString(s) {
			i, ok := new(big.Int).SetString(s, 10)
			if ok {
				return i.String(), true
			}
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil && !isRange(err) {
			return "", false
		}
		return FormatFloat(f), true
	}
	return "", false
}

// Float is a number of any Go numeric type, or a json.Number, as a float64. ok is false for
// anything that is not a number.
func Float(v any) (f float64, ok bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int8:
		return float64(n), true
	case int16:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint8:
		return float64(n), true
	case uint16:
		return float64(n), true
	case uint32:
		return float64(n), true
	case uint64:
		return float64(n), true
	case float32:
		return float64(n), true
	case float64:
		return n, true
	case json.Number:
		f, err := strconv.ParseFloat(string(n), 64)
		if err != nil && !isRange(err) {
			return 0, false
		}
		return f, true
	}
	return 0, false
}

func isRange(err error) bool {
	ne, ok := err.(*strconv.NumError)
	return ok && ne.Err == strconv.ErrRange
}

var (
	decimalText = regexp.MustCompile(`^[+-]?(?:[0-9]+\.?[0-9]*|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)
	basedText   = regexp.MustCompile(`^0(?:[xX][0-9a-fA-F]+|[oO][0-7]+|[bB][01]+)$`)
)

// FromText is the number a text holds, as JavaScript's Number(text) reads it. ok is false when
// the text is not a finite number; blank text is not a number here.
func FromText(s string) (f float64, ok bool) {
	v := Trim(s)
	if decimalText.MatchString(v) {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
			return 0, false
		}
		return f, true
	}
	if basedText.MatchString(v) {
		i, ok := new(big.Int).SetString(v, 0)
		if !ok {
			return 0, false
		}
		f, _ := new(big.Float).SetInt(i).Float64()
		if math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	}
	return 0, false
}

// EqualSecret compares two texts in a time that does not depend on where they differ. An empty
// expected text never matches.
func EqualSecret(expected, given string) bool {
	if expected == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(given)) == 1
}

// Pair is one name and value of a form or a query string.
type Pair struct{ Name, Value string }

// ParseQuery reads a query string or a form body as the other SDKs do: pairs split on "&",
// "+" is a space, a "%" not followed by two hexadecimal digits stays as it is, a name without
// "=" has an empty value, and empty pieces are skipped. The pairs keep their order.
func ParseQuery(query string) []Pair {
	var pairs []Pair
	for _, piece := range strings.Split(query, "&") {
		if piece == "" {
			continue
		}
		name, value, _ := strings.Cut(piece, "=")
		pairs = append(pairs, Pair{Name: unescape(name), Value: unescape(value)})
	}
	return pairs
}

func unescape(s string) string {
	s = strings.ReplaceAll(s, "+", " ")
	if !strings.Contains(s, "%") {
		return s
	}
	var b []byte
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if v, err := url.PathUnescape(s[i : i+3]); err == nil {
				b = append(b, v...)
				i += 2
				continue
			}
		}
		b = append(b, s[i])
	}
	return strings.ToValidUTF8(string(b), string(utf8.RuneError))
}
