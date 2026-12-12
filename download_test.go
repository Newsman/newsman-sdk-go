package newsman

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

const downloadLink = "https://newsman.app/download/abc.csv"

const downloadCSV = "\uFEFF\"email\",\"firstname\",\"note\"\r\n" +
	"\"ana@newsman.dev\",\"Ana\",\"says \"\"hi\"\", twice\"\r\n" +
	"\r\n" +
	"ion@newsman.dev,Ion,\"two\nlines\"\r\n" +
	"\"șt@newsman.dev\",\"Ștefan\"\r\n" +
	"last@newsman.dev,,"

var downloadRecords = []map[string]string{
	{"email": "ana@newsman.dev", "firstname": "Ana", "note": `says "hi", twice`},
	{"email": "ion@newsman.dev", "firstname": "Ion", "note": "two\nlines"},
	{"email": "șt@newsman.dev", "firstname": "Ștefan", "note": ""},
	{"email": "last@newsman.dev", "firstname": "", "note": ""},
}

// -- a transport that answers from memory ----------------------------------------------------------

type openCall struct {
	url     string
	timeout time.Duration
}

// serving is a DownloadTransport that answers with the bytes in pieces of pieceSize (0: all at
// once). err is what Open returns, or what the read number failAtRead returns when that is set.
type serving struct {
	body       []byte
	status     int
	pieceSize  int
	err        error
	failAtRead int

	mu      sync.Mutex
	calls   []openCall
	streams []*servedStream
}

func served(body string, status, pieceSize int) *serving {
	return &serving{body: []byte(body), status: status, pieceSize: pieceSize}
}

func (s *serving) Open(_ context.Context, link string, timeout time.Duration) (int, io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, openCall{link, timeout})
	if s.err != nil && s.failAtRead == 0 {
		return 0, nil, s.err
	}
	stream := &servedStream{s: s}
	s.streams = append(s.streams, stream)
	return s.status, stream, nil
}

func (s *serving) closed() []bool {
	var out []bool
	for _, st := range s.streams {
		out = append(out, st.closed)
	}
	return out
}

type servedStream struct {
	s      *serving
	offset int
	reads  int
	closed bool
}

func (st *servedStream) Read(p []byte) (int, error) {
	st.reads++
	if st.s.failAtRead > 0 && st.reads >= st.s.failAtRead {
		return 0, st.s.err
	}
	size := st.s.pieceSize
	if size == 0 {
		size = len(st.s.body)
	}
	end := min(st.offset+size, len(st.s.body), st.offset+len(p))
	if st.offset >= end {
		return 0, io.EOF
	}
	n := copy(p, st.s.body[st.offset:end])
	st.offset += n
	return n, nil
}

func (st *servedStream) Close() error {
	st.closed = true
	return nil
}

// readRows is every row of the download, or the first limit of them (0: all), and the error.
func readRows(link string, limit int, opts ...DownloadOption) ([]map[string]string, error) {
	var rows []map[string]string
	for row, err := range ReadCSVRows(bg, link, opts...) {
		if err != nil {
			return rows, err
		}
		rows = append(rows, row)
		if limit > 0 && len(rows) >= limit {
			break
		}
	}
	return rows, nil
}

func mustReadRows(t *testing.T, link string, opts ...DownloadOption) []map[string]string {
	t.Helper()
	rows, err := readRows(link, 0, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func listDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// -- reading the rows of a download ----------------------------------------------------------------

func TestDownloadReadsTheRowsAsRecordsKeyedByTheHeader(t *testing.T) {
	s := served(downloadCSV, 200, 0)

	rows := mustReadRows(t, downloadLink, WithDownloadTransport(s))

	if !reflect.DeepEqual(rows, downloadRecords) {
		t.Fatal(rows)
	}
	if !reflect.DeepEqual(s.calls, []openCall{{downloadLink, 10 * time.Minute}}) || !reflect.DeepEqual(s.closed(), []bool{true}) {
		t.Fatal(s.calls, s.closed())
	}
}

func TestDownloadReadsTheSameWhenTheFileArrivesAFewBytesAtATime(t *testing.T) {
	for _, size := range []int{1, 2, 3, 7} {
		if rows := mustReadRows(t, downloadLink, WithDownloadTransport(served(downloadCSV, 200, size))); !reflect.DeepEqual(rows, downloadRecords) {
			t.Fatal(size, rows)
		}
	}
}

func TestDownloadMakesTheCallOnlyWhenTheFirstRowIsAskedFor(t *testing.T) {
	s := served(downloadCSV, 200, 0)

	ReadCSVRows(bg, downloadLink, WithDownloadTransport(s))

	if len(s.calls) != 0 {
		t.Fatal(s.calls)
	}
}

func TestDownloadGivesNothingForAnEmptyFileOrAFileWithOnlyAHeader(t *testing.T) {
	for _, body := range []string{"", "email,firstname\n"} {
		if rows := mustReadRows(t, downloadLink, WithDownloadTransport(served(body, 200, 0))); len(rows) != 0 {
			t.Fatal(rows)
		}
	}
}

func TestDownloadGivesARowShorterThanTheHeaderEmptyValuesAndDropsWhatIsBeyondIt(t *testing.T) {
	rows := mustReadRows(t, downloadLink, WithDownloadTransport(served("a,b\n1\n1,2,3\n", 200, 0)))

	if !reflect.DeepEqual(rows, []map[string]string{{"a": "1", "b": ""}, {"a": "1", "b": "2"}}) {
		t.Fatal(rows)
	}
}

func TestDownloadReadsBytesThatAreNotUTF8WithoutFailing(t *testing.T) {
	rows := mustReadRows(t, downloadLink, WithDownloadTransport(served("name\nJos\xe9\n", 200, 0)))

	if !reflect.DeepEqual(rows, []map[string]string{{"name": "Jos�"}}) {
		t.Fatal(rows)
	}
}

func TestDownloadRefusesAnAddressThatIsNotADownloadLinkAtOnce(t *testing.T) {
	for _, link := range []string{
		"http://newsman.app/x.csv", "file:///etc/passwd", "ftp://newsman.app/x", "not a url", "",
		"https://", "https://newsman.app/a b.csv", " https://newsman.app/x.csv", "https://newsman.app:port/x.csv",
	} {
		s := served(downloadCSV, 200, 0)

		_, err := readRows(link, 0, WithDownloadTransport(s))

		var invalid *InvalidArgumentError
		if !errors.As(err, &invalid) || invalid.Message != "The download link must be an https URL." || len(s.calls) != 0 {
			t.Fatalf("%q: %v", link, err)
		}
	}
}

func TestDownloadAcceptsPlainHTTPForThisMachineOnly(t *testing.T) {
	for _, link := range []string{"http://127.0.0.1:8080/x.csv", "http://localhost/x.csv", "http://[::1]:8080/x.csv"} {
		rows := mustReadRows(t, link, WithDownloadTransport(served("a\n1\n", 200, 0)))
		if !reflect.DeepEqual(rows, []map[string]string{{"a": "1"}}) {
			t.Fatal(link, rows)
		}
	}
}

func TestDownloadReportsALinkThatExpired(t *testing.T) {
	s := served("Not found", 404, 0)

	_, err := readRows(downloadLink, 0, WithDownloadTransport(s))

	var invalid *InvalidResponseError
	if !errors.As(err, &invalid) || invalid.Status != 404 || invalid.Operation != "download" || invalid.BodyExcerpt != "Not found" {
		t.Fatal(err)
	}
	if invalid.Message != "The download link answered HTTP 404 (it expired, or is used from another IP address)." {
		t.Fatal(invalid.Message)
	}
	if !reflect.DeepEqual(s.closed(), []bool{true}) {
		t.Fatal(s.closed())
	}
}

func TestDownloadReportsAnotherAnswerWithItsStatusEvenWhenItsBodyCannotBeRead(t *testing.T) {
	s := &serving{status: 500, err: errors.New("gone"), failAtRead: 1}

	_, err := readRows(downloadLink, 0, WithDownloadTransport(s))

	var invalid *InvalidResponseError
	if !errors.As(err, &invalid) || invalid.Message != "The download link answered HTTP 500." || invalid.BodyExcerpt != "" {
		t.Fatal(err)
	}
}

func TestDownloadKeepsOnlyTheStartOfALongAnswerThatIsNotTheFile(t *testing.T) {
	s := served(strings.Repeat("x", 100_000), 503, 1000)

	_, err := readRows(downloadLink, 0, WithDownloadTransport(s))

	var invalid *InvalidResponseError
	if !errors.As(err, &invalid) || invalid.BodyExcerpt != strings.Repeat("x", 500) || s.streams[0].reads != 2 {
		t.Fatal(err, s.streams[0].reads)
	}
}

func TestDownloadDoesNotTakeARedirectForTheFile(t *testing.T) {
	_, err := readRows(downloadLink, 0, WithDownloadTransport(served("", 302, 0)))

	var invalid *InvalidResponseError
	if !errors.As(err, &invalid) || invalid.Status != 302 {
		t.Fatal(err)
	}
}

func TestDownloadReportsANetworkFailureAsATransportError(t *testing.T) {
	hangUp := errors.New("socket hang up")

	_, err := readRows(downloadLink, 0, WithDownloadTransport(&serving{err: hangUp}))

	var te *TransportError
	if !errors.As(err, &te) || te.Message != "The download failed: socket hang up." || te.TimedOut || !errors.Is(err, hangUp) {
		t.Fatal(err)
	}
}

func TestDownloadReportsAFailureThatSaysNothingAboutItself(t *testing.T) {
	_, err := readRows(downloadLink, 0, WithDownloadTransport(&serving{err: errors.New("")}))

	var te *TransportError
	if !errors.As(err, &te) || te.Message != "The download failed: no response." {
		t.Fatal(err)
	}
}

func TestDownloadReportsAFailureInTheMiddleOfTheFileAfterTheRowsBeforeIt(t *testing.T) {
	s := &serving{body: []byte("a\n1\n2\n3\n"), status: 200, pieceSize: 4, err: errors.New("cut"), failAtRead: 2}

	seen, err := readRows(downloadLink, 0, WithDownloadTransport(s))

	var te *TransportError
	if !errors.As(err, &te) || te.Message != "The download failed: cut." {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(seen, []map[string]string{{"a": "1"}}) || !reflect.DeepEqual(s.closed(), []bool{true}) {
		t.Fatal(seen, s.closed())
	}
}

func TestDownloadPassesOnAnErrorOfTheSDKATransportReturns(t *testing.T) {
	given := &TransportError{Message: "The proxy refused the call.", Code: "PROXY"}

	_, err := readRows(downloadLink, 0, WithDownloadTransport(&serving{err: given}))

	if err != given {
		t.Fatal(err)
	}
}

func TestDownloadGivesUpWhenNothingArrivesForLongerThanTheTimeout(t *testing.T) {
	s := &serving{err: os.ErrDeadlineExceeded}

	_, err := readRows(downloadLink, 0, WithDownloadTransport(s), DownloadTimeout(20*time.Millisecond))

	var te *TransportError
	if !errors.As(err, &te) || !te.TimedOut || te.Code != "TIMEOUT" || te.Message != "The download failed: nothing received for 20ms." {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s.calls, []openCall{{downloadLink, 20 * time.Millisecond}}) {
		t.Fatal(s.calls)
	}
}

func TestDownloadGivesUpWhenTheFileStopsArrivingForLongerThanTheTimeout(t *testing.T) {
	s := &serving{body: []byte("a\n1\n2\n"), status: 200, pieceSize: 4, err: os.ErrDeadlineExceeded, failAtRead: 2}

	_, err := readRows(downloadLink, 0, WithDownloadTransport(s), DownloadTimeout(90*time.Second))

	var te *TransportError
	if !errors.As(err, &te) || !te.TimedOut || te.Message != "The download failed: nothing received for 1m30s." {
		t.Fatal(err)
	}
}

func TestDownloadStopsTheDownloadWhenTheCallerLeavesTheLoop(t *testing.T) {
	s := served(downloadCSV, 200, 1)

	rows, err := readRows(downloadLink, 1, WithDownloadTransport(s))

	if err != nil || !reflect.DeepEqual(rows, downloadRecords[:1]) {
		t.Fatal(rows, err)
	}
	if !reflect.DeepEqual(s.closed(), []bool{true}) || s.streams[0].reads >= len(s.body) {
		t.Fatal(s.closed(), s.streams[0].reads)
	}
}

func TestDownloadRefusesATimeoutThatIsNotAPositiveDuration(t *testing.T) {
	for _, timeout := range []time.Duration{0, -5 * time.Second} {
		s := served(downloadCSV, 200, 0)

		_, err := readRows(downloadLink, 0, WithDownloadTransport(s), DownloadTimeout(timeout))

		var invalid *InvalidArgumentError
		if !errors.As(err, &invalid) || invalid.Message != "The timeout must be greater than zero." || len(s.calls) != 0 {
			t.Fatal(timeout, err)
		}
	}
}

func TestDownloadRefusesANilTransport(t *testing.T) {
	_, err := readRows(downloadLink, 0, WithDownloadTransport(nil))

	var invalid *InvalidArgumentError
	if !errors.As(err, &invalid) || invalid.Message != "The download transport is nil." {
		t.Fatal(err)
	}
}

// -- the CSV reader --------------------------------------------------------------------------------

func parseCSV(text string, pieceSize int) [][]string {
	p := csvParser{separator: ','}
	size := pieceSize
	if size == 0 {
		size = max(len(text), 1)
	}
	var rows [][]string
	for offset := 0; offset < len(text); offset += size {
		rows = append(rows, p.push(text[offset:min(offset+size, len(text))])...)
	}
	return append(rows, p.end()...)
}

func TestTheCSVReaderReads(t *testing.T) {
	cases := []struct {
		text string
		rows [][]string
	}{
		{"a,b\n1,2\n", [][]string{{"a", "b"}, {"1", "2"}}},
		{"a,b\r\n1,2", [][]string{{"a", "b"}, {"1", "2"}}},
		{"a,b\r1,2\r", [][]string{{"a", "b"}, {"1", "2"}}},
		{`"a,1","b""c"` + "\n", [][]string{{"a,1", `b"c`}}},
		{`"",x` + "\n", [][]string{{"", "x"}}},
		{`""` + "\n", [][]string{{""}}},
		{"a,\n", [][]string{{"a", ""}}},
		{",\n", [][]string{{"", ""}}},
		{"\n\n a \n\n", [][]string{{" a "}}},
		{"\"multi\r\nline\",z", [][]string{{"multi\r\nline", "z"}}},
		{`a"b,c` + "\n", [][]string{{`a"b`, "c"}}},
		{`"a"b"c",d` + "\n", [][]string{{`ab"c"`, "d"}}},
		{"\"never closed, 1\n2", [][]string{{"never closed, 1\n2"}}},
		{"", nil},
	}
	for _, tc := range cases {
		for _, size := range []int{0, 1, 2, 3} {
			if got := parseCSV(tc.text, size); !reflect.DeepEqual(got, tc.rows) {
				t.Fatalf("%q by %d: %q", tc.text, size, got)
			}
		}
	}
}

func TestTheCSVReaderTakesAnotherSeparator(t *testing.T) {
	p := csvParser{separator: ';'}

	rows := append(p.push("a;\"b;1\";c,d\n1;2;3"), p.end()...)

	if !reflect.DeepEqual(rows, [][]string{{"a", "b;1", "c,d"}, {"1", "2", "3"}}) {
		t.Fatal(rows)
	}
}

// -- saving a download to a file -------------------------------------------------------------------

func TestDownloadWritesTheFileAndGivesBackItsSize(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "subscribed.csv")
	s := served(downloadCSV, 200, 5)

	size, err := SaveCSVFile(bg, downloadLink, path, WithDownloadTransport(s))

	data, _ := os.ReadFile(path)
	if err != nil || string(data) != downloadCSV || size != int64(len(downloadCSV)) {
		t.Fatal(err, size)
	}
	if names := listDir(t, dir); !reflect.DeepEqual(names, []string{"subscribed.csv"}) {
		t.Fatal(names)
	}
	if !reflect.DeepEqual(s.calls, []openCall{{downloadLink, 10 * time.Minute}}) || !reflect.DeepEqual(s.closed(), []bool{true}) {
		t.Fatal(s.calls, s.closed())
	}
}

func TestDownloadTakesTheTimeoutWhenSaving(t *testing.T) {
	path := filepath.Join(t.TempDir(), "subscribed.csv")

	size, err := SaveCSVFile(bg, downloadLink, path, WithDownloadTransport(served("a\n1\n", 200, 0)), DownloadTimeout(5*time.Second))

	data, _ := os.ReadFile(path)
	if err != nil || size != 4 || string(data) != "a\n1\n" {
		t.Fatal(err, size, data)
	}
}

func TestDownloadReplacesTheFileThatWasAlreadyThere(t *testing.T) {
	path := filepath.Join(t.TempDir(), "subscribed.csv")
	os.WriteFile(path, []byte("old"), 0o644)

	if _, err := SaveCSVFile(bg, downloadLink, path, WithDownloadTransport(served("new\n", 200, 0))); err != nil {
		t.Fatal(err)
	}

	if data, _ := os.ReadFile(path); string(data) != "new\n" {
		t.Fatal(string(data))
	}
}

func TestDownloadLeavesNoFileAfterA404AndKeepsTheFileThatWasAlreadyThere(t *testing.T) {
	dir := t.TempDir()
	fresh := filepath.Join(dir, "fresh.csv")
	kept := filepath.Join(dir, "kept.csv")
	os.WriteFile(kept, []byte("old"), 0o644)

	for _, path := range []string{fresh, kept} {
		_, err := SaveCSVFile(bg, downloadLink, path, WithDownloadTransport(served("gone", 404, 0)))
		var invalid *InvalidResponseError
		if !errors.As(err, &invalid) {
			t.Fatal(err)
		}
	}

	if names := listDir(t, dir); !reflect.DeepEqual(names, []string{"kept.csv"}) {
		t.Fatal(names)
	}
	if data, _ := os.ReadFile(kept); string(data) != "old" {
		t.Fatal(string(data))
	}
}

func TestDownloadLeavesNoFileAfterADownloadThatBrokeHalfWay(t *testing.T) {
	dir := t.TempDir()
	kept := filepath.Join(dir, "kept.csv")
	os.WriteFile(kept, []byte("old"), 0o644)
	s := &serving{body: []byte("a\n1\n2\n"), status: 200, pieceSize: 2, err: errors.New("cut"), failAtRead: 3}

	_, err := SaveCSVFile(bg, downloadLink, kept, WithDownloadTransport(s))

	var te *TransportError
	if !errors.As(err, &te) {
		t.Fatal(err)
	}
	if names := listDir(t, dir); !reflect.DeepEqual(names, []string{"kept.csv"}) {
		t.Fatal(names)
	}
	if data, _ := os.ReadFile(kept); string(data) != "old" || !reflect.DeepEqual(s.closed(), []bool{true}) {
		t.Fatal(string(data), s.closed())
	}
}

func TestDownloadRefusesAFileAddressAndAPathThatCannotBeWrittenWithoutUsingTheLink(t *testing.T) {
	dir := t.TempDir()
	s := served(downloadCSV, 200, 0)

	_, first := SaveCSVFile(bg, "file:///etc/passwd", filepath.Join(dir, "x.csv"), WithDownloadTransport(s))
	_, second := SaveCSVFile(bg, downloadLink, filepath.Join(dir, "missing", "x.csv"), WithDownloadTransport(s))
	_, third := SaveCSVFile(bg, downloadLink, "", WithDownloadTransport(s))

	var invalid *InvalidArgumentError
	if !errors.As(first, &invalid) {
		t.Fatal(first)
	}
	if !errors.As(second, &invalid) || !strings.Contains(invalid.Message, "cannot be written") {
		t.Fatal(second)
	}
	if !errors.As(third, &invalid) || invalid.Message != "The path of the file must not be empty." {
		t.Fatal(third)
	}
	if len(s.calls) != 0 || len(listDir(t, dir)) != 0 {
		t.Fatal(s.calls, listDir(t, dir))
	}
}

func TestDownloadLeavesNoPartialFileBehindWhenTheFinishedDownloadCannotBeMovedInPlace(t *testing.T) {
	// The target is a folder that is not empty: the download works, the move cannot.
	dir := t.TempDir()
	target := filepath.Join(dir, "export.csv")
	os.MkdirAll(filepath.Join(target, "inside"), 0o755)

	_, err := SaveCSVFile(bg, downloadLink, target, WithDownloadTransport(served("a,b\n1,2\n", 200, 0)))

	var invalid *InvalidArgumentError
	if !errors.As(err, &invalid) || !strings.HasPrefix(invalid.Message, "The file "+target+" cannot be written: ") {
		t.Fatal(err)
	}
	if names := listDir(t, dir); !reflect.DeepEqual(names, []string{"export.csv"}) {
		t.Fatal(names)
	}
	if _, err := os.Stat(filepath.Join(target, "inside")); err != nil {
		t.Fatal(err)
	}
}

// -- the transport of the SDK, against a server on this machine -----------------------------------

// downloadSite is a web server on 127.0.0.1 that plays the download host.
type downloadSite struct {
	*httptest.Server
	mu      sync.Mutex
	seen    map[string]http.Header
	release chan struct{}
}

func newDownloadSite(t *testing.T) *downloadSite {
	site := &downloadSite{seen: map[string]http.Header{}, release: make(chan struct{})}
	site.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		site.mu.Lock()
		site.seen[r.URL.Path] = r.Header.Clone()
		site.mu.Unlock()
		body := []byte(downloadCSV)
		answer := func(status int, body []byte) {
			w.Header().Set("Content-Type", "text/csv")
			w.Header().Set("Content-Length", fmt.Sprint(len(body)))
			w.WriteHeader(status)
			w.Write(body)
		}
		switch r.URL.Path {
		case "/subscribed.csv":
			answer(200, body)
		case "/gone.csv":
			answer(404, []byte("Not found"))
		case "/moved.csv":
			w.Header().Set("Location", "/subscribed.csv")
			answer(302, nil)
		case "/stalls.csv":
			// The start of the file, then silence.
			w.Header().Set("Content-Length", fmt.Sprint(len(body)))
			w.WriteHeader(200)
			w.Write(body[:40])
			w.(http.Flusher).Flush()
			<-site.release
		default:
			// Silence from the start.
			<-site.release
		}
	}))
	t.Cleanup(func() {
		close(site.release)
		site.Close()
	})
	return site
}

func (s *downloadSite) sawPath(path string) (http.Header, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.seen[path]
	return h, ok
}

func TestTheDownloadTransportOfTheSDKDownloadsAFile(t *testing.T) {
	site := newDownloadSite(t)
	link := site.URL + "/subscribed.csv"

	if rows := mustReadRows(t, link); !reflect.DeepEqual(rows, downloadRecords) {
		t.Fatal(rows)
	}
	path := filepath.Join(t.TempDir(), "subscribed.csv")
	size, err := SaveCSVFile(bg, link, path)
	data, _ := os.ReadFile(path)
	if err != nil || size != int64(len(downloadCSV)) || string(data) != downloadCSV {
		t.Fatal(err, size)
	}
}

func TestTheDownloadTransportOfTheSDKSendsTheLinkAndNothingOfTheAccount(t *testing.T) {
	site := newDownloadSite(t)

	mustReadRows(t, site.URL+"/subscribed.csv")

	sent, _ := site.sawPath("/subscribed.csv")
	if sent.Get("User-Agent") != "newsman-sdk-go/"+Version || sent.Get("Authorization") != "" || sent.Get("Cookie") != "" {
		t.Fatal(sent)
	}
}

func TestTheDownloadTransportOfTheSDKReportsALinkThatExpired(t *testing.T) {
	site := newDownloadSite(t)

	_, err := readRows(site.URL+"/gone.csv", 0)

	var invalid *InvalidResponseError
	if !errors.As(err, &invalid) || invalid.Status != 404 || invalid.BodyExcerpt != "Not found" {
		t.Fatal(err)
	}
}

func TestTheDownloadTransportOfTheSDKDoesNotFollowARedirect(t *testing.T) {
	site := newDownloadSite(t)

	_, err := readRows(site.URL+"/moved.csv", 0)

	var invalid *InvalidResponseError
	if !errors.As(err, &invalid) || invalid.Status != 302 {
		t.Fatal(err)
	}
	if _, ok := site.sawPath("/subscribed.csv"); ok {
		t.Fatal("the redirect was followed")
	}
}

func TestTheDownloadTransportOfTheSDKGivesUpOnSilence(t *testing.T) {
	site := newDownloadSite(t)
	for _, path := range []string{"/silent.csv", "/stalls.csv"} {
		_, err := readRows(site.URL+path, 0, DownloadTimeout(50*time.Millisecond))

		var te *TransportError
		if !errors.As(err, &te) || !te.TimedOut || te.Message != "The download failed: nothing received for 50ms." {
			t.Fatal(path, err)
		}
	}
}

func TestTheDownloadTransportOfTheSDKReportsAHostThatDoesNotAnswer(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := taken.Addr().(*net.TCPAddr).Port
	taken.Close()
	// Nothing listens on the port any more.

	_, err = readRows(fmt.Sprintf("http://127.0.0.1:%d/x.csv", port), 0, DownloadTimeout(5*time.Second))

	var te *TransportError
	if !errors.As(err, &te) || te.TimedOut || !strings.HasPrefix(te.Message, "The download failed: ") {
		t.Fatal(err)
	}
}

func TestTheDownloadTransportGoesThroughTheProxyOfTheHTTPClientItIsGiven(t *testing.T) {
	// A link works only from the address that asked for it: the proxy must not be skipped.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	asked := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			asked <- ""
			return
		}
		defer conn.Close()
		buf := make([]byte, 4096)
		n, _ := conn.Read(buf)
		asked <- string(buf[:n])
		// The tunnel is "made" and then cut: no host is called, the download fails.
		conn.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n"))
	}()
	proxy, _ := url.Parse("http://" + listener.Addr().String())
	hc := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}

	_, err = readRows(downloadLink, 0, WithDownloadTransport(NewHTTPDownloadTransport(hc)), DownloadTimeout(5*time.Second))

	if request := <-asked; !strings.HasPrefix(request, "CONNECT newsman.app:443 ") {
		t.Fatal(request)
	}
	var te *TransportError
	if !errors.As(err, &te) || te.TimedOut || !strings.HasPrefix(te.Message, "The download failed: ") {
		t.Fatal(err)
	}
}

func TestTheDownloadTransportStopsWhenTheContextEnds(t *testing.T) {
	site := newDownloadSite(t)
	ctx, cancel := context.WithCancel(bg)
	cancel()

	var err error
	for _, err = range ReadCSVRows(ctx, site.URL+"/subscribed.csv") {
		break
	}

	var te *TransportError
	if !errors.As(err, &te) || te.Code != "CANCELED" || !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
