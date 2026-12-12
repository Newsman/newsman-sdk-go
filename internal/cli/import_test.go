package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Newsman/newsman-sdk-go/newsmantest"
)

// newsman import: subscribers from a CSV, JSON Lines or JSON file.

// writeFile writes a file as it is given, line ends included.
func writeFile(t *testing.T, path, text string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// peopleFolder holds the files of the tests.
func peopleFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "people.csv"), "\ufeffEmail;FirstName;City;\r\n a@x.ro ;Ana;Cluj\r\n;Nobody;Arad\r\n\r\nb@x.ro;;\"Ia;și\"\r\n")
	writeFile(t, filepath.Join(dir, "people.jsonl"), "{\"email\":\"a@x.ro\",\"firstname\":\"Ana\"}\n\n{\"firstname\":\"No address\"}\n")
	writeFile(t, filepath.Join(dir, "people.json"), `[{"email":"a@x.ro"},{"email":"b@x.ro","city":"Arad"},{"email":" "},7]`)
	return dir
}

// linesOf are the subscribers the last call sent, one JSON object per line.
func linesOf(t *testing.T, api *newsmantest.MockAPI) []any {
	t.Helper()
	text, _ := last(t, api).Params["json_lines"].(string)
	var out []any
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		var v any
		if err := json.Unmarshal([]byte(line), &v); err != nil {
			t.Fatalf("line %q: %v", line, err)
		}
		out = append(out, v)
	}
	return out
}

func TestImportsACSVFileAndPrintsTheImportID(t *testing.T) {
	folder := peopleFolder(t)
	api := newsmantest.New().Reply([]any{"imp1"})
	run := runCLI(t, []string{"import", "5", filepath.Join(folder, "people.csv")}, withAPI(api))

	equal(t, run.code, 0)
	equal(t, run.out, "imp1\n")
	contains(t, run.err, "2 subscribers sent in 1 call(s), 1 line(s) without an email skipped.")
	contains(t, run.err, "newsman api import.status --import_id=ID")
}

func TestSendsACSVFileAsJSONLinesWithTheListAndTheSegment(t *testing.T) {
	folder := peopleFolder(t)
	api := newsmantest.New().Reply([]any{"imp1"})
	runCLI(t, []string{"import", "5", filepath.Join(folder, "people.csv"), "--segment=12", "--segment", "13"}, withAPI(api))

	equal(t, last(t, api).Operation, "import.jsonl")
	sameJSON(t, last(t, api).Params["list_id"], 5)
	sameJSON(t, last(t, api).Params["segments"], []any{12, 13})
}

func TestSendsTheCSVRowsWithoutTheByteOrderMarkSplitAtSemicolonsAndTrimmed(t *testing.T) {
	folder := peopleFolder(t)
	api := newsmantest.New().Reply([]any{"imp1"})
	runCLI(t, []string{"import", "5", filepath.Join(folder, "people.csv")}, withAPI(api))

	sameJSON(t, linesOf(t, api), []any{
		map[string]any{"email": "a@x.ro", "firstname": "Ana", "City": "Cluj"},
		map[string]any{"email": "b@x.ro", "City": "Ia;și"},
	})
}

func TestReadsAQuotedFirstColumnAfterTheByteOrderMark(t *testing.T) {
	file := writeFile(t, filepath.Join(t.TempDir(), "quoted.csv"), "\ufeff\"email\";\"city\"\n\"a@x.ro\";\"Cluj\"\n\"b@x.ro\";\"Arad\"\n")
	api := newsmantest.New().Reply([]any{"imp1"})
	run := runCLI(t, []string{"import", "5", file}, withAPI(api))

	equal(t, run.code, 0)
	sameJSON(t, linesOf(t, api), []any{
		map[string]any{"email": "a@x.ro", "city": "Cluj"},
		map[string]any{"email": "b@x.ro", "city": "Arad"},
	})
}

func TestReadsACSVFileWithCommasAndOneWithTabs(t *testing.T) {
	dir := t.TempDir()
	comma := writeFile(t, filepath.Join(dir, "comma.csv"), "email,lastname\na@x.ro,\"Pop, Ana\"\nb@x.ro,Rus")
	tab := writeFile(t, filepath.Join(dir, "tab.csv"), "email\tlastname\na@x.ro\tPop\nb@x.ro\tRus\n")
	api := newsmantest.New().Reply([]any{"imp1"}).Reply([]any{"imp2"})

	runCLI(t, []string{"import", "5", comma}, withAPI(api))
	sameJSON(t, linesOf(t, api), []any{
		map[string]any{"email": "a@x.ro", "lastname": "Pop, Ana"},
		map[string]any{"email": "b@x.ro", "lastname": "Rus"},
	})
	runCLI(t, []string{"import", "5", tab}, withAPI(api))
	sameJSON(t, linesOf(t, api), []any{
		map[string]any{"email": "a@x.ro", "lastname": "Pop"},
		map[string]any{"email": "b@x.ro", "lastname": "Rus"},
	})
}

func TestReadsACSVFileWithOneLineAndNoLineEnd(t *testing.T) {
	onlyHeader := runCLI(t, []string{"import", "5", writeFile(t, filepath.Join(t.TempDir(), "header.csv"), "email;city")})

	equal(t, onlyHeader.code, 0)
	contains(t, onlyHeader.err, "0 subscribers sent in 0 call(s).")
	nothingSent(t, onlyHeader.api)
}

func TestImportsAJSONFile(t *testing.T) {
	folder := peopleFolder(t)
	api := newsmantest.New().Reply([]any{"imp1"})
	run := runCLI(t, []string{"import", "5", filepath.Join(folder, "people.json"), "--json"}, withAPI(api))

	sameJSON(t, decoded(t, run.out), map[string]any{"import_ids": []any{"imp1"}, "subscribers": 2, "skipped": 2})
	sameJSON(t, linesOf(t, api), []any{map[string]any{"email": "a@x.ro"}, map[string]any{"email": "b@x.ro", "city": "Arad"}})
}

func TestStartsTheImportLaterWithDelay(t *testing.T) {
	folder := peopleFolder(t)
	api := newsmantest.New().Reply([]any{"imp1"})
	runCLI(t, []string{"import", "5", filepath.Join(folder, "people.json"), "--delay=120"}, withAPI(api))

	equal(t, last(t, api).Operation, "import.schedulejsonl")
	sameJSON(t, last(t, api).Params["delay"], 120)
}

func TestImportsAJSONLinesFileAndWaitsForTheResult(t *testing.T) {
	folder := peopleFolder(t)
	api := newsmantest.New().
		Reply([]any{"imp2"}).
		Reply(map[string]any{"status": "finished", "total_rows": 1, "data": map[string]any{"new": 1, "updated": 0, "invalid": 0}})
	run := runCLI(t, []string{"import", "5", filepath.Join(folder, "people.jsonl"), "--wait", "--json"}, withAPI(api))
	result := decoded(t, run.out)

	equal(t, run.code, 0)
	sameJSON(t, field(t, result, "import_ids"), []any{"imp2"})
	sameJSON(t, field(t, result, "subscribers"), 1)
	sameJSON(t, field(t, result, "skipped"), 1)
	equal(t, field(t, result, "statuses", "imp2", "status"), any("finished"))
	equal(t, api.Requests()[1].Operation, "import.status")
}

func TestPrintsTheResultOfAWaitedImportAsATable(t *testing.T) {
	folder := peopleFolder(t)
	api := newsmantest.New().
		Reply([]any{"imp2"}).
		Reply(map[string]any{"status": "finished", "data": map[string]any{"new": 1, "updated": 2, "invalid": 3}})
	run := runCLI(t, []string{"import", "5", filepath.Join(folder, "people.jsonl"), "--wait"}, withAPI(api))

	equal(t, run.out, "IMPORT  STATUS    NEW  UPDATED  INVALID\nimp2    finished  1    2        3\n")
}

func TestGivesTheAPIExitCodeForAnImportThatEndsInAnError(t *testing.T) {
	folder := peopleFolder(t)
	api := newsmantest.New().Reply([]any{"imp2"}).Reply(map[string]any{"status": "error", "data": map[string]any{}})
	run := runCLI(t, []string{"import", "5", filepath.Join(folder, "people.jsonl"), "--wait"}, withAPI(api))

	equal(t, run.code, 4)
	contains(t, run.err, "Not every import finished: see the status above.")
}

func TestWaitsNoLongerThanTheWaitTimeoutWithoutSleepingForReal(t *testing.T) {
	folder := peopleFolder(t)
	now := time.Unix(0, 0)
	clock := func() time.Time {
		// Every look at the clock is four seconds after the one before.
		now = now.Add(4 * time.Second)
		return now
	}
	api := newsmantest.New().Reply([]any{"imp2"}).Always(func(newsmantest.RecordedRequest) any {
		return map[string]any{"status": "processing", "data": map[string]any{}}
	})
	run := runCLI(t, []string{"import", "5", filepath.Join(folder, "people.jsonl"), "--wait", "--wait-timeout=20"}, withAPI(api), withClock(clock))

	equal(t, run.code, 4)
	contains(t, run.out, "imp2    processing  0    0        0\n")
	// The import call, then the status asked a few times until the time is up.
	if n := len(api.Requests()); n < 2 || n > 6 {
		t.Fatalf("%d requests", n)
	}
}

func TestAFileThatCannotBeReadIsAUsageError(t *testing.T) {
	folder := peopleFolder(t)
	for name, file := range map[string]string{"a missing file": "nope.csv", "a directory": "."} {
		t.Run(name, func(t *testing.T) {
			run := runCLI(t, []string{"import", "5", filepath.Join(folder, file)})

			equal(t, run.code, 2)
			contains(t, run.err, "cannot be read")
			nothingSent(t, run.api)
		})
	}
}

func TestWithoutAFileShowsHowTheCommandIsUsed(t *testing.T) {
	run := runCLI(t, []string{"import", "5"})

	equal(t, run.code, 2)
	contains(t, run.err, "Usage: newsman import <list_id> <file>.")
}

func TestAJSONFileThatHoldsNoListIsAUsageError(t *testing.T) {
	dir := t.TempDir()
	for _, content := range []string{"5", `"a@x.ro"`, "null", "{"} {
		run := runCLI(t, []string{"import", "5", writeFile(t, filepath.Join(dir, "odd.json"), content)})

		equal(t, run.code, 2)
		contains(t, run.err, "is not a JSON list of subscribers.")
		nothingSent(t, run.api)
	}
}

func TestACSVFileWithoutAnEmailColumnIsAUsageErrorAndNothingIsSent(t *testing.T) {
	run := runCLI(t, []string{"import", "5", writeFile(t, filepath.Join(t.TempDir(), "bad.csv"), "name,city\nAna,Cluj\n")})

	equal(t, run.code, 2)
	contains(t, run.err, `must name the columns, and one of them must be "email"`)
	nothingSent(t, run.api)
}

func TestAnEmptyFileAndAJSONLinesFileWithABrokenLineAreUsageErrors(t *testing.T) {
	dir := t.TempDir()
	empty := runCLI(t, []string{"import", "5", writeFile(t, filepath.Join(dir, "empty.csv"), "")})
	equal(t, empty.code, 2)
	contains(t, empty.err, "is empty")

	broken := runCLI(t, []string{"import", "5", writeFile(t, filepath.Join(dir, "broken.jsonl"), "{\"email\":\"a@x.ro\"}\nnot json\n")})
	equal(t, broken.code, 2)
	contains(t, broken.err, "Line 2 of")
	nothingSent(t, broken.api)
}

func TestIsRefusedInReadOnlyMode(t *testing.T) {
	folder := peopleFolder(t)
	run := runCLI(t, []string{"import", "5", filepath.Join(folder, "people.csv"), "--read-only"})

	equal(t, run.code, 7)
	nothingSent(t, run.api)
}

func TestNamesTheImportsAlreadyQueuedWhenItStopsPartWayAndFailsAsItsCause(t *testing.T) {
	// More rows than one call takes (50000), so there is a second call to fail.
	var rows strings.Builder
	rows.WriteString("email\n")
	for n := range 50001 {
		rows.WriteString("u" + itoa(n) + "@x.ro\n")
	}
	api := newsmantest.New().Reply([]any{"imp1"}).ReplyError(15, "Too many requests")
	run := runCLI(t, []string{"import", "5", writeFile(t, filepath.Join(t.TempDir(), "many.csv"), rows.String())}, withAPI(api))

	equal(t, run.code, 5)
	equal(t, run.out, "")
	contains(t, run.err, "The first 50000 subscribers were sent; NewsMAN is importing them as: imp1.")
	contains(t, run.err, "Too many requests")
	equal(t, len(api.Requests()), 2)
}

func TestReadsACSVFileLongerThanOnePieceWithACharacterCutAtTheEndOfAPiece(t *testing.T) {
	// Not in the other tools' tests: the file is read in pieces of bytes, so a character may be
	// cut in two at the end of a piece.
	header, start := "email,city\n", "a@x.ro,"
	padding := strings.Repeat("y", filePiece-1-len(header)-len(start))
	text := header + start + padding + "ș\nb@x.ro,Iași\n" // "ș" lies across the end of the piece
	api := newsmantest.New().Reply([]any{"imp1"})
	run := runCLI(t, []string{"import", "5", writeFile(t, filepath.Join(t.TempDir(), "long.csv"), text)}, withAPI(api))

	equal(t, run.code, 0)
	sameJSON(t, linesOf(t, api), []any{
		map[string]any{"email": "a@x.ro", "city": padding + "ș"},
		map[string]any{"email": "b@x.ro", "city": "Iași"},
	})
}
