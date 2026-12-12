package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Newsman/newsman-sdk-go"
	"github.com/Newsman/newsman-sdk-go/newsmantest"
)

// newsman api: calling any operation from the command line.

func TestPrintsTheResultOfAReadOperation(t *testing.T) {
	api := newsmantest.New().Reply([]any{map[string]any{"list_id": 5, "list_name": "Main"}})
	run := runCLI(t, []string{"api", "list.all"}, withAPI(api))

	equal(t, run.code, 0)
	sameJSON(t, decoded(t, run.out), []any{map[string]any{"list_id": 5, "list_name": "Main"}})
	contains(t, run.out, "\n    ")
	equal(t, run.err, "")
}

func TestSendsAReadOperationAsGetWithTheParametersInTheURL(t *testing.T) {
	api := newsmantest.New().Reply(map[string]any{"email": "john@example.org"})
	runCLI(t, []string{"api", "subscriber.getByEmail", "--list_id=1000", "--email", "john@example.org"}, withAPI(api))

	request := last(t, api)
	equal(t, request.Method, "GET")
	equal(t, request.URL, "https://api.newsman.app/v2/subscriber/getByEmail?list_id=1000&email=john%40example.org")
}

func TestCarriesTheTokenAndAnAgentThatNamesTheCommandLineTool(t *testing.T) {
	api := newsmantest.New().Reply([]any{})
	runCLI(t, []string{"api", "list.all"}, withAPI(api))

	header := last(t, api).Header
	equal(t, header.Get("Authorization"), "Bearer "+testToken)
	agent := regexp.MustCompile(`^newsman-sdk-go/` + regexp.QuoteMeta(newsman.Version) + ` go/\d+\.\d+\S* cli$`)
	if !agent.MatchString(header.Get("User-Agent")) {
		t.Fatalf("User-Agent: %q", header.Get("User-Agent"))
	}
}

func TestTakesTypedValuesJSONValuesFilesAndDashesForUnderscores(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "name.txt")
	if err := os.WriteFile(name, []byte("From a file"), 0o600); err != nil {
		t.Fatal(err)
	}
	api := newsmantest.New().Reply(77)
	run := runCLI(t, []string{
		"api", "subscriber.saveSubscribe", "--list-id=1000", "--email=a@newsman.dev",
		"--firstname:file=" + name, "--lastname:json=null", "--ip=0.0.0.0",
		`--props={"city":"Cluj","age":30}`, "--compact",
	}, withAPI(api))

	equal(t, run.code, 0)
	equal(t, run.out, "77\n")
	equal(t, last(t, api).Method, "POST")
	sameJSON(t, last(t, api).Params, map[string]any{
		"list_id": 1000, "email": "a@newsman.dev", "firstname": "From a file", "lastname": nil,
		"ip": "0.0.0.0", "props": map[string]any{"city": "Cluj", "age": 30},
	})
}

func TestKeepsDigitsATextForATextParameterAndTakesTrueAndFalseAsBooleans(t *testing.T) {
	coupon := runCLI(t, []string{
		"api", "coupons.addCoupon", "--list-id=1000", "--name=2026", "--type=0", "--status=1",
		"--type-data={}", "--expire=False", "--dry-run",
	})
	// A text of digits travels in quotes, so NewsMAN keeps it a text; a number does not.
	sameJSON(t, field(t, decoded(t, coupon.out), "body"), map[string]any{
		"list_id": 1000, "name": `"2026"`, "type": `"0"`, "status": 1, "type_data": map[string]any{}, "expire": false,
	})

	variant := runCLI(t, []string{
		"api", "abtest.createVariant", "--newsletter-id=7", "--html=True", "--text=false", "--props=[]", "--dry-run",
	})
	sameJSON(t, field(t, decoded(t, variant.out), "body"), map[string]any{
		"newsletter_id": 7, "html": true, "text": false, "props": []any{},
	})
}

func TestTakesNullAndAnEmptyValueWhereAParameterMayBeNullAndAListAsJSON(t *testing.T) {
	body := func(segments string) any {
		run := runCLI(t, []string{"api", "import.jsonl", "--list-id=5", "--segments=" + segments, "--json-lines=x", "--dry-run"})
		return field(t, decoded(t, run.out), "body", "segments")
	}

	equal(t, body("null"), nil)
	equal(t, body("NULL"), nil)
	equal(t, body(""), nil)
	sameJSON(t, body("[3, 4]"), []any{3, 4})

	wrong := runCLI(t, []string{"api", "import.jsonl", "--list-id=5", "--segments=abc", "--json-lines=x", "--dry-run"})
	equal(t, wrong.code, 2)
	contains(t, wrong.err, `--segments takes array or null; "abc" is not one.`)
}

func TestKeepsATextThatLooksLikeAListATextWhereTheParameterIsAText(t *testing.T) {
	run := runCLI(t, []string{
		"api", "coupons.addCoupon", "--list-id=1000", "--name=[1]", "--type=x", "--status=1",
		"--type-data={}", "--expire=false", "--dry-run",
	})

	// In quotes: the SDK keeps it a text on its way to NewsMAN.
	equal(t, field(t, decoded(t, run.out), "body", "name"), any(`"[1]"`))
}

func TestKeepsTheWordTrueATextWhereTheParameterIsAText(t *testing.T) {
	run := runCLI(t, []string{
		"api", "coupons.addCoupon", "--list-id=1000", "--name=true", "--type=x", "--status=1",
		"--type-data={}", "--expire=false", "--dry-run",
	})

	equal(t, field(t, decoded(t, run.out), "body", "name"), any(`"true"`))
}

func TestTakesAShortOptionWithItsValueAfterTheEqualsSign(t *testing.T) {
	run := runCLI(t, []string{"api", "subscriber.getByEmail", "-p=list_id=5", "-p=email=a@b.ro", "--dry-run"})

	equal(t, run.code, 0)
	contains(t, field(t, decoded(t, run.out), "url").(string), "list_id=5&email=a%40b.ro")
}

func TestTakesWhatFollowsTwoDashesAsArgumentsNeverAsOptions(t *testing.T) {
	in, err := parseInput([]string{"api", "--compact", "--", "--dry-run", "list.all"})
	if err != nil {
		t.Fatal(err)
	}

	equal(t, in.command(), "api")
	equal(t, in.argumentCount(), 2)
	first, _ := in.argument(0)
	second, _ := in.argument(1)
	equal(t, first, "--dry-run")
	equal(t, second, "list.all")
	equal(t, in.flag("compact"), true)
	equal(t, in.flag("dry-run"), false)
}

func TestSendsARequiredParameterThatMayBeNullAsNullWhenItIsLeftOut(t *testing.T) {
	api := newsmantest.New().Reply(77)
	runCLI(t, []string{"api", "subscriber.saveSubscribe", "--list_id=1", "--email=a@newsman.dev", "--ip=0.0.0.0"}, withAPI(api))

	sameJSON(t, last(t, api).Params, map[string]any{
		"list_id": 1, "email": "a@newsman.dev", "firstname": nil, "lastname": nil, "ip": "0.0.0.0", "props": nil,
	})
}

func TestReadsTheParametersFromTheStandardInputAndOptionsOverrideThem(t *testing.T) {
	api := newsmantest.New().Reply(map[string]any{})
	runCLI(t, []string{"api", "subscriber.getByEmail", "--data=-", "--email=b@newsman.dev"},
		withAPI(api), withStdin(`{"list_id": 9, "email": "a@newsman.dev"}`))

	sameJSON(t, last(t, api).Params, map[string]any{"list_id": "9", "email": "b@newsman.dev"})
}

func TestReadsTheParametersFromAFileAndTakesPForANameThatClashesWithAnOption(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data.json")
	if err := os.WriteFile(data, []byte(`{"list_id": 9}`), 0o600); err != nil {
		t.Fatal(err)
	}
	api := newsmantest.New().Reply(map[string]any{})
	runCLI(t, []string{"api", "subscriber.getByEmail", "--data=@" + data, "-p", "email=a@newsman.dev"}, withAPI(api))

	sameJSON(t, last(t, api).Params, map[string]any{"list_id": "9", "email": "a@newsman.dev"})
}

func TestIsAUsageErrorAndNothingIsSent(t *testing.T) {
	cases := map[string][]string{
		"no operation":                        {"api"},
		"an unknown parameter":                {"api", "list.all", "--nope=1"},
		"a missing parameter":                 {"api", "subscriber.getByEmail", "--list_id=1"},
		"a value of the wrong kind":           {"api", "import.csvfile", "--list_id=1", "--segments=abc", "--csv_data=x"},
		"JSON that is not":                    {"api", "subscriber.getByEmail", "--list_id:json={", "--email=a@b.ro"},
		"a file that is not there":            {"api", "subscriber.getByEmail", "--list_id=1", "--email:file=/nonexistent/x"},
		"data that is a list":                 {"api", "list.all", "--data=[1]"},
		"data that is a number":               {"api", "list.all", "--data=5"},
		"data that is null":                   {"api", "list.all", "--data=null"},
		"-p without a name":                   {"api", "list.all", "-p", "=1"},
		"--all on an operation without pages": {"api", "list.all", "--all"},
		"a page size that is not a number":    {"api", "newsletter.all", "--list_id=1", "--all", "--page-size=x"},
		"an option without its value":         {"api", "subscriber.getByEmail", "--list_id"},
	}
	for name, argv := range cases {
		t.Run(name, func(t *testing.T) {
			run := runCLI(t, argv)

			equal(t, run.code, 2)
			equal(t, run.out, "")
			if !strings.HasPrefix(run.err, "Error: ") {
				t.Fatalf("stderr: %q", run.err)
			}
			nothingSent(t, run.api)
		})
	}
}

func TestJSONWithValuesThatAreNotJSONIsRefused(t *testing.T) {
	for _, value := range []string{"NaN", "Infinity", "-Infinity"} {
		run := runCLI(t, []string{"api", "list.all", `--data={"a": ` + value + `}`, "--dry-run"})
		equal(t, run.code, 2)

		typed := runCLI(t, []string{"api", "subscriber.getByEmail", "--list_id:json=" + value, "--email=a@b.ro", "--dry-run"})
		equal(t, typed.code, 2)
		contains(t, typed.err, "--list_id:json is not valid JSON")
	}
}

func TestRefusesPWithoutAnEqualsSignEvenForAParameterTheOperationHas(t *testing.T) {
	run := runCLI(t, []string{"api", "subscriber.getByEmail", "--list_id=1", "-p", "email"})

	equal(t, run.code, 2)
	if !strings.HasPrefix(run.err, `Error: -p takes name=value; "email" is not.`) {
		t.Fatalf("stderr: %q", run.err)
	}
	nothingSent(t, run.api)
}

func TestNamesTheClosestParameterForAMistypedOne(t *testing.T) {
	run := runCLI(t, []string{"api", "subscriber.getByEmail", "--list_id=1", "--emial=a@b.ro"})

	contains(t, run.err, `subscriber.getByEmail has no parameter "emial". Did you mean "email"?`)
	contains(t, run.err, "Its parameters: list_id, email.")
}

func TestRefusesAPositionalParameterAndNamesTheParametersOfTheOperation(t *testing.T) {
	run := runCLI(t, []string{"api", "subscriber.getByEmail", "1000", "a@b.ro"})

	equal(t, run.code, 2)
	contains(t, run.err, `Unexpected argument "1000". Parameters are given as --name=value.`)
	contains(t, run.err, "subscriber.getByEmail takes --list_id, --email.")
	nothingSent(t, run.api)
}

func TestFollowsAllThePagesUpToTheItemLimitAndPrintsJSONLines(t *testing.T) {
	api := newsmantest.New().
		Reply([]any{map[string]any{"n": 1}, map[string]any{"n": 2}}).
		Reply([]any{map[string]any{"n": 3}, map[string]any{"n": 4}}).
		Reply([]any{map[string]any{"n": 5}})
	run := runCLI(t, []string{"api", "newsletter.all", "--list_id=1", "--all", "--page-size=2", "--max-items=3", "--jsonl"}, withAPI(api))

	equal(t, run.code, 0)
	equal(t, run.out, "{\"n\":1}\n{\"n\":2}\n{\"n\":3}\n")
	requests := api.Requests()
	equal(t, len(requests), 2)
	equal(t, requests[1].Params["start"], any("1"))
	equal(t, requests[1].Params["limit"], any("2"))
}

func TestPrintsEveryItemOfAllThePagesAsOneList(t *testing.T) {
	api := newsmantest.New().Reply([]any{map[string]any{"n": 1}, map[string]any{"n": 2}}).Reply([]any{map[string]any{"n": 3}})
	run := runCLI(t, []string{"api", "newsletter.all", "--list_id=1", "--all", "--page-size=2", "--compact"}, withAPI(api))

	equal(t, run.out, "[{\"n\":1},{\"n\":2},{\"n\":3}]\n")
}

func TestDoesNotAskForThePagingParametersWithAllAlsoWhereTheAPIRequiresThem(t *testing.T) {
	api := newsmantest.New().Reply([]any{map[string]any{"code": "A"}})
	run := runCLI(t, []string{"api", "coupons.getCouponCodes", "--list_id=1", "--coupon_id=c1", "--filter:json=[]", "--all", "--compact"}, withAPI(api))

	equal(t, run.code, 0)
	equal(t, run.out, "[{\"code\":\"A\"}]\n")
	equal(t, last(t, api).Params["start"], any("1"))
	equal(t, last(t, api).Params["limit"], any("1000"))

	without := runCLI(t, []string{"api", "coupons.getCouponCodes", "--list_id=1", "--coupon_id=c1", "--filter:json=[]"})
	equal(t, without.code, 2)
	contains(t, without.err, "coupons.getCouponCodes needs --start, --limit.")
}

func TestPrintsAListOneItemPerLineWithJSONL(t *testing.T) {
	api := newsmantest.New().Reply([]any{map[string]any{"a": 1}, map[string]any{"a": 2}})
	run := runCLI(t, []string{"api", "list.all", "--jsonl"}, withAPI(api))

	equal(t, run.out, "{\"a\":1}\n{\"a\":2}\n")
}

func TestPrintsOnOneLineWithCompactAndAnAnswerThatIsNotAListWithJSONL(t *testing.T) {
	compact := runCLI(t, []string{"api", "list.all", "--compact"}, withAPI(newsmantest.New().Reply([]any{map[string]any{"a": 1}})))
	equal(t, compact.out, "[{\"a\":1}]\n")

	spread := runCLI(t, []string{"api", "list.all"}, withAPI(newsmantest.New().Reply([]any{map[string]any{"a": 1}})))
	equal(t, spread.out, "[\n    {\n        \"a\": 1\n    }\n]\n")

	one := runCLI(t, []string{"api", "list.all", "--jsonl"}, withAPI(newsmantest.New().Reply(map[string]any{"a": map[string]any{"b": 2}})))
	equal(t, one.out, "{\"a\":{\"b\":2}}\n")
}

func TestPrintsTextOutsideASCIIAsItIs(t *testing.T) {
	run := runCLI(t, []string{"api", "list.all", "--compact"}, withAPI(newsmantest.New().Reply([]any{map[string]any{"city": "Iași"}})))

	equal(t, run.out, "[{\"city\":\"Iași\"}]\n")
}

func TestPrintsTheCSVAnswerAsItIsFromTheCSVVariantOfTheOperation(t *testing.T) {
	csv := "newsletter_id,subject\n7,Hello\n"
	api := newsmantest.New().ReplyCSV(csv)
	run := runCLI(t, []string{"api", "newsletter.all", "--list_id=5", "--csv"}, withAPI(api))

	equal(t, run.code, 0)
	equal(t, run.out, csv)
	url, _, _ := strings.Cut(last(t, api).URL, "?")
	equal(t, url, "https://api.newsman.app/v2/newsletter/all.csv")
}

func TestShowsTheCSVRequestOfADryRun(t *testing.T) {
	run := runCLI(t, []string{"api", "newsletter.all", "--list_id=5", "--csv", "--dry-run"})

	equal(t, run.code, 0)
	contains(t, field(t, decoded(t, run.out), "url").(string), "/newsletter/all.csv?")
}

func TestNeedsNoTokenForADryRunAndShowsTheRequestWithoutIt(t *testing.T) {
	run := runCLI(t, []string{"api", "subscriber.saveSubscribe", "--list_id=5", "--email=a@newsman.dev", "--ip=0.0.0.0", "--dry-run"},
		withEnv(map[string]string{}))

	equal(t, run.code, 0)
	sameJSON(t, decoded(t, run.out), map[string]any{
		"dry_run": true, "operation": "subscriber.saveSubscribe", "effect": "write", "http_method": "POST",
		"url": "https://api.newsman.app/v2/subscriber/saveSubscribe",
		"body": map[string]any{
			"list_id": 5, "email": "a@newsman.dev", "firstname": nil, "lastname": nil, "ip": "0.0.0.0", "props": nil,
		},
	})
	equal(t, run.err, "Dry run: nothing was sent.\n")
	nothingSent(t, run.api)
}

func TestNeverShowsTheTokenInADryRun(t *testing.T) {
	run := runCLI(t, []string{"api", "subscriber.getByEmail", "--list_id=5", "--email=a@newsman.dev", "--dry-run", "--quiet"})

	_, key, _ := strings.Cut(testToken, "-")
	notContains(t, run.out+run.err, key)
	equal(t, run.err, "")
	equal(t, field(t, decoded(t, run.out), "http_method"), any("GET"))
	equal(t, field(t, decoded(t, run.out), "body"), nil)
}
