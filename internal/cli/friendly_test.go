package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Newsman/newsman-sdk-go/newsmantest"
)

// The commands for common jobs: lists, subscriber, subscribe, unsubscribe, send-status, mcp.

const sendID = "0f2c6a4e-d2b1-11f0-8f3a-5b7d6c9e1a2b"

// -- newsman lists --

func TestListsPrintsATableAndMakesControlCharactersHarmless(t *testing.T) {
	api := newsmantest.New().Reply([]any{
		map[string]any{"list_id": 5, "list_name": "Main", "list_type": "newsletter"},
		map[string]any{"list_id": 16, "list_name": "Evil\u001b[31m\nname", "list_type": "sms"},
	})
	run := runCLI(t, []string{"lists"}, withAPI(api))

	equal(t, run.code, 0)
	equal(t, run.out, "ID  TYPE        NAME\n5   newsletter  Main\n16  sms         Evil [31m name\n")
}

func TestListsPrintsTheAnswerAsItIsWithJSON(t *testing.T) {
	api := newsmantest.New().Reply([]any{map[string]any{"list_id": 5}})
	run := runCLI(t, []string{"lists", "--json", "--compact"}, withAPI(api))

	equal(t, run.out, "[{\"list_id\":5}]\n")
}

// -- newsman subscriber --

// rawAnswer answers with JSON text as it is, so the keys keep their order.
func rawAnswer(text string) *newsmantest.MockAPI {
	return newsmantest.New().ReplyRaw(200, text, nil)
}

func TestSubscriberPrintsTheFieldsOfTheSubscriber(t *testing.T) {
	api := rawAnswer(`{"subscriber_id": 9, "email": "a@x.ro", "props": {"city": "Cluj"}, "active": true}`)
	run := runCLI(t, []string{"subscriber", "5", "a@x.ro"}, withAPI(api))

	equal(t, run.code, 0)
	equal(t, run.out, "FIELD          VALUE\n"+
		"subscriber_id  9\n"+
		"email          a@x.ro\n"+
		"props          {\"city\":\"Cluj\"}\n"+
		"active         true\n")
	equal(t, last(t, api).Operation, "subscriber.getByEmail")
	sameJSON(t, last(t, api).Params, map[string]any{"list_id": "5", "email": "a@x.ro"})
}

func TestSubscriberLeavesTheCellOfAFieldWithoutAValueEmpty(t *testing.T) {
	api := rawAnswer(`{"email": "a@x.ro", "phone": null, "city": "Cluj"}`)
	run := runCLI(t, []string{"subscriber", "5", "a@x.ro"}, withAPI(api))

	equal(t, run.out, "FIELD  VALUE\nemail  a@x.ro\nphone\ncity   Cluj\n")
}

func TestSubscriberPrintsANumberAsTheOtherToolsDo(t *testing.T) {
	api := rawAnswer(`{"score": 4.0, "rate": 0.25, "id": 12345678901234567890}`)
	run := runCLI(t, []string{"subscriber", "5", "a@x.ro"}, withAPI(api))

	equal(t, run.out, "FIELD  VALUE\nscore  4\nrate   0.25\nid     12345678901234567890\n")
}

func TestSubscriberPrintsTheSubscriberAsItIsWithJSON(t *testing.T) {
	api := rawAnswer(`{"subscriber_id": 9, "email": "a@x.ro"}`)
	run := runCLI(t, []string{"subscriber", "5", "a@x.ro", "--json", "--compact"}, withAPI(api))

	equal(t, run.out, "{\"subscriber_id\":9,\"email\":\"a@x.ro\"}\n")
}

// -- newsman subscribe --

func TestSubscribeSavesTheSubscriberAndPrintsItsID(t *testing.T) {
	api := newsmantest.New().Reply(4455)
	run := runCLI(t, []string{"subscribe", "5", "a@newsman.dev"}, withAPI(api))

	equal(t, run.code, 0)
	equal(t, run.out, "a@newsman.dev is subscribed to list 5 (subscriber id 4455).\n")
}

func TestSubscribeCallsSaveSubscribeWithTheGivenValues(t *testing.T) {
	api := newsmantest.New().Reply(4455)
	runCLI(t, []string{
		"subscribe", "5", "a@newsman.dev", "--firstname=Ana", "--lastname", "Pop", "--ip=10.1.2.3",
		"--prop", "city=Cluj", "--prop=note=a=b",
	}, withAPI(api))

	equal(t, last(t, api).Operation, "subscriber.saveSubscribe")
	sameJSON(t, last(t, api).Params, map[string]any{
		"list_id": 5, "email": "a@newsman.dev", "firstname": "Ana", "lastname": "Pop", "ip": "10.1.2.3",
		"props": map[string]any{"city": "Cluj", "note": "a=b"},
	})
}

func TestSubscribeSends0000WhenTheIPAddressIsNotKnown(t *testing.T) {
	api := newsmantest.New().Reply(1)
	runCLI(t, []string{"subscribe", "5", "a@newsman.dev"}, withAPI(api))

	params := last(t, api).Params
	equal(t, params["ip"], any("0.0.0.0"))
	equal(t, params["firstname"], nil)
	equal(t, params["props"], nil)
}

func TestSubscribeWithAConfirmationEmailIsRefusedWithoutYes(t *testing.T) {
	run := runCLI(t, []string{"subscribe", "5", "a@newsman.dev", "--double-opt-in"})

	equal(t, run.code, 7)
	contains(t, run.err, "subscriber.initSubscribe makes NewsMAN send messages to people.")
	nothingSent(t, run.api)
}

func TestSubscribeWithAConfirmationEmailCallsInitSubscribe(t *testing.T) {
	api := newsmantest.New().Reply(true)
	run := runCLI(t, []string{"subscribe", "5", "a@newsman.dev", "--double-opt-in", "--form-id=f1", "--yes"}, withAPI(api))

	equal(t, run.code, 0)
	contains(t, run.out, "A confirmation email is on its way to a@newsman.dev.")
	equal(t, last(t, api).Operation, "subscriber.initSubscribe")
	sameJSON(t, last(t, api).Params["list_id"], 5)
	sameJSON(t, last(t, api).Params["options"], map[string]any{"form_id": "f1"})
}

func TestSubscribeWithAConfirmationEmailAndNoFormSendsNoFormNeverAnEmptyOne(t *testing.T) {
	for _, form := range [][]string{nil, {"--form-id="}} {
		api := newsmantest.New().Reply(true)
		argv := append(append([]string{"subscribe", "5", "a@newsman.dev", "--double-opt-in"}, form...), "--yes")
		run := runCLI(t, argv, withAPI(api))

		equal(t, run.code, 0)
		equal(t, last(t, api).Operation, "subscriber.initSubscribe")
		options, sent := last(t, api).Params["options"]
		equal(t, sent, true)
		equal(t, options, nil)
	}
}

func TestSubscribeSaysWhichOperationRanWithJSON(t *testing.T) {
	api := newsmantest.New().Reply(4455)
	run := runCLI(t, []string{"subscribe", "5", "a@newsman.dev", "--json"}, withAPI(api))

	sameJSON(t, decoded(t, run.out), map[string]any{"operation": "subscriber.saveSubscribe", "result": 4455})
}

func TestSubscribeUsageErrors(t *testing.T) {
	cases := map[string]struct {
		argv    []string
		message string
	}{
		"the arguments in the wrong order":       {[]string{"subscribe", "a@newsman.dev", "5"}, "is not an email address. The list id comes first"},
		"a form id without a confirmation email": {[]string{"subscribe", "5", "a@newsman.dev", "--form-id=f1"}, "--form-id is used with --double-opt-in."},
		"an unknown option":                      {[]string{"subscribe", "5", "a@newsman.dev", "--nope=1"}, `Unknown option --nope. Run "newsman help subscribe".`},
		"a property without a name":              {[]string{"subscribe", "5", "a@newsman.dev", "--prop", "=x"}, "--prop takes name=value"},
		"a missing email":                        {[]string{"subscribe", "5"}, "Usage: newsman subscribe <list_id> <email>."},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			run := runCLI(t, c.argv)

			equal(t, run.code, 2)
			contains(t, run.err, c.message)
			nothingSent(t, run.api)
		})
	}
}

// -- newsman unsubscribe --

func TestUnsubscribeIsRefusedWithoutYes(t *testing.T) {
	run := runCLI(t, []string{"unsubscribe", "5", "a@newsman.dev"})

	equal(t, run.code, 7)
	nothingSent(t, run.api)
}

func TestUnsubscribeAsksAPersonNamingTheAddressAndTheList(t *testing.T) {
	api := newsmantest.New().Reply(true)
	run := runCLI(t, []string{"unsubscribe", "5", "a@newsman.dev"}, withAPI(api), interactive(), withStdin("yes\n"))

	equal(t, run.code, 0)
	contains(t, run.err, `Unsubscribe a@newsman.dev from list 5? Type "yes" to go on:`)
}

func TestUnsubscribeUnsubscribesTheAddressWithYes(t *testing.T) {
	api := newsmantest.New().Reply(true)
	run := runCLI(t, []string{"unsubscribe", "5", "a@newsman.dev", "--yes"}, withAPI(api))

	equal(t, run.code, 0)
	equal(t, run.out, "a@newsman.dev is unsubscribed from list 5.\n")
	equal(t, last(t, api).Operation, "subscriber.saveUnsubscribe")
	sameJSON(t, last(t, api).Params, map[string]any{"list_id": 5, "email": "a@newsman.dev", "ip": "0.0.0.0"})
}

// -- newsman send-status --

func history(newsmantest.RecordedRequest) any {
	return []any{
		map[string]any{"action": "view", "timestamp": 1765100100, "data": map[string]any{"email": "a@x.ro", "send_id": sendID, "meta": map[string]any{"subject": "Hi"}}},
		map[string]any{"action": "send", "timestamp": 1765100000, "data": map[string]any{"email": "a@x.ro", "send_id": sendID, "meta": map[string]any{"subject": "Hi"}}},
	}
}

func historyOf(entries ...any) newsmantest.Handler {
	return func(newsmantest.RecordedRequest) any { return entries }
}

func TestSendStatusSaysWhatBecameOfAnEmail(t *testing.T) {
	api := newsmantest.New().Always(history)
	run := runCLI(t, []string{"send-status", "5", sendID, "a@x.ro"}, withAPI(api))

	equal(t, run.code, 0)
	contains(t, run.out, sendID+" to a@x.ro: viewed\n")
	contains(t, run.out, "TIME                     EVENT  REASON\n"+
		"2025-12-07 09:35:00 UTC  view\n"+
		"2025-12-07 09:33:20 UTC  send\n")
	first := api.Requests()[0]
	equal(t, first.Operation, "transactional.emailHistory")
	equal(t, first.Params["list_id"], any("5"))
	equal(t, first.Params["email"], any("a@x.ro"))
}

func TestSendStatusPrintsJSONForScriptsAndPassesTheAccountID(t *testing.T) {
	api := newsmantest.New().Always(history)
	run := runCLI(t, []string{"send-status", "5", sendID, "a@x.ro", "--account-id=acc1", "--json"}, withAPI(api))
	status := decoded(t, run.out)

	equal(t, field(t, status, "send_id"), any(sendID))
	equal(t, field(t, status, "email"), any("a@x.ro"))
	equal(t, field(t, status, "state"), any("viewed"))
	equal(t, field(t, status, "reason"), any(""))
	sameJSON(t, field(t, status, "events", 1), map[string]any{
		"action": "send", "timestamp": 1765100000, "time": "2025-12-07 09:33:20 UTC", "reason": "", "subject": "Hi",
	})
	equal(t, api.Requests()[0].Params["account_id"], any("acc1"))
}

func TestSendStatusGivesTheReasonOfABounceAndAsksForNoAccountUnlessNamed(t *testing.T) {
	api := newsmantest.New().Always(historyOf(map[string]any{
		"action": "bounce", "timestamp": 1765100100,
		"data": map[string]any{"email": "a@x.ro", "send_id": sendID, "meta": map[string]any{"bounce_error_message": "550 No such user"}},
	}))
	run := runCLI(t, []string{"send-status", "5", sendID, "a@x.ro", "--json"}, withAPI(api))

	event := field(t, decoded(t, run.out), "events", 0)
	equal(t, field(t, event, "action"), any("bounce"))
	equal(t, field(t, event, "reason"), any("550 No such user"))
	_, sent := api.Requests()[0].Params["account_id"]
	equal(t, sent, false)

	empty := runCLI(t, []string{"send-status", "5", sendID, "a@x.ro", "--account-id="}, withAPI(api))
	equal(t, empty.code, 0)
	_, sent = last(t, api).Params["account_id"]
	equal(t, sent, false)
}

func TestSendStatusPrintsTheReasonOfARejectedMessageAndNoReasonLineWithoutOne(t *testing.T) {
	rejected := runCLI(t, []string{"send-status", "5", sendID, "a@x.ro"}, withAPI(newsmantest.New().Always(historyOf(map[string]any{
		"action": "reject", "timestamp": 1765100000,
		"data": map[string]any{"email": "a@x.ro", "send_id": sendID, "meta": map[string]any{"reason": "notallowed_from_domain example.org"}},
	}))))
	contains(t, rejected.out, sendID+" to a@x.ro: rejected\nReason: notallowed_from_domain example.org\n")

	viewed := runCLI(t, []string{"send-status", "5", sendID, "a@x.ro"}, withAPI(newsmantest.New().Always(history)))
	notContains(t, viewed.out, "Reason:")
}

func TestSendStatusSaysSoWhenTheHistoryHasNothingYetWithExitCode0(t *testing.T) {
	api := newsmantest.New().Always(historyOf())
	run := runCLI(t, []string{"send-status", "5", sendID, "a@x.ro"}, withAPI(api))

	equal(t, run.code, 0)
	contains(t, run.out, ": pending\n")
	contains(t, run.out, "The history has nothing about this message yet.")
}

func TestSendStatusLeavesTheTimeEmptyForAnEntryWithoutAMoment(t *testing.T) {
	api := newsmantest.New().Always(historyOf(map[string]any{
		"action": "send", "timestamp": "soon", "data": map[string]any{"email": "a@x.ro", "send_id": sendID},
	}))
	run := runCLI(t, []string{"send-status", "5", sendID, "a@x.ro", "--json"}, withAPI(api))

	equal(t, run.code, 0)
	equal(t, field(t, decoded(t, run.out), "events", 0, "time"), any(""))
}

func TestSendStatusTheArgumentsInTheWrongOrderAreAUsageError(t *testing.T) {
	run := runCLI(t, []string{"send-status", "5", "a@x.ro", sendID})

	equal(t, run.code, 2)
	contains(t, run.err, "The order is: newsman send-status <list_id> <send_id> <email>.")
}

func TestSendStatusNeedsExactlyThreeArguments(t *testing.T) {
	cases := map[string][]string{
		"none":          nil,
		"only the list": {"5"},
		"no email":      {"5", sendID},
		"one too many":  {"5", sendID, "a@x.ro", "more"},
	}
	for name, arguments := range cases {
		t.Run(name, func(t *testing.T) {
			run := runCLI(t, append([]string{"send-status"}, arguments...))

			equal(t, run.code, 2)
			contains(t, run.err, "Usage: newsman send-status <list_id> <send_id> <email>.")
			nothingSent(t, run.api)
		})
	}
}

// -- newsman mcp --

const (
	mcpInit = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}` + "\n"
	mcpList = `{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n"
)

func toolNames(t *testing.T, out string) []string {
	t.Helper()
	tools := field(t, decoded(t, strings.Split(strings.TrimSpace(out), "\n")[1]), "result", "tools").([]any)
	names := make([]string, len(tools))
	for i, tool := range tools {
		names[i] = field(t, tool, "name").(string)
	}
	return names
}

func TestMCPServesTheStandardInputAndOutputReadOnlyUnlessWritesAreAllowed(t *testing.T) {
	run := runCLI(t, []string{"mcp"}, withStdin(mcpInit+mcpList))

	equal(t, run.code, 0)
	equal(t, run.err, "")
	equal(t, field(t, decoded(t, strings.Split(run.out, "\n")[0]), "result", "serverInfo", "name"), any("newsman"))
	equal(t, strings.Join(toolNames(t, run.out), " "), "newsman_list_operations newsman_describe_operation newsman_read")
}

func TestMCPOffersTheWriteToolWithAllowWritesButNotInReadOnlyMode(t *testing.T) {
	contains(t, strings.Join(toolNames(t, runCLI(t, []string{"mcp", "--allow-writes"}, withStdin(mcpInit+mcpList)).out), " "), "newsman_write")
	notContains(t, strings.Join(toolNames(t, runCLI(t, []string{"mcp", "--allow-writes", "--read-only"}, withStdin(mcpInit+mcpList)).out), " "), "newsman_write")
}

func TestMCPCallsTheAPIWithTheAccountOfTheCommandLine(t *testing.T) {
	api := newsmantest.New().Reply([]any{map[string]any{"list_id": 5}})
	run := runCLI(t, []string{"mcp", "--allow=list.*"}, withAPI(api), withStdin(
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"newsman_read","arguments":{"operation":"list.all"}}}`+"\n"))

	text := field(t, decoded(t, run.out), "result", "content", 0, "text").(string)
	var answer any
	if err := json.Unmarshal([]byte(text), &answer); err != nil {
		t.Fatal(err)
	}
	sameJSON(t, answer, []any{map[string]any{"list_id": 5}})
	if !strings.HasPrefix(last(t, api).Header.Get("Authorization"), "Bearer 12345-") {
		t.Fatal("not the account of the command line")
	}
}

func TestMCPDoesNotStartWithAnAllowPatternThatMatchesNothing(t *testing.T) {
	run := runCLI(t, []string{"mcp", "--allow=subscriber.*", "--allow=lists.*"}, withStdin(mcpInit))

	equal(t, run.code, 2)
	equal(t, run.out, "")
	contains(t, run.err, "--allow=lists.* matches no operation.")
	contains(t, run.err, "A pattern is an operation (list.all) or a namespace with a star (subscriber.*).")
}

func TestMCPSuggestsTheOperationAnAllowPatternThatMatchesNothingWasMeantToBe(t *testing.T) {
	near := runCLI(t, []string{"mcp", "--allow=subscriber.saveSubscrib"}, withStdin(mcpInit))
	far := runCLI(t, []string{"mcp", "--allow=zzzz"}, withStdin(mcpInit))

	equal(t, near.code, 2)
	contains(t, near.err, "matches no operation. Did you mean subscriber.saveSubscribe? A pattern")
	equal(t, far.code, 2)
	contains(t, far.err, "--allow=zzzz matches no operation. A pattern is")
}

func TestMCPDoesNotStartWithoutAToken(t *testing.T) {
	run := runCLI(t, []string{"mcp"}, noEnv, withStdin(mcpInit))

	equal(t, run.code, 3)
	equal(t, run.out, "")
}
