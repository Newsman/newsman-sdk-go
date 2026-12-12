package cli

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Newsman/newsman-sdk-go/newsmantest"
)

// How the tool reads the values typed on the command line.

func TestRefusesTextWhereOnlyANumberFits(t *testing.T) {
	run := runCLI(t, []string{"api", "list.getSubscribers", "--list_id=5", "--start_page=abc", "--dry-run"})

	equal(t, run.code, 2)
	contains(t, run.err, `--start_page takes integer or null; "abc" is not one`)
	nothingSent(t, run.api)
}

func TestReadsANumberForAParameterTypedNumberAndRefusesTextThere(t *testing.T) {
	// No operation has such a parameter today; the reading is ready for one that comes.
	half, err := convertValue("1.5", "number", "price")
	equal(t, err, nil)
	equal(t, half, any(1.5))
	seven, err := convertValue(" 7 ", "number", "price")
	equal(t, err, nil)
	equal(t, seven, any(int64(7)))

	_, err = convertValue("abc", "number", "price")
	var usageErr *UsageError
	equal(t, errors.As(err, &usageErr), true)
	contains(t, usageErr.Message, `--price takes number; "abc" is not one`)
}

func TestSendsAListIDThatIsNotANumberAsTheTextItIs(t *testing.T) {
	api := newsmantest.New().Reply(map[string]any{"email": "ana@example.com"})
	run := runCLI(t, []string{"subscriber", "mylist", "ana@example.com"}, withAPI(api))

	equal(t, run.code, 0)
	sameJSON(t, last(t, api).Params, map[string]any{"list_id": "mylist", "email": "ana@example.com"})
}

func TestAnImportIsRefusedInReadOnlyMode(t *testing.T) {
	file := filepath.Join(t.TempDir(), "people.csv")
	if err := os.WriteFile(file, []byte("email\nana@example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := runCLI(t, []string{"import", "5", file, "--read-only"})

	equal(t, run.code, 7)
	contains(t, run.err, "Read-only mode: import.jsonl changes data, so it was not run.")
	nothingSent(t, run.api)
}
