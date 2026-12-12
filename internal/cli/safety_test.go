package cli

import (
	"testing"

	"github.com/Newsman/newsman-sdk-go/newsmantest"
)

// Read-only mode, confirmation, unknown operations and options without their value.

var (
	saveArgs   = []string{"api", "subscriber.saveSubscribe", "--list_id=5", "--email=a@newsman.dev", "--ip=0.0.0.0"}
	deleteArgs = []string{"api", "segment.delete", "--segment_id=9"}
	sendArgs   = []string{"api", "newsletter.confirm", "--newsletter_id=9"}
)

func with(args []string, more ...string) []string {
	return append(append([]string{}, args...), more...)
}

// -- read-only mode --

func TestReadOnlyModeRefusesAWriteOperationWithoutSendingIt(t *testing.T) {
	run := runCLI(t, with(saveArgs, "--read-only"))

	equal(t, run.code, 7)
	equal(t, run.err, "Error: Read-only mode: subscriber.saveSubscribe changes data, so it was not run.\n")
	nothingSent(t, run.api)
}

func TestReadOnlyModeRefusesAWriteOperationWithTheEnvironmentVariable(t *testing.T) {
	for _, value := range []string{"1", "true", "YES", "on"} {
		env := tokenEnv()
		env["NEWSMAN_READ_ONLY"] = value
		run := runCLI(t, saveArgs, withEnv(env))

		equal(t, run.code, 7)
		nothingSent(t, run.api)
	}
}

func TestReadOnlyModeStillAllowsReadOperations(t *testing.T) {
	api := newsmantest.New().Reply([]any{})
	run := runCLI(t, []string{"api", "list.all", "--read-only"}, withAPI(api))

	equal(t, run.code, 0)
	equal(t, len(api.Requests()), 1)
}

func TestReadOnlyModeRefusesAConfirmedDeleteToo(t *testing.T) {
	run := runCLI(t, with(deleteArgs, "--read-only", "--yes"))

	equal(t, run.code, 7)
	nothingSent(t, run.api)
}

func TestReadOnlyModeLetsADryRunThroughAndItSendsNothing(t *testing.T) {
	run := runCLI(t, with(deleteArgs, "--read-only", "--dry-run"))

	equal(t, run.code, 0)
	equal(t, field(t, decoded(t, run.out), "dry_run"), any(true))
	equal(t, field(t, decoded(t, run.out), "effect"), any("delete"))
	nothingSent(t, run.api)
}

// -- confirmation --

func TestRefusesADeleteWithoutYesWhenNobodyIsAtTheKeyboard(t *testing.T) {
	run := runCLI(t, deleteArgs)

	equal(t, run.code, 7)
	contains(t, run.err, "segment.delete removes data, unsubscribes or cancels, and may not be undoable. "+
		"Nothing was done. Add --yes to run it, or --dry-run to see the request.")
	nothingSent(t, run.api)
}

func TestRefusesASendWithoutYesAndTheRefusalCanBeJSON(t *testing.T) {
	run := runCLI(t, with(sendArgs, "--json"))

	equal(t, run.code, 7)
	failure := field(t, decoded(t, run.err), "error")
	equal(t, field(t, failure, "type"), any("refused"))
	sameJSON(t, field(t, failure, "exit_code"), 7)
	contains(t, field(t, failure, "message").(string), "makes NewsMAN send messages to people")
	nothingSent(t, run.api)
}

func TestTheFlagConfirmsADelete(t *testing.T) {
	for _, flag := range []string{"--yes", "-y"} {
		api := newsmantest.New().Reply(true)
		run := runCLI(t, with(deleteArgs, flag), withAPI(api))

		equal(t, run.code, 0)
		equal(t, len(api.Requests()), 1)
	}
}

func TestAPersonAtTheKeyboardConfirmsByTyping(t *testing.T) {
	for _, typed := range []string{"yes\n", "Y\n", " Yes \r\n"} {
		api := newsmantest.New().Reply(true)
		run := runCLI(t, deleteArgs, withAPI(api), interactive(), withStdin(typed))

		equal(t, run.code, 0)
		contains(t, run.err, "segment.delete removes data")
		contains(t, run.err, `Run it? Type "yes" to go on:`)
		equal(t, len(api.Requests()), 1)
	}
}

func TestAPersonAnsweringOtherwiseRefusesTheOperation(t *testing.T) {
	for _, typed := range []string{"no\n", "\n", ""} {
		run := runCLI(t, deleteArgs, interactive(), withStdin(typed))

		equal(t, run.code, 7)
		contains(t, run.err, "Not confirmed. Nothing was done.")
		nothingSent(t, run.api)
	}
}

func TestAPlainWriteNeedsNoConfirmation(t *testing.T) {
	api := newsmantest.New().Reply(77)
	run := runCLI(t, saveArgs, withAPI(api))

	equal(t, run.code, 0)
}

// -- an operation this version does not know --

func TestAnUnknownOperationIsAUsageErrorWithoutForce(t *testing.T) {
	run := runCLI(t, []string{"api", "future.thing"})

	equal(t, run.code, 2)
	contains(t, run.err, `Unknown operation "future.thing".`)
	contains(t, run.err, "add --force to call it anyway")
}

func TestAnUnknownOperationIsRefusedWithForceButWithoutYes(t *testing.T) {
	run := runCLI(t, []string{"api", "future.thing", "--force"})

	equal(t, run.code, 7)
	contains(t, run.err, "is not an operation this version knows, so what it does is not known")
	nothingSent(t, run.api)
}

func TestAnUnknownOperationIsSentAsAPostWithForceAndYesTheValuesAsTyped(t *testing.T) {
	api := newsmantest.New().Reply(map[string]any{"ok": true})
	run := runCLI(t, []string{"api", "future.thing", "--force", "--yes", "--size=3", `--tags:json=["a"]`}, withAPI(api))

	equal(t, run.code, 0)
	equal(t, last(t, api).Method, "POST")
	equal(t, last(t, api).URL, "https://api.newsman.app/v2/future/thing")
	sameJSON(t, last(t, api).Params, map[string]any{"size": "3", "tags": []any{"a"}})
}

// -- an option without its value --

func TestAnOptionWithoutItsValueDoesNotSwallowTheOptionThatFollows(t *testing.T) {
	for _, following := range []string{"--dry-run", "--read-only", "-y", "--yes"} {
		run := runCLI(t, with(saveArgs, "--firstname", following))

		equal(t, run.code, 2)
		contains(t, run.err, `The option --firstname needs a value, and "`+following+`" follows it.`)
		nothingSent(t, run.api)
	}
}

func TestTakesAValueThatStartsWithADashInBothForms(t *testing.T) {
	api := newsmantest.New().Reply(1).Reply(1)
	runCLI(t, with(saveArgs, "--firstname=-Ana"), withAPI(api))
	runCLI(t, with(saveArgs, "--firstname", "-Ana"), withAPI(api))

	requests := api.Requests()
	equal(t, requests[0].Params["firstname"], any("-Ana"))
	equal(t, requests[1].Params["firstname"], any("-Ana"))
}

func TestAFlagTakesNoValueButMayBeSwitchedOff(t *testing.T) {
	refused := runCLI(t, with(saveArgs, "--dry-run=maybe"))
	equal(t, refused.code, 2)
	contains(t, refused.err, "The option --dry-run takes no value.")

	api := newsmantest.New().Reply(1)
	run := runCLI(t, with(saveArgs, "--dry-run=false"), withAPI(api))
	equal(t, run.code, 0)
	equal(t, len(api.Requests()), 1)
}
