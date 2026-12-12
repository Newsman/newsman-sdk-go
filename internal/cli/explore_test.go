package cli

import (
	"errors"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"github.com/Newsman/newsman-sdk-go"
	"github.com/Newsman/newsman-sdk-go/reference"
)

// Help, version, list-methods and describe: exploring the API without a token.

var allCommands = []string{
	"api", "describe", "list-methods", "lists", "subscriber", "subscribe", "unsubscribe", "import",
	"send-status", "login", "logout", "profiles", "doctor", "mcp",
}

var noEnv = withEnv(map[string]string{})

// -- help and version --

func TestShowsTheHelpWithoutArgumentsAndNeedsNoTokenForIt(t *testing.T) {
	run := runCLI(t, nil, noEnv)

	equal(t, run.code, 0)
	contains(t, run.out, "NewsMAN command line tool (newsman-sdk-go "+newsman.Version+")")
	contains(t, run.out, "List the "+itoa(len(newsman.Operations()))+" operations of the API")
	contains(t, run.out, "7 refused: read-only, or not confirmed")
}

func TestShowsTheHelpOfACommand(t *testing.T) {
	for _, argv := range [][]string{{"help", "import"}, {"import", "--help"}, {"import", "-h"}} {
		run := runCLI(t, argv, noEnv)

		equal(t, run.code, 0)
		contains(t, run.out, "Usage: newsman import <list_id> <file> [options]")
		contains(t, run.out, "--wait-timeout=SEC")
		contains(t, run.out, `Run "newsman help" for the options every command takes.`)
	}
}

func TestHasAHelpTextForEveryCommandTheMainHelpLists(t *testing.T) {
	main := runCLI(t, []string{"help"}).out
	for _, command := range allCommands {
		contains(t, main, "  "+command)
		run := runCLI(t, []string{"help", command})
		equal(t, run.code, 0)
		contains(t, run.out, "Usage: newsman "+command)
	}
}

func TestTheHelpNamesGoWhereTheOtherToolsNameTheirLanguage(t *testing.T) {
	every := runCLI(t, []string{"help"}).out
	for _, command := range allCommands {
		every += runCLI(t, []string{"help", command}).out
	}

	contains(t, runCLI(t, []string{"help", "doctor"}).out, "Checks the Go setup")
	notContains(t, every, "Node")
	notContains(t, every, "PHP")
	notContains(t, every, "Python")
}

func TestTheHelpOfAnUnknownCommandIsAUsageError(t *testing.T) {
	run := runCLI(t, []string{"help", "nope"})

	equal(t, run.code, 2)
	equal(t, run.err, "Error: There is no command \"nope\". Run \"newsman help\".\n")
}

func TestPrintsTheVersion(t *testing.T) {
	for _, argv := range [][]string{{"version"}, {"--version"}, {"-V"}} {
		run := runCLI(t, argv, noEnv)

		equal(t, run.code, 0)
		equal(t, run.out, "newsman-sdk-go "+newsman.Version+"\n")
	}
}

func TestSuggestsTheCommandForAMistypedOne(t *testing.T) {
	run := runCLI(t, []string{"subscribr"})

	equal(t, run.code, 2)
	contains(t, run.err, `Unknown command "subscribr". Did you mean "subscriber"?`)
}

func TestPointsAnOperationNameGivenAsACommandToNewsmanAPI(t *testing.T) {
	run := runCLI(t, []string{"list.all"})

	equal(t, run.code, 2)
	contains(t, run.err, `"list.all" is an API operation: run "newsman api list.all".`)
}

func TestRunsAsAProgram(t *testing.T) {
	version := runMain(t, "version")
	equal(t, version.code, 0)
	equal(t, version.out, "newsman-sdk-go "+newsman.Version+"\n")
	equal(t, version.err, "")

	wrong := runMain(t, "nope")
	equal(t, wrong.code, 2)
	if !strings.HasPrefix(wrong.err, `Error: Unknown command "nope".`) {
		t.Fatalf("stderr: %q", wrong.err)
	}
}

func TestEndsQuietlyWhenTheReaderOfItsOutputLeaves(t *testing.T) {
	// "newsman list-methods | head": the pipe is closed before everything is written.
	cmd := mainCommand(t, "list-methods", "--json")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stdout.Close()
	errors_, _ := io.ReadAll(stderr)
	err = cmd.Wait()

	var exit *exec.ExitError
	if errors.As(err, &exit) {
		t.Fatalf("exit code %d, stderr %q", exit.ExitCode(), errors_)
	}
	equal(t, string(errors_), "")
}

// -- newsman list-methods --

func TestListsEveryOperationAsATableWithANoteOnTheErrorStream(t *testing.T) {
	run := runCLI(t, []string{"list-methods"}, noEnv)
	lines := strings.Split(strings.TrimRight(run.out, "\n"), "\n")

	equal(t, run.code, 0)
	if !regexp.MustCompile(`^OPERATION +HTTP +EFFECT +SUMMARY$`).MatchString(lines[0]) {
		t.Fatalf("header: %q", lines[0])
	}
	equal(t, len(lines), len(newsman.Operations())+1)
	contains(t, run.err, itoa(len(newsman.Operations()))+" operations.")
}

func TestListsOnlyTheReadOperations(t *testing.T) {
	rows := decoded(t, runCLI(t, []string{"list-methods", "--read", "--json"}).out).([]any)

	if len(rows) <= 50 {
		t.Fatalf("%d rows", len(rows))
	}
	for _, row := range rows {
		equal(t, field(t, row, "effect"), any("read"))
	}
}

func TestListsOnlyTheOperationsThatChangeSomething(t *testing.T) {
	rows := decoded(t, runCLI(t, []string{"list-methods", "--write", "--json"}).out).([]any)

	if len(rows) <= 50 {
		t.Fatalf("%d rows", len(rows))
	}
	effects := map[any]bool{}
	for _, row := range rows {
		effects[field(t, row, "effect")] = true
	}
	equal(t, len(effects), 3)
	for _, e := range []string{"write", "send", "delete"} {
		equal(t, effects[e], true)
	}
}

func TestListsANamespaceAsJSON(t *testing.T) {
	rows := decoded(t, runCLI(t, []string{"list-methods", "segment", "--json"}).out).([]any)

	found := false
	for _, row := range rows {
		if !strings.HasPrefix(field(t, row, "operation").(string), "segment.") {
			t.Fatalf("row %v", row)
		}
		if canonical(t, row) == canonical(t, map[string]any{
			"operation": "segment.delete", "http_method": "POST", "effect": "delete", "summary": "Removes a segment from the database",
		}) {
			found = true
		}
	}
	equal(t, found, true)
}

func TestFiltersBySearchTextAndPrintsOnlyTheNames(t *testing.T) {
	run := runCLI(t, []string{"methods", "subscriber", "--search=UNSUBSCRIBE", "--names"})

	found := false
	for _, line := range strings.Split(strings.TrimSpace(run.out), "\n") {
		found = found || line == "subscriber.saveUnsubscribe"
	}
	equal(t, found, true)
	notContains(t, run.out, "subscriber.getByEmail")
	notContains(t, run.out, " ")
}

func TestCutsASummaryLongerThan90CharactersAndLeavesAShorterOneWhole(t *testing.T) {
	lines := strings.Split(runCLI(t, []string{"list-methods", "automation"}).out, "\n")
	var long, short string
	for _, line := range lines {
		if strings.HasPrefix(line, "automation.all ") {
			long = line
		}
		if strings.HasPrefix(line, "automation.getWorkflow ") {
			short = line
		}
	}

	// The summary of automation.all has 123 characters: 87 are kept, then "...".
	if !strings.HasSuffix(long, " Returns a list of workflows with name $name, type $type, status $status updated between...") {
		t.Fatalf("long: %q", long)
	}
	if !strings.HasSuffix(short, " Returns data for the specified workflow") {
		t.Fatalf("short: %q", short)
	}
}

func TestAnUnknownNamespaceIsAUsageError(t *testing.T) {
	run := runCLI(t, []string{"list-methods", "nope"})

	equal(t, run.code, 2)
	contains(t, run.err, `Unknown namespace "nope". The namespaces: `)
}

func TestAnUnknownOptionIsAUsageError(t *testing.T) {
	run := runCLI(t, []string{"list-methods", "--nope=1"})

	equal(t, run.code, 2)
	equal(t, run.err, "Error: Unknown option --nope. Run \"newsman help list-methods\".\n")
}

// -- newsman describe --

func TestShowsTheParametersAndAnExample(t *testing.T) {
	run := runCLI(t, []string{"describe", "subscriber.getByEmail"}, noEnv)

	equal(t, run.code, 0)
	if !strings.HasPrefix(run.out, "subscriber.getByEmail   GET   read\n") {
		t.Fatalf("out: %q", run.out)
	}
	contains(t, run.out, "Parameters\n  --list_id   integer | string   required")
	contains(t, run.out, "\nAnswer\n")
	contains(t, run.out, "\nErrors\n")
	if !regexp.MustCompile(`\nExample\n {2}newsman api subscriber\.getByEmail --list_id=\S+ --email=\S+\n$`).MatchString(run.out) {
		t.Fatalf("out: %q", run.out)
	}
}

func TestPrintsTheDescriptionsTheReferenceHasOperationParameterAndAnswer(t *testing.T) {
	spaces := regexp.MustCompile(`\s+`)
	squeezed := func(text string) string { return spaces.ReplaceAllString(text, " ") }

	checked := 0
	for _, operation := range []string{"subscriber.saveSubscribe", "import.jsonl", "newsletter.all"} {
		info := decoded(t, runCLI(t, []string{"describe", operation, "--json"}, noEnv).out)
		out := squeezed(runCLI(t, []string{"describe", operation}, noEnv).out)
		summary := field(t, info, "summary").(string)
		description := field(t, info, "description").(string)
		texts := []string{summary, field(t, info, "returns", "description").(string)}
		if description != summary {
			texts = append(texts, description)
		}
		for _, param := range field(t, info, "params").(map[string]any) {
			texts = append(texts, field(t, param, "description").(string))
		}
		for _, text := range texts {
			if text == "" {
				continue
			}
			// The end too: a description often begins with the words of the summary.
			text = squeezed(text)
			r := []rune(text)
			contains(t, out, string(r[:min(60, len(r))]))
			contains(t, out, string(r[max(0, len(r)-60):]))
			checked++
		}
	}
	if checked <= 5 {
		t.Fatalf("only %d texts checked", checked)
	}
}

func TestPrintsNoEmptyDescriptionAfterTheSummary(t *testing.T) {
	run := runCLI(t, []string{"describe", "abtest.getVariant"})

	if !strings.HasPrefix(run.out, "abtest.getVariant   GET   read\nReturns specific variant of this test\n\nParameters\n") {
		t.Fatalf("out: %q", run.out)
	}
}

func TestPutsAStructuredValueOnOneLineInTheExampleCommand(t *testing.T) {
	run := runCLI(t, []string{"describe", "abtest.createVariant"})

	want := "\nExample\n  newsman api abtest.createVariant --newsletter_id=100010 --html=false" +
		" --text=false --props='{\"subject\":\"The second variant subject\"}'\n"
	if !strings.HasSuffix(run.out, want) {
		t.Fatalf("out: %q", run.out)
	}
}

func TestPutsAStructuredExampleAnswerOnOneLine(t *testing.T) {
	run := runCLI(t, []string{"describe", "list.getIps"})

	contains(t, run.out, "\nAnswer\n  array\n  array List of ips\n  Example: [\"188.40.14.238\"]\n")
}

func TestMarksAnOperationTheReferenceCallsDeprecatedAndNoOther(t *testing.T) {
	// The reference cannot be changed from here: the text is built from a changed description.
	info, _ := reference.Describe("list.all")
	info.Deprecated = true
	if !strings.HasPrefix(describeText(info), "list.all   GET   read   DEPRECATED\n") {
		t.Fatalf("out: %q", describeText(info))
	}

	if !strings.HasPrefix(runCLI(t, []string{"describe", "list.getIps"}).out, "list.getIps   GET   read\n") {
		t.Fatal("list.getIps is marked")
	}
}

func TestBuildsTheExampleFromTheRequiredParametersOnly(t *testing.T) {
	run := runCLI(t, []string{"describe", "automation.stats"}, noEnv)
	example := run.out[strings.LastIndex(run.out, "\nExample\n"):]

	contains(t, example, "newsman api automation.stats --list_id=")
	notContains(t, example, "--days")
}

func TestShowsTheEffectThePagingAndTheParametersAsJSON(t *testing.T) {
	info := decoded(t, runCLI(t, []string{"describe", "subscriber.search", "--json"}).out)

	equal(t, field(t, info, "id"), any("subscriber.search"))
	equal(t, field(t, info, "http"), any("GET"))
	equal(t, field(t, info, "effect"), any("read"))
	equal(t, field(t, info, "paging", "style"), any("page"))
	equal(t, field(t, info, "paging", "position_param"), any("start"))
	equal(t, field(t, info, "paging", "size_param"), any("limit"))
	equal(t, field(t, info, "params", "list_id", "types"), any("integer|string"))
	equal(t, field(t, info, "params", "list_id", "required"), any(true))
	for _, key := range []string{"calls", "seconds"} {
		if !regexp.MustCompile(`^[0-9]+$`).MatchString(string(field(t, info, "rate_limit", key).(jsonNumber))) {
			t.Fatalf("%s is not a whole number", key)
		}
	}
}

func TestSaysHowToGetEveryItemOfAPagedOperationAndThatCSVIsOffered(t *testing.T) {
	run := runCLI(t, []string{"describe", "newsletter.all"})

	contains(t, run.out, "Paged: add --all to get every item (up to 1000 per call).")
	contains(t, run.out, "Also answers as CSV: add --csv.")
	contains(t, runCLI(t, []string{"describe", "transactional.emailHistory"}).out, "(50 to 10000 per call)")
}

func TestShowsTheOwnRateLimitOfAnOperationAndNotTheLimitOfTheWholeAccount(t *testing.T) {
	contains(t, runCLI(t, []string{"describe", "segment.all"}).out, "Rate limit: 20 calls per 60 seconds (segment.all)")
	notContains(t, runCLI(t, []string{"describe", "list.all"}).out, "Rate limit")
}

func TestShowsTheNotesFromPractice(t *testing.T) {
	run := runCLI(t, []string{"describe", "subscriber.saveSubscribe"})

	contains(t, run.out, "Notes (seen in practice, not in NewsMAN's reference)")
	contains(t, run.out, "Addresses at example.com are refused (code 123).")
}

func TestWrapsLongTextsAtAbout100Characters(t *testing.T) {
	run := runCLI(t, []string{"describe", "transactional.messageSend"})

	for _, line := range strings.Split(run.out, "\n") {
		if strings.Contains(line, "Example") || strings.Contains(line, "newsman api") {
			continue
		}
		if n := len([]rune(line)); n > 100 {
			t.Fatalf("%d characters: %q", n, line)
		}
	}
}

func TestSuggestsTheOperationForAMistypedOne(t *testing.T) {
	run := runCLI(t, []string{"describe", "subscriber.getByEmial"})

	equal(t, run.code, 2)
	contains(t, run.err, `Unknown operation "subscriber.getByEmial". Did you mean "subscriber.getByEmail"?`)
}

func TestNeedsAnOperation(t *testing.T) {
	equal(t, runCLI(t, []string{"describe"}).code, 2)
}
