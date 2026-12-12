package cli

import (
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Newsman/newsman-sdk-go"
	"github.com/Newsman/newsman-sdk-go/internal/js"
)

// Turns the values typed on the command line into the parameters of an API operation.
//
// The parameter types come from the operation registry. A value is given as "name=value". Two
// suffixes on the name say how to read the value: "name:json=VALUE" takes it as JSON, exactly
// (the way to send null, a number as text or a nested structure), and "name:file=PATH" takes the
// content of a file as text.

var (
	paramSuffix = regexp.MustCompile(`^((?s).+):(json|file)$`)
	integerText = regexp.MustCompile(`^-?(0|[1-9][0-9]{0,17})$`)
	digitsText  = regexp.MustCompile(`^-?[0-9]+$`)
	wholeText   = regexp.MustCompile(`^[+-]?[0-9]+$`)
)

// maxSafeInteger is the largest whole number JSON readers keep exact (2^53 - 1); a longer id
// travels as text.
const maxSafeInteger = 9007199254740991

// buildParams are the parameters of a call, from what was typed.
//
// pairs are name (with an optional suffix) and value, as typed; base the parameters given as a
// whole (--data), which the pairs override; notNeeded the required parameters that may be left
// out here (the paging ones, with --all). It returns a *UsageError when a parameter is unknown,
// missing or has a value of the wrong kind.
func buildParams(operation string, pairs [][2]string, base object, notNeeded []string) (newsman.Params, error) {
	info, known := newsman.OperationInfo(operation)
	types := map[string]string{}
	var names []string
	for _, p := range info.Params {
		types[p.Name] = p.Types
		names = append(names, p.Name)
	}
	params := newsman.Params{}
	for _, m := range base {
		params[m.Key] = sdkValue(m.Value)
	}

	for _, pair := range pairs {
		typed, value := pair[0], pair[1]
		name, mode := typed, ""
		if m := paramSuffix.FindStringSubmatch(typed); m != nil {
			name, mode = m[1], m[2]
		}
		if _, ok := types[name]; known && !ok {
			underscored := strings.ReplaceAll(name, "-", "_")
			if _, ok := types[underscored]; !ok {
				return nil, usage(unknownParameter(operation, name, names))
			}
			name = underscored
		}

		switch mode {
		case "json":
			v, err := parseJSON([]byte(value))
			if err != nil {
				return nil, usage(fmt.Sprintf("--%s:json is not valid JSON: %s.", name, err))
			}
			params[name] = sdkValue(v)
		case "file":
			text, err := readTextFile(value, name)
			if err != nil {
				return nil, err
			}
			params[name] = text
		default:
			if t, ok := types[name]; ok {
				v, err := convertValue(value, t, name)
				if err != nil {
					return nil, err
				}
				params[name] = v
			} else {
				params[name] = value
			}
		}
	}

	if !known {
		return params, nil
	}
	for name := range params {
		if _, ok := types[name]; !ok {
			return nil, usage(unknownParameter(operation, name, names))
		}
	}

	// A required parameter that may be null is sent as null when it is not given.
	var missing []string
	for _, p := range info.Params {
		if !p.Required {
			continue
		}
		if _, ok := params[p.Name]; ok || slices.Contains(notNeeded, p.Name) {
			continue
		}
		if slices.Contains(strings.Split(p.Types, "|"), "null") {
			params[p.Name] = nil
		} else {
			missing = append(missing, "--"+p.Name)
		}
	}
	if len(missing) > 0 {
		return nil, usage(fmt.Sprintf(`%s needs %s. Run "newsman describe %s".`, operation, strings.Join(missing, ", "), operation))
	}
	return params, nil
}

// readData reads the value of --data: a JSON object, "@path" for a file that holds one, or "-"
// for the standard input.
func readData(value string, readStdin func() (string, error)) (object, error) {
	var text string
	switch {
	case value == "-":
		t, err := readStdin()
		if err != nil {
			return nil, err
		}
		text = t
	case strings.HasPrefix(value, "@"):
		t, err := readTextFile(value[1:], "data")
		if err != nil {
			return nil, err
		}
		text = t
	default:
		text = value
	}
	decoded, err := parseJSON([]byte(text))
	if o, ok := decoded.(object); err == nil && ok {
		return o, nil
	}
	return nil, usage(`--data must be a JSON object: {"name": value, ...}.`)
}

// convertValue reads a typed value as one of the types of the parameter ("integer|string").
func convertValue(value, typeList, name string) (any, error) {
	types := strings.Split(typeList, "|")
	has := func(t string) bool { return slices.Contains(types, t) }

	// An id too long for a number is sent as the text it is.
	if has("integer") && integerText.MatchString(value) {
		if n, err := strconv.ParseInt(value, 10, 64); err == nil && n <= maxSafeInteger && n >= -maxSafeInteger {
			return n, nil
		}
	}
	if has("number") && js.Trim(value) != "" {
		if n, ok := numberOf(value); ok {
			return n, nil
		}
	}
	if has("boolean") && (strings.EqualFold(value, "true") || strings.EqualFold(value, "false")) {
		return strings.EqualFold(value, "true"), nil
	}
	if (has("array") || has("object")) && (strings.HasPrefix(value, "[") || strings.HasPrefix(value, "{")) {
		decoded, err := parseJSON([]byte(value))
		if err != nil {
			if !has("string") {
				return nil, usage(fmt.Sprintf("--%s is not valid JSON: %s.", name, err))
			}
		} else {
			switch decoded.(type) {
			case object, []any:
				return sdkValue(decoded), nil
			}
		}
	}
	if has("string") || (has("integer") && digitsText.MatchString(value)) {
		return value, nil
	}
	if has("null") && (value == "" || strings.EqualFold(value, "null")) {
		return nil, nil
	}

	shown := value
	if utf8.RuneCountInString(value) > 40 {
		shown = firstRunes(value, 40) + "..."
	}
	return nil, usage(fmt.Sprintf(`--%s takes %s; "%s" is not one. A list or an object is written as JSON, for example --%s='[1, 2]'.`,
		name, strings.ReplaceAll(typeList, "|", " or "), shown, name))
}

// numberOf is the number a text holds, as JavaScript's Number(text) reads it; a whole number
// keeps all its digits.
func numberOf(text string) (any, bool) {
	trimmed := js.Trim(text)
	if wholeText.MatchString(trimmed) {
		if i, ok := new(big.Int).SetString(strings.TrimPrefix(trimmed, "+"), 10); ok {
			if i.IsInt64() {
				return i.Int64(), true
			}
			return json.Number(i.String()), true
		}
	}
	return js.FromText(text)
}

func readTextFile(path, name string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", usage(fmt.Sprintf("The file %s given for %s cannot be read.", path, name))
	}
	return strings.ToValidUTF8(string(data), string(utf8.RuneError)), nil
}

func unknownParameter(operation, name string, names []string) string {
	hint := ""
	if near, ok := closest(name, names); ok {
		hint = fmt.Sprintf(` Did you mean "%s"?`, near)
	}
	list := "none"
	if len(names) > 0 {
		list = strings.Join(names, ", ")
	}
	return fmt.Sprintf(`%s has no parameter "%s".%s Its parameters: %s.`, operation, name, hint, list)
}

// closest is the candidate closest to a mistyped word, when one is close enough.
func closest(word string, candidates []string) (string, bool) {
	best, found := "", false
	bestDistance := max(2, utf8.RuneCountInString(word)/3) + 1
	for _, candidate := range candidates {
		if utf8.RuneCountInString(candidate) > 255 || utf8.RuneCountInString(word) > 255 {
			continue
		}
		if d := levenshtein(strings.ToLower(word), strings.ToLower(candidate)); d < bestDistance {
			best, found, bestDistance = candidate, true, d
		}
	}
	return best, found
}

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
