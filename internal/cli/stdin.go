package cli

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
)

// Source is where the tool reads what is typed or piped to it.
//
// A source may also be a SecretReader: a line that is not shown while it is typed. Without it a
// secret is read as any other line.
type Source interface {
	// IsTerminal is true when a person is at the keyboard (the input is a terminal).
	IsTerminal() bool
	// ReadLine is the next line, without its line end; io.EOF when the input has ended.
	ReadLine() (string, error)
	// ReadAll is everything that is left.
	ReadAll() (string, error)
}

// SecretReader reads a line that is not shown while it is typed; io.EOF when the input has
// ended.
type SecretReader interface {
	ReadSecret() (string, error)
}

// StreamSource reads lines from a stream, such as os.Stdin. A line is read only when it is asked
// for: nothing is taken from the stream ahead of time, so what follows is still there for the
// next read.
type StreamSource struct {
	r io.Reader
	// Echo switches the echo of the terminal on (true) and off (false), for ReadSecret. nil:
	// the terminal behind the stream, when there is one.
	Echo func(on bool)

	mu       sync.Mutex
	restorer func()
}

// NewStreamSource reads from r. When r has an IsTerminal() bool method it says whether a person
// is at the keyboard; an *os.File is asked the system.
func NewStreamSource(r io.Reader) *StreamSource { return &StreamSource{r: r} }

// IsTerminal is true when a person is at the keyboard.
func (s *StreamSource) IsTerminal() bool {
	switch r := s.r.(type) {
	case interface{ IsTerminal() bool }:
		return r.IsTerminal()
	case *os.File:
		return isTerminalFile(r)
	}
	return false
}

// isTerminalFile is true for a file that is a terminal: a character device other than the null
// device (a program run with "< /dev/null" has no person at the keyboard).
func isTerminalFile(f *os.File) bool {
	info, err := f.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	null, err := os.Stat(os.DevNull)
	return err != nil || !os.SameFile(info, null)
}

// ReadLine is the next line, without "\n" or "\r\n"; io.EOF when the input has ended.
func (s *StreamSource) ReadLine() (string, error) {
	var line []byte
	one := make([]byte, 1)
	for {
		n, err := s.r.Read(one)
		if n == 1 {
			if one[0] == '\n' {
				return strings.TrimSuffix(string(line), "\r"), nil
			}
			line = append(line, one[0])
			continue
		}
		if err == io.EOF {
			if len(line) == 0 {
				return "", io.EOF
			}
			return strings.TrimSuffix(string(line), "\r"), nil
		}
		if err != nil {
			return "", err
		}
	}
}

// ReadAll is everything that is left.
func (s *StreamSource) ReadAll() (string, error) {
	data, err := io.ReadAll(s.r)
	return string(data), err
}

// ReadSecret is a line that is not shown while it is typed. On a terminal the echo is switched
// off while the line is typed, and back on after it, whatever happens; anywhere else it is
// ReadLine.
func (s *StreamSource) ReadSecret() (string, error) {
	if !s.IsTerminal() {
		return s.ReadLine()
	}
	echo := s.Echo
	if echo == nil {
		echo = terminalEcho(s.r)
	}
	if echo == nil {
		// No terminal settings to change: the line is read as it is.
		return s.ReadLine()
	}
	s.mu.Lock()
	s.restorer = func() { echo(true) }
	s.mu.Unlock()
	echo(false)
	defer s.Restore()
	return s.ReadLine()
}

// Restore switches the echo of the terminal back on when a secret is being read: for a program
// stopped with Ctrl+C in the middle of it.
func (s *StreamSource) Restore() {
	s.mu.Lock()
	restore := s.restorer
	s.restorer = nil
	s.mu.Unlock()
	if restore != nil {
		restore()
	}
}

// terminalEcho is what switches the echo of the terminal behind a stream, with the stty
// program; nil where there is no such thing.
func terminalEcho(r io.Reader) func(on bool) {
	file, ok := r.(*os.File)
	if !ok {
		return nil
	}
	if _, err := exec.LookPath("stty"); err != nil {
		return nil
	}
	var saved string
	stty := func(args ...string) (string, error) {
		cmd := exec.Command("stty", args...)
		cmd.Stdin = file
		out, err := cmd.Output()
		return string(bytes.TrimSpace(out)), err
	}
	return func(on bool) {
		if on {
			if saved != "" {
				_, _ = stty(saved)
				saved = ""
			}
			return
		}
		settings, err := stty("-g")
		if err != nil || settings == "" {
			// Not a terminal whose settings can be changed: the line is read as it is.
			return
		}
		if _, err := stty("-echo"); err == nil {
			saved = settings
		}
	}
}

// fixedText is an input with a fixed text.
type fixedText struct {
	rest     string
	terminal bool
}

// TextSource is an input with a fixed text: for tests, and for a program that runs the tool
// itself. terminal says whether the tool takes it as typed by a person.
func TextSource(text string, terminal bool) Source { return &fixedText{rest: text, terminal: terminal} }

func (f *fixedText) IsTerminal() bool { return f.terminal }

func (f *fixedText) ReadLine() (string, error) {
	if f.rest == "" {
		return "", io.EOF
	}
	line, rest, _ := strings.Cut(f.rest, "\n")
	f.rest = rest
	return strings.TrimSuffix(line, "\r"), nil
}

func (f *fixedText) ReadAll() (string, error) {
	rest := f.rest
	f.rest = ""
	return rest, nil
}

// lineReader gives the lines of a source as a stream, one line end after each: what the MCP
// server reads.
type lineReader struct {
	src     Source
	pending []byte
	done    bool
}

func (l *lineReader) Read(p []byte) (int, error) {
	for len(l.pending) == 0 {
		if l.done {
			return 0, io.EOF
		}
		line, err := l.src.ReadLine()
		if err == io.EOF {
			l.done = true
			continue
		}
		if err != nil {
			return 0, err
		}
		l.pending = []byte(line + "\n")
	}
	n := copy(p, l.pending)
	l.pending = l.pending[n:]
	return n, nil
}
