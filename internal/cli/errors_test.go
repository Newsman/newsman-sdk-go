package cli

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Newsman/newsman-sdk-go"
	"github.com/Newsman/newsman-sdk-go/newsmantest"
)

// The exit codes, the errors of a command, and where the settings come from.

// -- exit codes --

func TestExitCodesKeepTheirDocumentedValues(t *testing.T) {
	got := []int{ExitOK, ExitFailure, ExitUsage, ExitAuth, ExitAPI, ExitRateLimit, ExitNetwork, ExitRefused, ExitInterrupted}
	want := []int{0, 1, 2, 3, 4, 5, 6, 7, 130}
	for i := range want {
		equal(t, got[i], want[i])
	}
}

// -- errors of a command --

func TestAnAPIErrorGivesItsExitCodeAndAJSONErrorOfItsType(t *testing.T) {
	cases := []struct {
		code     int
		message  string
		status   int
		exitCode int
		kind     string
	}{
		{15, "Too many requests", 400, 5, "rate_limit"},
		{403, "Invalid API Key", 400, 3, "auth"},
		{21, "Invalid Authorization header", 400, 3, "auth"},
		{403, "API method list.all not allowed for this key", 400, 3, "auth"},
		{404, "List not found", 400, 4, "api"},
		{500, "Internal error", 400, 4, "api"},
		{500, "Internal error", 503, 6, "server"},
	}
	for _, c := range cases {
		t.Run(c.message, func(t *testing.T) {
			api := newsmantest.New().ReplyErrorStatus(c.status, c.code, c.message)
			run := runCLI(t, []string{"api", "list.all", "--json", "--no-retry"}, withAPI(api))

			equal(t, run.code, c.exitCode)
			equal(t, run.out, "")
			sameJSON(t, decoded(t, run.err), map[string]any{"error": map[string]any{
				"type": c.kind, "message": c.message, "exit_code": c.exitCode, "code": c.code, "operation": "list.all",
			}})
		})
	}
}

func TestPrintsAnAPIErrorForPeopleWithTheOperationAndTheCode(t *testing.T) {
	api := newsmantest.New().ReplyError(404, "List not found")
	run := runCLI(t, []string{"api", "list.all"}, withAPI(api))

	equal(t, run.err, "Error: List not found (list.all, code 404)\n")
}

func TestGivesTheNetworkExitCodeForAFailureToReachNewsman(t *testing.T) {
	api := newsmantest.New().FailWith(&newsman.TransportError{Message: "connect ECONNREFUSED", ConnectionFailed: true})
	run := runCLI(t, []string{"api", "list.all", "--no-retry", "--json"}, withAPI(api))

	equal(t, run.code, 6)
	equal(t, field(t, decoded(t, run.err), "error", "type"), any("network"))
}

func TestGivesTheNetworkExitCodeForAnAnswerThatIsNotFromTheAPI(t *testing.T) {
	api := newsmantest.New().ReplyRaw(502, "<html>Bad gateway</html>", http.Header{"Content-Type": {"text/html"}})
	run := runCLI(t, []string{"api", "list.all", "--no-retry"}, withAPI(api))

	equal(t, run.code, 6)
	if !strings.HasPrefix(run.err, "Error: ") {
		t.Fatalf("stderr: %q", run.err)
	}
}

func TestFailsWithoutATokenNamesTheVariableAndSendsNothing(t *testing.T) {
	run := runCLI(t, []string{"api", "list.all"}, withEnv(map[string]string{}))

	equal(t, run.code, 3)
	contains(t, run.err, "No NewsMAN token is configured. Set NEWSMAN_API_TOKEN")
	nothingSent(t, run.api)
}

func TestBuildsNoTokenFromHalfOfThePairAUserIDWithoutAKeyOrTheKeyAlone(t *testing.T) {
	for _, env := range []map[string]string{{"NEWSMAN_USER_ID": "77"}, {"NEWSMAN_API_KEY": "abc123"}} {
		run := runCLI(t, []string{"api", "list.all"}, withEnv(env))

		equal(t, run.code, 3)
		contains(t, run.err, "No NewsMAN token is configured.")
		notContains(t, run.err, "<nil>")
		nothingSent(t, run.api)
	}
}

func TestPrintsAnErrorAsOneLineOfJSONWithJSON(t *testing.T) {
	run := runCLI(t, []string{"api", "list.all", "--json"}, withEnv(map[string]string{}))

	equal(t, run.code, 3)
	equal(t, len(strings.Split(strings.TrimRight(run.err, "\n"), "\n")), 1)
	sameJSON(t, field(t, decoded(t, run.err), "error", "exit_code"), 3)
}

func TestFailsTheSameWayWithAPlaceForProfilesWhereNoneIsSavedYet(t *testing.T) {
	run := runCLI(t, []string{"api", "list.all"}, withEnv(map[string]string{"NEWSMAN_CONFIG": filepath.Join(t.TempDir(), "home", "config.json")}))

	equal(t, run.code, 3)
	contains(t, run.err, "No NewsMAN token is configured.")
	nothingSent(t, run.api)
}

func TestFailsOnAMalformedTokenWithoutSendingAndWithoutShowingIt(t *testing.T) {
	run := runCLI(t, []string{"api", "list.all", "--json"}, withEnv(map[string]string{"NEWSMAN_API_TOKEN": "not a token!"}))

	equal(t, run.code, 3)
	equal(t, field(t, decoded(t, run.err), "error", "type"), any("configuration"))
	contains(t, run.err, "The settings from the environment (NEWSMAN_API_TOKEN) cannot be used")
	notContains(t, run.err, "not a token!")
	nothingSent(t, run.api)
}

func TestFailsOnAnEndpointThatIsNotHTTPSNamingWhereItComesFrom(t *testing.T) {
	run := runCLI(t, []string{"api", "list.all", "--token=" + testToken, "--endpoint=http://api.example.org/"})

	equal(t, run.code, 3)
	contains(t, run.err, "The settings from --token cannot be used")
}

func TestReportsAnErrorNobodyExpectedAsAFailure(t *testing.T) {
	api := newsmantest.New().ReplyWith(func(newsmantest.RecordedRequest) any { return errors.New("boom") })
	run := runCLI(t, []string{"api", "list.all", "--no-retry"}, withAPI(api))

	if run.code != 1 && run.code != 6 {
		t.Fatalf("exit code %d", run.code)
	}
	contains(t, run.err, "boom")
}

type divisionError struct{}

func (divisionError) Error() string { return "boom" }

func TestNamesTheKindOfAnErrorNobodyExpectedAlsoAsJSON(t *testing.T) {
	var out, errOut bytes.Buffer
	app := &App{
		Env: tokenEnv(), Stdout: &out, Stderr: &errOut, Stdin: TextSource("", false),
		NewClient: func(string, ...newsman.Option) (*newsman.Client, error) { return nil, divisionError{} },
	}
	code := app.Run(context.Background(), []string{"api", "list.all", "--no-retry", "--json"})

	equal(t, code, 1)
	sameJSON(t, decoded(t, errOut.String()), map[string]any{
		"error": map[string]any{"type": "failure", "message": "divisionError: boom", "exit_code": 1},
	})
}

// -- where the settings come from --

func TestAnOptionBeatsTheEnvironment(t *testing.T) {
	api := newsmantest.New().Reply([]any{})
	runCLI(t, []string{"api", "list.all", "--token=7-fromoption", "--endpoint=https://eu.example.org/v2"}, withAPI(api),
		withEnv(map[string]string{"NEWSMAN_API_TOKEN": testToken, "NEWSMAN_API_ENDPOINT": "https://env.example.org/v2/"}))

	equal(t, last(t, api).Header.Get("Authorization"), "Bearer 7-fromoption")
	equal(t, last(t, api).URL, "https://eu.example.org/v2/list/all")
}

func TestTheTokenCanBeBuiltFromAUserIDAndAnAPIKeyInTheEnvironment(t *testing.T) {
	api := newsmantest.New().Reply([]any{})
	runCLI(t, []string{"api", "list.all"}, withAPI(api), withEnv(map[string]string{
		"NEWSMAN_USER_ID": "77", "NEWSMAN_API_KEY": "abc123", "NEWSMAN_API_ENDPOINT": "https://env.example.org/v2/",
	}))

	equal(t, last(t, api).Header.Get("Authorization"), "Bearer 77-abc123")
	equal(t, last(t, api).URL, "https://env.example.org/v2/list/all")
}

func TestATimeoutThatIsNotAWholeNumberAboveZeroIsAUsageError(t *testing.T) {
	run := runCLI(t, []string{"api", "list.all", "--timeout=0"})

	equal(t, run.code, 2)
	contains(t, run.err, "--timeout takes a whole number above 0.")
}

func TestTheTimeoutIsGivenToTheClientInSecondsAndNoRetryStopsTheRetries(t *testing.T) {
	api := newsmantest.New().Reply([]any{})
	runCLI(t, []string{"api", "list.all", "--timeout=7"}, withAPI(api))
	equal(t, last(t, api).Timeout, 7*time.Second)

	down := &newsman.TransportError{Message: "down", ConnectionFailed: true}
	failing := newsmantest.New().FailWith(down).Reply([]any{})
	equal(t, runCLI(t, []string{"api", "list.all"}, withAPI(failing)).code, 0)
	equal(t, len(failing.Requests()), 2)

	once := newsmantest.New().FailWith(down).Reply([]any{})
	equal(t, runCLI(t, []string{"api", "list.all", "--no-retry"}, withAPI(once)).code, 6)
	equal(t, len(once.Requests()), 1)
}

// -- the program people run --

func TestCtrlCEndsTheProgramWith130AndPutsTheTerminalBack(t *testing.T) {
	interrupts := make(chan os.Signal, 1)
	interrupts <- os.Interrupt
	restored := false
	stopped := make(chan struct{})
	code := runInterruptible(func(ctx context.Context) int {
		<-ctx.Done()
		close(stopped)
		return 0
	}, interrupts, make(chan struct{}), func() { restored = true })

	equal(t, code, 130)
	equal(t, restored, true)
	<-stopped // the run saw the end of its context and ended
}

func TestAReaderThatLeftEndsTheProgramQuietlyWith0(t *testing.T) {
	left := make(chan struct{})
	close(left)
	stopped := make(chan struct{})
	code := runInterruptible(func(ctx context.Context) int {
		<-ctx.Done()
		close(stopped)
		return 6
	}, make(chan os.Signal), left, func() {})

	equal(t, code, 0)
	<-stopped
}

func TestTheProgramRunsTheToolOnTheRealStreamsAndReturnsItsExitCode(t *testing.T) {
	wrong := runMain(t, "help", "nope")
	equal(t, wrong.code, 2)
	equal(t, wrong.err, "Error: There is no command \"nope\". Run \"newsman help\".\n")

	help := runMain(t, "help", "lists")
	equal(t, help.code, 0)
	contains(t, help.out, "Usage: newsman lists [--json]")
}
