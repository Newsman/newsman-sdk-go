package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"iter"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Newsman/newsman-sdk-go/internal/js"
)

// Reads the subscribers of a file given to "newsman import".

// filePiece is the bytes read from a CSV file at a time.
const filePiece = 65536

var standardColumns = []string{"email", "firstname", "lastname", "ip"}

var csvLineEnd = regexp.MustCompile(`[\r\n]`)

// fileCounters are counted while a file is read.
type fileCounters struct {
	// read: the rows handed over.
	read int
	// skipped: the rows left out for having no email.
	skipped int
}

// subscribersFromFile reads the subscribers of a CSV, JSON Lines or JSON file, one at a time. The
// extension says what the file holds (.json, .jsonl, .ndjson, anything else is CSV). A file that
// does not hold subscribers gives a *UsageError while it is read.
func subscribersFromFile(path string, counters *fileCounters) iter.Seq2[map[string]any, error] {
	switch strings.ToLower(strings.TrimPrefix(filepath.Ext(path), ".")) {
	case "json":
		return fromJSON(path, counters)
	case "jsonl", "ndjson":
		return fromJSONLines(path, counters)
	}
	return fromCSV(path, counters)
}

func hasEmail(row any) (map[string]any, bool) {
	o, ok := row.(object)
	if !ok {
		return nil, false
	}
	email, _ := o.get("email")
	text, ok := email.(string)
	if !ok || js.Trim(text) == "" {
		return nil, false
	}
	return plain(o).(map[string]any), true
}

func fromJSON(path string, counters *fileCounters) iter.Seq2[map[string]any, error] {
	return func(yield func(map[string]any, error) bool) {
		var decoded any
		if data, err := os.ReadFile(path); err == nil {
			decoded, _ = parseJSON([]byte(strings.ToValidUTF8(string(data), string(utf8.RuneError))))
		}
		var rows []any
		switch d := decoded.(type) {
		case []any:
			rows = d
		case object:
			for _, m := range d {
				rows = append(rows, m.Value)
			}
		default:
			yield(nil, usage(fmt.Sprintf("The file %s is not a JSON list of subscribers.", path)))
			return
		}
		for _, row := range rows {
			if subscriber, ok := hasEmail(row); ok {
				counters.read++
				if !yield(subscriber, nil) {
					return
				}
			} else {
				counters.skipped++
			}
		}
	}
}

func fromJSONLines(path string, counters *fileCounters) iter.Seq2[map[string]any, error] {
	return func(yield func(map[string]any, error) bool) {
		file, err := os.Open(path)
		if err != nil {
			yield(nil, err)
			return
		}
		defer file.Close()
		reader := bufio.NewReader(file)
		for lineNumber := 1; ; lineNumber++ {
			line, readErr := reader.ReadString('\n')
			if readErr != nil && readErr != io.EOF {
				yield(nil, readErr)
				return
			}
			if line == "" && readErr == io.EOF {
				return
			}
			line = strings.ToValidUTF8(line, string(utf8.RuneError))
			if js.Trim(line) != "" {
				row, _ := parseJSON([]byte(line))
				switch row.(type) {
				case object, []any:
				default:
					yield(nil, usage(fmt.Sprintf("Line %d of %s is not a JSON object.", lineNumber, path)))
					return
				}
				if subscriber, ok := hasEmail(row); ok {
					counters.read++
					if !yield(subscriber, nil) {
						return
					}
				} else {
					counters.skipped++
				}
			}
			if readErr == io.EOF {
				return
			}
		}
	}
}

// errStop ends the reading of a CSV file when the importer asks for no more rows.
var errStop = errors.New("stop")

// fromCSV reads a CSV file. A byte order mark is skipped; the separator is the one the header
// line uses most.
func fromCSV(path string, counters *fileCounters) iter.Seq2[map[string]any, error] {
	return func(yield func(map[string]any, error) bool) {
		var parser *csvParser
		var columns []string

		rowsOf := func(rows [][]string) error {
			for _, cells := range rows {
				if columns == nil {
					columns = make([]string, len(cells))
					for i, c := range cells {
						columns[i] = columnName(c)
					}
					if !containsString(columns, "email") {
						return usage(fmt.Sprintf(`The first line of %s must name the columns, and one of them must be "email".`, path))
					}
					continue
				}
				row := map[string]any{}
				for i, value := range cells {
					if i < len(columns) && columns[i] != "" && value != "" {
						row[columns[i]] = value
					}
				}
				email, _ := row["email"].(string)
				email = js.Trim(email)
				if email == "" {
					counters.skipped++
					continue
				}
				row["email"] = email
				counters.read++
				if !yield(row, nil) {
					return errStop
				}
			}
			return nil
		}
		fail := func(err error) {
			if err != errStop {
				yield(nil, err)
			}
		}

		file, err := os.Open(path)
		if err != nil {
			yield(nil, err)
			return
		}
		defer file.Close()
		pending := ""
		first := true
		var carry []byte
		buffer := make([]byte, filePiece)
		for {
			n, readErr := file.Read(buffer)
			if readErr != nil && readErr != io.EOF {
				yield(nil, readErr)
				return
			}
			piece := append(carry, buffer[:n]...)
			carry = nil
			if readErr != io.EOF {
				// A character cut in two at the end of the piece waits for the next piece.
				cut := completeUTF8(piece)
				carry = append([]byte(nil), piece[cut:]...)
				piece = piece[:cut]
			}
			text := strings.ToValidUTF8(string(piece), string(utf8.RuneError))
			if first && text != "" {
				first = false
				text = strings.TrimPrefix(text, "\ufeff")
			}
			if text != "" {
				if parser == nil {
					// The separator is chosen from the whole first line.
					pending += text
					if end := csvLineEnd.FindStringIndex(pending); end != nil {
						parser = &csvParser{separator: separatorOf(pending[:end[0]])}
						text, pending = pending, ""
					}
				}
				if parser != nil {
					if err := rowsOf(parser.push(text)); err != nil {
						fail(err)
						return
					}
				}
			}
			if readErr == io.EOF {
				break
			}
		}

		if parser == nil {
			if pending == "" {
				yield(nil, usage(fmt.Sprintf("The file %s is empty.", path)))
				return
			}
			parser = &csvParser{separator: separatorOf(pending)}
			if err := rowsOf(parser.push(pending)); err != nil {
				fail(err)
				return
			}
		}
		if err := rowsOf(parser.end()); err != nil {
			fail(err)
			return
		}
		if columns == nil {
			yield(nil, usage(fmt.Sprintf("The file %s is empty.", path)))
		}
	}
}

// completeUTF8 is where the last whole UTF-8 character of b ends.
func completeUTF8(b []byte) int {
	for back := 1; back <= 3 && back <= len(b); back++ {
		c := b[len(b)-back]
		if c < 0x80 {
			return len(b)
		}
		if c >= 0xc0 {
			// The first byte of a character: is the character whole?
			if utf8.FullRune(b[len(b)-back:]) {
				return len(b)
			}
			return len(b) - back
		}
	}
	return len(b)
}

func columnName(cell string) string {
	name := js.Trim(cell)
	if lower := strings.ToLower(name); containsString(standardColumns, lower) {
		return lower
	}
	return name
}

func separatorOf(headerLine string) byte {
	separator := ","
	for _, candidate := range []string{";", "\t"} {
		if strings.Count(headerLine, candidate) > strings.Count(headerLine, separator) {
			separator = candidate
		}
	}
	return separator[0]
}

func containsString(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

// csvParser reads CSV text given in pieces. Fields in double quotes may hold separators, line
// breaks and doubled quotes; empty lines are skipped. push gives the rows a piece of text
// completed, end the last row when the text does not end with a line break.
type csvParser struct {
	separator byte
	row       []string
	field     strings.Builder
	// quoted: inside a quoted field.
	quoted bool
	// quotePending: a quote was seen inside a quoted field; the next character says whether it
	// closes the field.
	quotePending bool
	// wasQuoted: the field under way was opened with a quote (so an empty one still counts).
	wasQuoted           bool
	afterCarriageReturn bool
	// rowOpen: a separator was seen in the row (so a row that ends on one has its last, empty
	// field).
	rowOpen bool
}

func (p *csvParser) push(text string) [][]string {
	var rows [][]string
	specials := "\"\r\n" + string(p.separator)
	position, length := 0, len(text)

	for position < length {
		if p.quoted {
			if !p.quotePending {
				// Everything up to the next quote belongs to the field.
				quote := strings.IndexByte(text[position:], '"')
				if quote == -1 {
					p.field.WriteString(text[position:])
					break
				}
				p.field.WriteString(text[position : position+quote])
				p.quotePending = true
				position += quote + 1
				continue
			}
			p.quotePending = false
			if text[position] == '"' {
				p.field.WriteByte('"')
				position++
				continue
			}
			p.quoted = false
			// The quote closed the field: the character is read as any other, below.
		}

		found := strings.IndexAny(text[position:], specials)
		end := length
		if found >= 0 {
			end = position + found
		}
		if end > position {
			// Plain characters, up to the next one that means something.
			p.field.WriteString(text[position:end])
			p.afterCarriageReturn = false
			position = end
			if found < 0 {
				break
			}
		}

		char := text[position]
		position++
		afterCR := p.afterCarriageReturn
		p.afterCarriageReturn = false
		switch char {
		case '"':
			if p.field.Len() == 0 && !p.wasQuoted {
				p.quoted = true
				p.wasQuoted = true
			} else {
				p.field.WriteByte(char)
			}
		case p.separator:
			p.row = append(p.row, p.field.String())
			p.field.Reset()
			p.wasQuoted = false
			p.rowOpen = true
		case '\n':
			if !afterCR {
				rows = p.endRow(rows)
			}
		case '\r':
			rows = p.endRow(rows)
			p.afterCarriageReturn = true
		}
	}
	return rows
}

// end is the last row, when the text does not end with a line break.
func (p *csvParser) end() [][]string {
	p.quoted = false
	p.quotePending = false
	return p.endRow(nil)
}

func (p *csvParser) endRow(rows [][]string) [][]string {
	if p.rowOpen || p.field.Len() > 0 || p.wasQuoted {
		rows = append(rows, append(p.row, p.field.String()))
	}
	p.row = nil
	p.field.Reset()
	p.wasQuoted = false
	p.rowOpen = false
	return rows
}
