package newsman

// How JavaScript trims text and reads and writes numbers: the NewsMAN SDKs give the same text for
// the same input, whatever the language.

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// isJSSpace is true for what JavaScript's trim() removes: its white space and its line ends.
func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

// trimJSSpace is the text without the white space around it, as JavaScript's trim() gives it.
func trimJSSpace(s string) string { return strings.TrimFunc(s, isJSSpace) }

var (
	jsDecimal = regexp.MustCompile(`^[+-]?(?:[0-9]+\.?[0-9]*|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)
	jsBased   = regexp.MustCompile(`^0(?:[xX][0-9a-fA-F]+|[oO][0-7]+|[bB][01]+)$`)
)

// jsTextNumber is the number a text holds, as JavaScript's Number(text) reads it; false when the
// text is blank or not a finite number.
func jsTextNumber(text string) (float64, bool) {
	v := trimJSSpace(text)
	if jsDecimal.MatchString(v) {
		// A syntax error cannot happen here; out of range gives an infinity (refused) or 0.
		f, _ := strconv.ParseFloat(v, 64)
		return f, !math.IsInf(f, 0)
	}
	if jsBased.MatchString(v) {
		base := map[byte]int{'x': 16, 'o': 8, 'b': 2}[v[1]|0x20]
		n, err := strconv.ParseUint(v[2:], base, 64)
		if err != nil {
			// More digits than 64 bits: the nearest float, as JavaScript reads it.
			f := 0.0
			for _, c := range v[2:] {
				d, _ := strconv.ParseUint(string(c), base, 8)
				f = f*float64(base) + float64(d)
			}
			return f, !math.IsInf(f, 0)
		}
		return float64(n), true
	}
	return 0, false
}

// jsNumberText writes a number as JavaScript does: 1.0 is "1", 1e-7 is "1e-7", 1e21 "1e+21".
func jsNumberText(f float64) string {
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
	sign := ""
	if f < 0 {
		sign, f = "-", -f
	}
	// The shortest digits that read back as the same number, as JavaScript prints them too;
	// only where the decimal point goes differs.
	mantissa, exp, _ := strings.Cut(strconv.FormatFloat(f, 'e', -1, 64), "e")
	digits := strings.Replace(mantissa, ".", "", 1)
	e, _ := strconv.Atoi(exp)
	count, point := len(digits), e+1 // the value is 0.<digits> x 10^point
	var body string
	switch {
	case count <= point && point <= 21:
		body = digits + strings.Repeat("0", point-count)
	case 0 < point && point <= 21:
		body = digits[:point] + "." + digits[point:]
	case -6 < point && point <= 0:
		body = "0." + strings.Repeat("0", -point) + digits
	default:
		power := point - 1
		body = digits[:1]
		if count > 1 {
			body += "." + digits[1:]
		}
		if power >= 0 {
			body += "e+" + strconv.Itoa(power)
		} else {
			body += "e-" + strconv.Itoa(-power)
		}
	}
	return sign + body
}
