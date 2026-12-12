package cli

import (
	"encoding/json"
	"io"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Newsman/newsman-sdk-go/internal/js"
)

var (
	controlChars = regexp.MustCompile(`[\x00-\x1f\x7f]+`)
	lineEnd      = regexp.MustCompile(`\r\n|\r|\n`)
	shellSafe    = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)
)

// output writes the results to the standard output and the messages to the standard error.
type output struct {
	stdout io.Writer
	stderr io.Writer
	// quiet: print no notes, only results and errors.
	quiet bool
}

// write writes a result.
func (o *output) write(text string) { _, _ = io.WriteString(o.stdout, text) }

func (o *output) line(text string) { o.write(text + "\n") }

// note writes a note for the person at the keyboard. Left out with --quiet.
func (o *output) note(text string) {
	if !o.quiet {
		_, _ = io.WriteString(o.stderr, text+"\n")
	}
}

func (o *output) error(text string) { _, _ = io.WriteString(o.stderr, text+"\n") }

func (o *output) json(value any, compact bool) { o.line(encode(value, compact)) }

// table writes rows as an aligned table.
func (o *output) table(headers []string, rows [][]string) {
	every := append([][]string{headers}, rows...)
	widths := map[int]int{}
	for _, row := range every {
		for column, value := range row {
			widths[column] = max(widths[column], utf8.RuneCountInString(value))
		}
	}
	last := len(headers) - 1
	for _, row := range every {
		var b strings.Builder
		for column, value := range row {
			b.WriteString(value)
			if column != last {
				b.WriteString(strings.Repeat(" ", widths[column]-utf8.RuneCountInString(value)+2))
			}
		}
		o.line(strings.TrimRightFunc(b.String(), unicode.IsSpace))
	}
}

// cell makes a value of an API answer safe to print on a terminal, on one line.
func cell(value any) string {
	var text string
	switch v := value.(type) {
	case bool:
		if v {
			return "true"
		}
		return "false"
	case nil:
		return ""
	case string:
		text = v
	default:
		if n, ok := js.NumberText(v); ok {
			text = n
		} else if _, isNumber := v.(json.Number); isNumber {
			text = string(v.(json.Number))
		} else {
			text = encode(v, true)
		}
	}
	return controlChars.ReplaceAllString(text, " ")
}

// wrap breaks a text into lines of about 100 characters, each starting with the indent.
func wrap(text, indent string) string {
	limit := max(40, 100-utf8.RuneCountInString(indent))
	var paragraphs []string
	for _, paragraph := range lineEnd.Split(js.Trim(text), -1) {
		var lines []string
		current := ""
		for _, word := range strings.Split(cell(paragraph), " ") {
			if current != "" && utf8.RuneCountInString(current)+1+utf8.RuneCountInString(word) > limit {
				lines = append(lines, current)
				current = word
			} else if current == "" {
				current = word
			} else {
				current += " " + word
			}
		}
		lines = append(lines, current)
		paragraphs = append(paragraphs, indent+strings.Join(lines, "\n"+indent))
	}
	return strings.Join(paragraphs, "\n")
}

// shellQuote is a value as it is typed in a shell: in single quotes when it needs them.
func shellQuote(value string) string {
	if shellSafe.MatchString(value) {
		return value
	}
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// runes are the first n characters of a text.
func firstRunes(text string, n int) string {
	r := []rune(text)
	if len(r) <= n {
		return text
	}
	return string(r[:n])
}
