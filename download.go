package newsman

// Fetches the CSV files behind the links the "download" operations return.
//
// A link works only from the IP address that asked for it (or the addresses given to
// download.search), for a limited time and at most 100 times. So the file must be fetched from
// the machine, and through the proxy, the API call was made from. NewsMAN builds the file when
// the link is opened, so a large list takes a while. The file is read as it arrives, never held
// in memory.
//
// The download is a plain GET of the link: the API token is not sent with it, and a redirect is
// never followed.

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"iter"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

// DefaultDownloadTimeout is the longest silence a download accepts by default: NewsMAN builds
// the file before it answers.
const DefaultDownloadTimeout = 10 * time.Minute

const (
	// downloadPiece is the most bytes asked for in one read.
	downloadPiece = 65536
	// downloadExcerpt is how many bytes of an answer that is not the file are read for the
	// error.
	downloadExcerpt = 2000
)

// DownloadTransport makes the HTTP call of a download. Give your own to route it your way (see
// WithDownloadTransport); NewHTTPDownloadTransport is the one of the SDK.
type DownloadTransport interface {
	// Open sends GET url and returns the status and the body once the headers of the answer
	// arrived, whatever the status. It must NOT follow a redirect. timeout is the longest
	// silence accepted: until the answer starts, and then in every Read of the body; past it,
	// return a *TransportError with TimedOut set (or an error that is a net.Error timeout).
	// The caller closes the body.
	Open(ctx context.Context, url string, timeout time.Duration) (status int, body io.ReadCloser, err error)
}

// httpDownloadTransport is the DownloadTransport of the SDK: Go's net/http.
type httpDownloadTransport struct {
	client *http.Client
}

// NewHTTPDownloadTransport is the download with Go's net/http, made with hc (nil: Go's default
// transport, the proxy taken from HTTPS_PROXY and NO_PROXY). Give the *http.Client the API
// client uses: a link works only from the IP address that asked for it. The client is copied;
// the copy never follows a redirect, and nothing but the link is sent (no API token), apart
// from what hc's own transport adds.
func NewHTTPDownloadTransport(hc *http.Client) DownloadTransport {
	var c http.Client
	if hc != nil {
		c = *hc
	}
	c.Timeout = 0 // the silence is watched per read
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &httpDownloadTransport{client: &c}
}

var errDownloadSilence = errors.New("the download timeout of the NewsMAN SDK")

func (t *httpDownloadTransport) Open(ctx context.Context, link string, timeout time.Duration) (int, io.ReadCloser, error) {
	callCtx, cancel := context.WithCancelCause(ctx)
	timer := time.AfterFunc(timeout, func() { cancel(errDownloadSilence) })
	stop := func() {
		timer.Stop()
		cancel(nil)
	}
	req, err := http.NewRequestWithContext(callCtx, http.MethodGet, link, nil)
	if err != nil {
		stop()
		return 0, nil, err
	}
	req.Header.Set("User-Agent", "newsman-sdk-go/"+Version)
	req.Header.Set("Accept", "text/csv, */*")
	resp, err := t.client.Do(req)
	if err != nil {
		silent := errors.Is(context.Cause(callCtx), errDownloadSilence)
		stop()
		if silent {
			return 0, nil, downloadTimedOut(timeout)
		}
		return 0, nil, err
	}
	timer.Stop() // the silence is watched while a read waits, not while the rows are used
	return resp.StatusCode, &silenceWatch{body: resp.Body, ctx: callCtx, timer: timer, timeout: timeout, stop: stop}, nil
}

// silenceWatch is a body whose every read must start receiving within the timeout.
type silenceWatch struct {
	body    io.ReadCloser
	ctx     context.Context
	timer   *time.Timer
	timeout time.Duration
	stop    func()
}

func (w *silenceWatch) Read(p []byte) (int, error) {
	w.timer.Reset(w.timeout)
	n, err := w.body.Read(p)
	w.timer.Stop()
	if err != nil && err != io.EOF && errors.Is(context.Cause(w.ctx), errDownloadSilence) {
		return n, downloadTimedOut(w.timeout)
	}
	return n, err
}

func (w *silenceWatch) Close() error {
	w.stop()
	return w.body.Close()
}

// DownloadOption changes a setting of ReadCSVRows and SaveCSVFile.
type DownloadOption func(*downloadSettings) error

type downloadSettings struct {
	timeout   time.Duration
	transport DownloadTransport
}

// DownloadTimeout sets the longest silence accepted: until the answer starts, and then between
// two pieces of the file (default 10 minutes: NewsMAN builds the file first).
func DownloadTimeout(d time.Duration) DownloadOption {
	return func(s *downloadSettings) error {
		if d <= 0 {
			return invalidArgument("The timeout must be greater than zero.")
		}
		s.timeout = d
		return nil
	}
}

// WithDownloadTransport makes the download with t (default NewHTTPDownloadTransport(nil)).
func WithDownloadTransport(t DownloadTransport) DownloadOption {
	return func(s *downloadSettings) error {
		if t == nil {
			return invalidArgument("The download transport is nil.")
		}
		s.transport = t
		return nil
	}
}

func downloadSetup(link string, opts []DownloadOption) (downloadSettings, error) {
	s := downloadSettings{timeout: DefaultDownloadTimeout}
	if err := checkDownloadLink(link); err != nil {
		return s, err
	}
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		if err := opt(&s); err != nil {
			return s, err
		}
	}
	if s.transport == nil {
		s.transport = NewHTTPDownloadTransport(nil)
	}
	return s, nil
}

// ReadCSVRows reads the file behind a download link row by row. The first row of the file names
// the columns; every row comes as column name => value (a row shorter than the header gets ""
// for the rest, what is beyond the header is dropped).
//
//	link, err := client.Download.Subscribed(ctx, newsman.DownloadSubscribedParams{ListID: 1000})
//	for row, err := range newsman.ReadCSVRows(ctx, link.String()) {
//		if err != nil {
//			return err
//		}
//		fmt.Println(row["email"], row["firstname"])
//	}
//
// The call is made when the first row is asked for. The rows arrive while the file is still
// downloading: a failure on the network shows up in the middle of the loop, after some rows
// were handed over, as the last pair. Leaving the loop early stops the download.
//
// The errors: *InvalidArgumentError when the link is not an https URL or an option is wrong
// (first pair, nothing sent); *TransportError when the download fails on the network;
// *InvalidResponseError when the link answers anything but the file (404 once it expired).
func ReadCSVRows(ctx context.Context, link string, opts ...DownloadOption) iter.Seq2[map[string]string, error] {
	return func(yield func(map[string]string, error) bool) {
		if ctx == nil {
			ctx = context.Background()
		}
		s, err := downloadSetup(link, opts)
		if err != nil {
			yield(nil, err)
			return
		}
		body, err := openDownload(ctx, link, s)
		if err != nil {
			yield(nil, err)
			return
		}
		// Also when the loop was left early: the rest is not wanted.
		defer body.Close()

		var decoder utf8Pieces
		parser := csvParser{separator: ','}
		var header []string
		buf := make([]byte, downloadPiece)
		for {
			n, readErr := body.Read(buf)
			end := readErr == io.EOF
			if readErr != nil && !end {
				yield(nil, downloadFailure(ctx, readErr, s.timeout))
				return
			}
			rows := parser.push(decoder.decode(buf[:n], end))
			if end {
				rows = append(rows, parser.end()...)
			}
			for _, fields := range rows {
				if header == nil {
					header = fields
					continue
				}
				record := make(map[string]string, len(header))
				for i, name := range header {
					if i < len(fields) {
						record[name] = fields[i]
					} else {
						record[name] = ""
					}
				}
				if !yield(record, nil) {
					return
				}
			}
			if end {
				return
			}
		}
	}
}

// SaveCSVFile saves the file behind a download link at path, streamed to disk, and returns its
// size in bytes. The file is downloaded next to path and moved over it only when complete, so a
// file already at path is replaced only when the download succeeded.
//
//	size, err := newsman.SaveCSVFile(ctx, link.String(), "/path/subscribed.csv")
//
// The errors: *InvalidArgumentError when the link is not an https URL or the path cannot be
// written; *TransportError when the download fails on the network; *InvalidResponseError when
// the link answers anything but the file (404 once it expired).
func SaveCSVFile(ctx context.Context, link, path string, opts ...DownloadOption) (int64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	s, err := downloadSetup(link, opts)
	if err != nil {
		return 0, err
	}
	if path == "" {
		return 0, invalidArgument("The path of the file must not be empty.")
	}
	var random [4]byte
	_, _ = rand.Read(random[:])
	partial := path + "." + hex.EncodeToString(random[:]) + ".part"
	file, err := os.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return 0, invalidArgument("The file %s cannot be written: %s.", path, osReason(err))
	}
	size, err := download(ctx, link, path, s, file)
	if closeErr := file.Close(); err == nil && closeErr != nil {
		err = invalidArgument("The file %s cannot be written: %s.", path, osReason(closeErr))
	}
	if err != nil {
		os.Remove(partial)
		return 0, err
	}
	if err := os.Rename(partial, path); err != nil {
		os.Remove(partial)
		return 0, invalidArgument("The file %s cannot be written: %s.", path, osReason(err))
	}
	return size, nil
}

func download(ctx context.Context, link, path string, s downloadSettings, file *os.File) (int64, error) {
	body, err := openDownload(ctx, link, s)
	if err != nil {
		return 0, err
	}
	defer body.Close()
	var size int64
	buf := make([]byte, downloadPiece)
	for {
		n, readErr := body.Read(buf)
		if n > 0 {
			if _, err := file.Write(buf[:n]); err != nil {
				return 0, invalidArgument("The file %s cannot be written: %s.", path, osReason(err))
			}
			size += int64(n)
		}
		if readErr == io.EOF {
			return size, nil
		}
		if readErr != nil {
			return 0, downloadFailure(ctx, readErr, s.timeout)
		}
	}
}

// openDownload makes the call; an answer other than 200 is an *InvalidResponseError.
func openDownload(ctx context.Context, link string, s downloadSettings) (io.ReadCloser, error) {
	status, body, err := s.transport.Open(ctx, link, s.timeout)
	if err != nil {
		return nil, downloadFailure(ctx, err, s.timeout)
	}
	if body == nil {
		body = io.NopCloser(strings.NewReader(""))
	}
	if status == 200 {
		return body, nil
	}
	defer body.Close()

	// The status is the news; the body only illustrates it.
	var start []byte
	buf := make([]byte, downloadPiece)
	for len(start) < downloadExcerpt {
		n, err := body.Read(buf)
		start = append(start, buf[:n]...)
		if err != nil {
			break
		}
	}
	why := ""
	if status == 404 {
		why = " (it expired, or is used from another IP address)"
	}
	return nil, &InvalidResponseError{
		Message:     fmt.Sprintf("The download link answered HTTP %d%s.", status, why),
		Operation:   "download",
		Status:      status,
		BodyExcerpt: excerpt(start),
	}
}

// checkDownloadLink refuses what is not a download link: anything but https, or http to this
// machine.
func checkDownloadLink(link string) error {
	bad := invalidArgument("The download link must be an https URL.")
	for _, r := range link {
		if r <= 0x20 || r == 0x7f {
			return bad
		}
	}
	u, err := url.Parse(link)
	if err != nil || u.Hostname() == "" {
		return bad
	}
	host := u.Hostname()
	loopback := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
		return bad
	}
	return nil
}

func downloadTimedOut(timeout time.Duration) *TransportError {
	return &TransportError{
		Message:  fmt.Sprintf("The download failed: nothing received for %s.", timeout),
		Code:     "TIMEOUT",
		TimedOut: true,
	}
}

// downloadFailure is what failed on the network, as a *TransportError; the errors of the SDK
// pass as they are.
func downloadFailure(ctx context.Context, err error, timeout time.Duration) error {
	var te *TransportError
	var ae *APIError
	var ie *InvalidResponseError
	var ia *InvalidArgumentError
	if errors.As(err, &te) || errors.As(err, &ae) || errors.As(err, &ie) || errors.As(err, &ia) {
		return err
	}
	if ctx.Err() != nil {
		return &TransportError{
			Message: fmt.Sprintf("The download was stopped: %v.", ctx.Err()),
			Code:    "CANCELED", Err: ctx.Err(), ConnectionFailed: !wasConnected(err),
		}
	}
	var ne net.Error
	if errors.Is(err, os.ErrDeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		timedOut := downloadTimedOut(timeout)
		timedOut.Err = err
		return timedOut
	}
	code := ""
	var dnsErr *net.DNSError
	var opErr *net.OpError
	var certErr *tls.CertificateVerificationError
	switch {
	case errors.As(err, &dnsErr):
		code = "DNS"
	case errors.As(err, &certErr):
		code = "TLS"
	case errors.As(err, &opErr) && (opErr.Op == "dial" || opErr.Op == "proxyconnect"):
		code = "CONNECT"
	}
	text := strings.TrimSpace(reason(err))
	if text == "" {
		text = "no response"
	}
	return &TransportError{
		Message:          "The download failed: " + text + ".",
		Code:             code,
		ConnectionFailed: code != "",
		Err:              err,
	}
}

// osReason is the reason of a file error without the paths it names.
func osReason(err error) string {
	var pathErr *os.PathError
	var linkErr *os.LinkError
	switch {
	case errors.As(err, &pathErr):
		return pathErr.Err.Error()
	case errors.As(err, &linkErr):
		return linkErr.Err.Error()
	}
	return err.Error()
}

// utf8Pieces decodes UTF-8 text given in pieces: a character cut between two pieces is kept
// for the next one, bytes that are not UTF-8 become U+FFFD, and a byte order mark at the start
// is stepped over.
type utf8Pieces struct {
	pending []byte
	started bool
}

func (d *utf8Pieces) decode(piece []byte, final bool) string {
	data := append(d.pending, piece...)
	d.pending = nil
	if !final {
		cut := len(data)
		for i := len(data) - 1; i >= 0 && i >= len(data)-utf8.UTFMax; i-- {
			if utf8.RuneStart(data[i]) {
				if !utf8.FullRune(data[i:]) {
					cut = i
				}
				break
			}
		}
		d.pending = append([]byte(nil), data[cut:]...)
		data = data[:cut]
	}
	text := strings.ToValidUTF8(string(data), "�")
	if !d.started && text != "" {
		d.started = true
		text = strings.TrimPrefix(text, "\uFEFF")
	}
	return text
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
