package cli

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Where the tool reads what is typed or piped to it.

// fakeTerminal stands in for the standard input of a terminal.
type fakeTerminal struct{ io.Reader }

func (fakeTerminal) IsTerminal() bool { return true }

// echo stands in for the terminal settings: it records the echo being switched off and on.
type echo struct{ switched []bool }

func (e *echo) set(on bool) { e.switched = append(e.switched, on) }

// failing is a stream whose read fails.
type failing struct {
	err      error
	terminal bool
}

func (f failing) Read([]byte) (int, error) { return 0, f.err }
func (f failing) IsTerminal() bool         { return f.terminal }

func readLine(t *testing.T, s Source) (string, error) {
	t.Helper()
	return s.ReadLine()
}

// -- StreamSource --

func TestReadsLinesWhateverTheirLineEndsAndEOFAtTheEnd(t *testing.T) {
	source := NewStreamSource(strings.NewReader("first\nsecond\r\nlast"))

	for _, want := range []string{"first", "second", "last"} {
		line, err := readLine(t, source)
		equal(t, err, nil)
		equal(t, line, want)
	}
	for range 2 {
		_, err := readLine(t, source)
		equal(t, err, io.EOF)
	}
}

func TestReadsAnEmptyLineAsAnEmptyTextNotAsTheEnd(t *testing.T) {
	source := NewStreamSource(strings.NewReader("\nnext\n"))

	line, err := readLine(t, source)
	equal(t, line, "")
	equal(t, err, nil)
	line, _ = readLine(t, source)
	equal(t, line, "next")
	_, err = readLine(t, source)
	equal(t, err, io.EOF)
}

func TestTakesNoMoreFromTheStreamThanTheLineAskedFor(t *testing.T) {
	stream := strings.NewReader("a\nb\n")
	source := NewStreamSource(stream)
	readLine(t, source)

	rest, _ := io.ReadAll(stream)
	equal(t, string(rest), "b\n")
}

func TestReadsEverythingThatIsLeft(t *testing.T) {
	source := NewStreamSource(strings.NewReader("one\ntwo\nthree"))
	readLine(t, source)

	rest, err := source.ReadAll()
	equal(t, err, nil)
	equal(t, rest, "two\nthree")
}

func TestSaysWhetherAPersonIsAtTheKeyboard(t *testing.T) {
	equal(t, NewStreamSource(fakeTerminal{strings.NewReader("")}).IsTerminal(), true)
	equal(t, NewStreamSource(strings.NewReader("")).IsTerminal(), false)

	closed, err := os.Create(filepath.Join(t.TempDir(), "closed"))
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	equal(t, NewStreamSource(closed).IsTerminal(), false)

	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	equal(t, NewStreamSource(null).IsTerminal(), false)

	file, err := os.Create(filepath.Join(t.TempDir(), "file"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	equal(t, NewStreamSource(file).IsTerminal(), false)
}

func TestReadsASecretWithTheEchoOffAndPutsTheTerminalBackAsItWas(t *testing.T) {
	e := &echo{}
	source := NewStreamSource(fakeTerminal{strings.NewReader("123-abc\nnext\n")})
	source.Echo = e.set

	secret, err := source.ReadSecret()
	equal(t, err, nil)
	equal(t, secret, "123-abc")
	sameJSON(t, e.switched, []bool{false, true})
	line, _ := source.ReadLine()
	equal(t, line, "next")
}

func TestGivesNothingForASecretThatWasGivenUpAndStillPutsTheTerminalBack(t *testing.T) {
	// Ctrl+D: the input ends.
	e := &echo{}
	source := NewStreamSource(fakeTerminal{strings.NewReader("")})
	source.Echo = e.set
	_, err := source.ReadSecret()
	equal(t, err, io.EOF)
	sameJSON(t, e.switched, []bool{false, true})

	// The read fails (a program stopped with Ctrl+C restores the terminal with Restore).
	e = &echo{}
	broken := errors.New("interrupted")
	source = NewStreamSource(failing{err: broken, terminal: true})
	source.Echo = e.set
	_, err = source.ReadSecret()
	equal(t, err, broken)
	sameJSON(t, e.switched, []bool{false, true})
}

func TestRestorePutsTheTerminalBackOnlyWhileASecretIsBeingRead(t *testing.T) {
	// Not in the other tools' tests: Go restores the terminal from Main when Ctrl+C is pressed.
	e := &echo{}
	source := NewStreamSource(fakeTerminal{strings.NewReader("x\n")})
	source.Echo = e.set
	source.Restore()
	equal(t, len(e.switched), 0)
	source.ReadSecret()
	source.Restore()
	sameJSON(t, e.switched, []bool{false, true})
}

func TestReadsAPipedSecretAsAPlainLine(t *testing.T) {
	e := &echo{}
	source := NewStreamSource(strings.NewReader("123-abc\n"))
	source.Echo = e.set

	secret, _ := source.ReadSecret()
	equal(t, secret, "123-abc")
	equal(t, len(e.switched), 0)
}

func TestReadsASecretAsItIsTypedWhereTheTerminalSettingsCannotBeChanged(t *testing.T) {
	// A terminal without a file behind it: there is no echo to switch off.
	source := NewStreamSource(fakeTerminal{strings.NewReader("123-abc\n")})

	secret, err := source.ReadSecret()
	equal(t, err, nil)
	equal(t, secret, "123-abc")
}

func TestPassesOnAFailureOfTheStream(t *testing.T) {
	broken := errors.New("broken pipe")
	_, err := NewStreamSource(failing{err: broken}).ReadLine()

	equal(t, err, broken)
}

// -- TextSource --

func TestTextSourceHandsOutAFixedTextLineByLine(t *testing.T) {
	source := TextSource("a\r\nb\nc", false)

	equal(t, source.IsTerminal(), false)
	line, _ := source.ReadLine()
	equal(t, line, "a")
	rest, _ := source.ReadAll()
	equal(t, rest, "b\nc")
	_, err := source.ReadLine()
	equal(t, err, io.EOF)
}
