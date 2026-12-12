package newsman

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

const (
	statusSendID  = "d28a6e4a-f0e7-11f1-b74a-f779be742060"
	statusOtherID = "ffffffff-f0e7-11f1-b74a-f779be742060"
	statusSentAt  = 1796501388
	statusEmail   = "john@x.ro"
)

// historyEntry is one entry of the history, the way NewsMAN gives it. A nil sendID leaves the
// send id out.
func historyEntry(action string, timestamp any, sendID any, meta map[string]any) map[string]any {
	m := map[string]any{"subject": "Your order"}
	for k, v := range meta {
		m[k] = v
	}
	data := map[string]any{"meta": m, "email": statusEmail}
	if sendID != nil {
		data["send_id"] = sendID
	}
	return map[string]any{"action": action, "timestamp": timestamp, "data": data}
}

func historyPage(t *testing.T, entries ...any) string {
	t.Helper()
	raw, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func statusAndAPI(t *testing.T, sendID string, pages ...string) (*SendStatus, *fakeAPI) {
	t.Helper()
	c, api := newTestClient(t)
	for _, page := range pages {
		api.reply(200, page)
	}
	if len(pages) > 0 {
		api.reply(200, "[]") // after the pages given, the history has nothing more
	}
	status, err := newMailer(t, c, 9, WithSMTPAccount("acc1")).Status(bg, sendID, statusEmail)
	if err != nil {
		t.Fatal(err)
	}
	return status, api
}

func statusFrom(t *testing.T, pages ...string) *SendStatus {
	t.Helper()
	status, _ := statusAndAPI(t, statusSendID, pages...)
	return status
}

func actions(s *SendStatus) []string {
	var out []string
	for _, e := range s.Events {
		out = append(out, fmt.Sprint(e.Map()["action"]))
	}
	return out
}

func TestReadsTheTimeASendIDCarries(t *testing.T) {
	if at, ok := timeOfSendID(statusSendID); !ok || at != statusSentAt {
		t.Fatal(at, ok)
	}
	if at, ok := timeOfSendID(strings.ToUpper(statusSendID)); !ok || at != statusSentAt {
		t.Fatal(at, ok)
	}
	for _, id := range []string{"d28a6e4a-f0e7-41f1-b74a-f779be742060", "abc"} {
		if _, ok := timeOfSendID(id); ok {
			t.Fatal(id)
		}
	}
}

func TestReadsNoTimeFromASendIDWithSomethingAfterIt(t *testing.T) {
	for _, id := range []string{statusSendID + "\n", " " + statusSendID, ""} {
		if _, ok := timeOfSendID(id); ok {
			t.Fatalf("%q", id)
		}
	}
}

func TestReadsATimeBefore1970AsTheOtherSDKsDo(t *testing.T) {
	// A tenth of a microsecond, then a second and a half, before 1970: cut towards zero, the way
	// the Node.js SDK divides, not rounded down.
	for id, want := range map[string]int64{
		"13813fff-1dd2-11b2-8000-000000000000": 0,
		"129c5e40-1dd2-11b2-8000-000000000000": -1,
		"00000000-0000-1000-8000-000000000000": -12219292800,
	} {
		if at, ok := timeOfSendID(id); !ok || at != want {
			t.Fatal(id, at, ok)
		}
	}
}

func TestIsViewedForAMessageThatWasSentAndOpened(t *testing.T) {
	status := statusFrom(t, historyPage(t,
		historyEntry("view", statusSentAt+23, statusSendID, map[string]any{"ip": "1.2.3.4", "useragent": "Mozilla/5.0"}),
		historyEntry("send", statusSentAt+1, statusSendID, nil),
	))
	if status.State() != SendStateViewed || !status.IsSent() || !status.IsViewed() || status.IsFailed() || status.IsPending() || status.Reason() != "" {
		t.Fatal(status)
	}
	if !reflect.DeepEqual(actions(status), []string{"view", "send"}) || status.SendID != statusSendID || status.Email != statusEmail {
		t.Fatal(status)
	}
	raw, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	var written struct{ Events []struct{ Action string } }
	var keys map[string]any
	if err := json.Unmarshal(raw, &keys); err != nil {
		t.Fatal(err)
	}
	if keys["send_id"] != statusSendID || keys["email"] != statusEmail || keys["state"] != "viewed" || keys["reason"] != "" {
		t.Fatal(string(raw))
	}
	if err := json.Unmarshal(raw, &written); err != nil || len(written.Events) != 2 || written.Events[0].Action != "view" || written.Events[1].Action != "send" {
		t.Fatal(string(raw), err)
	}
	if status.String() != `SendStatus(send_id="`+statusSendID+`", email="john@x.ro", state="viewed", events=2)` {
		t.Fatal(status.String())
	}
}

func TestIsSentForAMessageThatWasOnlySentAndClickedIsFurtherThanViewed(t *testing.T) {
	sent := statusFrom(t, historyPage(t, historyEntry("send", statusSentAt+1, statusSendID, nil)))
	clicked := statusFrom(t, historyPage(t,
		historyEntry("click", statusSentAt+40, statusSendID, nil),
		historyEntry("view", statusSentAt+23, statusSendID, nil),
		historyEntry("send", statusSentAt+1, statusSendID, nil),
	))
	if sent.State() != "sent" || sent.IsViewed() || clicked.State() != "clicked" {
		t.Fatal(sent.State(), clicked.State())
	}
}

func TestAsksTheHistoryOfTheRecipientFromTheSMTPAccountOfTheMailer(t *testing.T) {
	_, api := statusAndAPI(t, statusSendID, "[]")
	req := api.last()
	if api.count() != 1 || req.Method != "GET" {
		t.Fatal(api.count(), req.Method)
	}
	// The parameters of the Node.js SDK; the Go client writes them in the order of the API
	// description.
	if req.URL != "https://api.newsman.app/v2/transactional/emailHistory?list_id=9&email=john%40x.ro&count=100&account_id=acc1" {
		t.Fatal(req.URL)
	}
}

func TestCountsOnlyTheEntriesOfThisSend(t *testing.T) {
	status := statusFrom(t, historyPage(t,
		historyEntry("bounce", statusSentAt+9, statusOtherID, map[string]any{"bounce_error_message": "smtp; 550 no user"}),
		historyEntry("send", statusSentAt+1, statusSendID, nil),
		historyEntry("send", statusSentAt, statusOtherID, nil),
	))
	if status.State() != "sent" || len(status.Events) != 1 {
		t.Fatal(status)
	}
}

func TestIsPendingWhenTheHistoryHasNothing(t *testing.T) {
	status := statusFrom(t, "[]")
	if status.State() != "pending" || !status.IsPending() || status.IsSent() || len(status.Events) != 0 {
		t.Fatal(status)
	}
}

func TestIsBouncedWithTheAnswerOfTheMailServerForAMessageGivenBack(t *testing.T) {
	status := statusFrom(t, historyPage(t,
		historyEntry("bounce", statusSentAt+6, statusSendID, map[string]any{
			"is_no_user_found":     true,
			"bounce_error_message": "smtp; 550 5.1.1 Recipient address rejected",
			"bounce_smtp_status":   "5.1.1",
		}),
		historyEntry("send", statusSentAt+1, statusSendID, nil),
	))
	if status.State() != "bounced" || !status.IsBounced() || !status.IsFailed() || !status.IsSent() ||
		status.Reason() != "smtp; 550 5.1.1 Recipient address rejected" {
		t.Fatal(status, status.Reason())
	}
}

func TestTakesARejectCloseToTheSendAsThisSendsAlthoughItCarriesNoSendID(t *testing.T) {
	for _, seconds := range []int{-2, 1, 30} {
		status := statusFrom(t, historyPage(t,
			historyEntry("reject", statusSentAt+seconds, nil, map[string]any{"reason": "notallowed_from_domain example.org"}),
		))
		if status.State() != "rejected" || !status.IsRejected() || !status.IsFailed() || status.IsSent() ||
			status.Reason() != "notallowed_from_domain example.org" {
			t.Fatal(seconds, status)
		}
	}
}

func TestDoesNotTakeARejectFarFromTheSendAsThisSends(t *testing.T) {
	for _, seconds := range []int{-3, 31, 3600} {
		status := statusFrom(t, historyPage(t,
			historyEntry("reject", statusSentAt+seconds, nil, map[string]any{"reason": "notallowed_from_domain example.org"}),
		))
		if status.State() != "pending" {
			t.Fatal(seconds, status)
		}
	}
}

func TestDoesNotCountARejectOfTheSameMomentWhenTheMessageHasItsOwnEntries(t *testing.T) {
	status := statusFrom(t, historyPage(t,
		historyEntry("reject", statusSentAt+2, nil, map[string]any{"reason": "notallowed_from_domain example.org"}),
		historyEntry("send", statusSentAt+1, statusSendID, nil),
	))
	if status.State() != "sent" || len(status.Events) != 1 {
		t.Fatal(status)
	}
}

func TestStopsReadingAtTheEntriesOlderThanTheSend(t *testing.T) {
	page := []any{historyEntry("send", statusSentAt+1, statusSendID, nil)}
	for n := 1; n < 100; n++ {
		page = append(page, historyEntry("send", statusSentAt-100-n, statusOtherID, nil))
	}
	status, api := statusAndAPI(t, statusSendID, historyPage(t, page...))
	if status.State() != "sent" || api.count() != 1 {
		t.Fatal(status, api.count())
	}
}

func TestMatchesASendIDWithoutATimeByItsIDOnlyAndStopsAfterAThousandEntries(t *testing.T) {
	// Never to a reject: without the time of the send, none can be said to be this send's.
	var pages []string
	for p := range 12 {
		var page []any
		for n := range 100 {
			page = append(page, historyEntry("reject", statusSentAt-p*100-n, nil, nil))
		}
		pages = append(pages, historyPage(t, page...))
	}
	status, api := statusAndAPI(t, "not-a-time-based-id", pages...)
	if status.State() != "pending" || api.count() != 10 {
		t.Fatal(status, api.count())
	}
}

func TestTakesTheIDAndTheAddressOfASendResult(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, historyPage(t, historyEntry("send", statusSentAt+1, statusSendID, nil))).reply(200, "[]")
	status, err := newMailer(t, c, 9).StatusOf(bg, SendResult{Email: statusEmail, Status: "queued", SendID: statusSendID})
	if err != nil || status.State() != "sent" || strings.Contains(api.last().URL, "account_id") {
		t.Fatal(status, err)
	}
}

func TestHasNoStatusToAskForWhenTheRecipientWasRefused(t *testing.T) {
	c, api := newTestClient(t)
	mailer := newMailer(t, c, 9)
	_, refused := mailer.StatusOf(bg, SendResult{Email: statusEmail, Status: "rejected", Reason: "x"})
	_, blank := mailer.Status(bg, statusSendID, " ")
	var ie *InvalidArgumentError
	if !errors.As(refused, &ie) || ie.Message != "The status needs the send id NewsMAN answered the send with." {
		t.Fatal(refused)
	}
	if !errors.As(blank, &ie) || ie.Message != "The status needs the email address of the recipient." {
		t.Fatal(blank)
	}
	if _, err := mailer.StatusOf(bg, SendResult{}); !isInvalidArgument(err) {
		t.Fatal(err)
	}
	if _, err := mailer.Status(bg, "", statusEmail); !isInvalidArgument(err) {
		t.Fatal(err)
	}
	if api.count() != 0 {
		t.Fatal(api.count())
	}
}

func TestTheReasonIsTheOneOfTheBounceNotOfAnEarlierEventOfTheSameMessage(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, historyPage(t,
		map[string]any{"action": "bounce", "timestamp": statusSentAt + 5, "data": map[string]any{"send_id": statusSendID, "meta": map[string]any{"bounce_error_message": "mailbox full"}}},
		map[string]any{"action": "send", "timestamp": statusSentAt + 1, "data": map[string]any{"send_id": statusSendID, "meta": map[string]any{"reason": "not a failure"}}},
	)).reply(200, "[]")
	status, err := newMailer(t, c, 9, WithSMTPAccount("acc1")).Status(bg, statusSendID, "john@example.org")
	if err != nil || !status.IsBounced() || status.Reason() != "mailbox full" {
		t.Fatal(status, err)
	}
}

func TestTrimsTheSendIDAndTheAddressAndMatchesTheIDInAnyCase(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, historyPage(t, historyEntry("send", statusSentAt+1, statusSendID, nil))).reply(200, "[]")
	status, err := newMailer(t, c, 9).Status(bg, " "+strings.ToUpper(statusSendID)+"\n", "\t"+statusEmail+" ")
	if err != nil || status.SendID != strings.ToUpper(statusSendID) || status.Email != statusEmail || status.State() != "sent" {
		t.Fatal(status, err)
	}
	if !strings.Contains(api.last().URL, "email=john%40x.ro&") {
		t.Fatal(api.last().URL)
	}
}

func TestReadsOnThroughThePagesWhileTheEntriesAreNotOlderThanTheSend(t *testing.T) {
	var newer []any
	for n := range 100 {
		newer = append(newer, historyEntry("send", statusSentAt+500-n, statusOtherID, nil))
	}
	older := historyPage(t, historyEntry("view", statusSentAt+20, statusSendID, nil), historyEntry("send", statusSentAt+1, statusSendID, nil))
	status, api := statusAndAPI(t, statusSendID, historyPage(t, newer...), older)
	if status.State() != "viewed" || api.count() != 2 || !strings.Contains(api.last().URL, "before_timestamp=") {
		t.Fatal(status, api.count(), api.last().URL)
	}
}

func TestReadsATimestampGivenAsText(t *testing.T) {
	status := statusFrom(t, historyPage(t,
		// A time that is no number is neither old nor close to the send.
		historyEntry("reject", "soon", nil, map[string]any{"reason": "not this one"}),
		historyEntry("view", fmt.Sprint(statusSentAt+23), statusSendID, nil),
		historyEntry("send", fmt.Sprintf(" %d.0 ", statusSentAt+1), statusSendID, nil),
		historyEntry("click", fmt.Sprint(statusSentAt-50), statusSendID, nil),
	))
	if status.State() != "viewed" || !reflect.DeepEqual(actions(status), []string{"view", "send"}) {
		t.Fatal(status, actions(status))
	}
}

func TestStopsReadingAtWhatCarriesNoTimeAsAtAnOldEntry(t *testing.T) {
	for _, noise := range []any{"noise", nil, 5, map[string]any{"action": "view"}, map[string]any{"timestamp": nil}, map[string]any{"timestamp": " "}} {
		status := statusFrom(t, historyPage(t,
			historyEntry("send", statusSentAt+1, statusSendID, nil),
			noise,
			historyEntry("view", statusSentAt+23, statusSendID, nil),
		))
		if status.State() != "sent" {
			t.Fatal(noise, status)
		}
	}
}

func TestReadsPastWhatCarriesNoTimeForASendIDWithoutATime(t *testing.T) {
	sendID := "not-a-time-based-id"
	status, _ := statusAndAPI(t, sendID, historyPage(t,
		"noise",
		map[string]any{"action": "view", "data": "noise"},
		map[string]any{"action": "view", "data": map[string]any{"send_id": 5}},
		map[string]any{"action": "send", "timestamp": statusSentAt, "data": map[string]any{"send_id": strings.ToUpper(sendID)}},
	))
	if status.State() != "sent" || len(status.Events) != 1 {
		t.Fatal(status)
	}
}

func TestHandsOverTheErrorOfTheAPIWhileTheHistoryIsRead(t *testing.T) {
	c, api := newTestClient(t)
	var page []any
	for n := range 100 {
		page = append(page, historyEntry("send", statusSentAt+500-n, statusOtherID, nil))
	}
	api.reply(200, historyPage(t, page...)).reply(400, `{"err":true,"code":17003,"message":"Could not find the SMTP account"}`)
	_, err := newMailer(t, c, 9).Status(bg, statusSendID, statusEmail)
	var ae *APIError
	if !errors.As(err, &ae) || ae.Code != 17003 || ae.Operation != "transactional.emailHistory" || api.count() != 2 {
		t.Fatal(err, api.count())
	}
}

func TestAStatusMadeByHandReadsItsEvents(t *testing.T) {
	status := &SendStatus{SendID: statusSendID, Email: statusEmail, Events: []Result{
		NewResult([]byte(fmt.Sprintf(`{"action":"reject","timestamp":%d,"data":{"meta":{"reason":550}}}`, statusSentAt))),
		NewResult([]byte(fmt.Sprintf(`{"action":"bounce","timestamp":%d,"data":{"meta":{"reason":"later"}}}`, statusSentAt))),
	}}
	if status.State() != SendStateRejected || status.Reason() != "550" || !status.Has("reject") || status.Has("view") {
		t.Fatal(status, status.Reason())
	}
	odd := &SendStatus{SendID: statusSendID, Email: statusEmail, Events: []Result{
		NewResult([]byte(`"noise"`)), NewResult([]byte(`{"action":"bounce"}`)), NewResult([]byte(`{"action":"bounce","data":{"meta":null}}`)),
	}}
	if odd.State() != "bounced" || odd.Reason() != "" {
		t.Fatal(odd)
	}
	raw, err := json.Marshal(&SendStatus{SendID: statusSendID, Email: statusEmail})
	if err != nil || string(raw) != `{"send_id":"`+statusSendID+`","email":"john@x.ro","state":"pending","reason":"","events":[]}` {
		t.Fatal(string(raw), err)
	}
}

func TestTheStatesAreTheWordsTheOtherSDKsUse(t *testing.T) {
	got := []SendState{SendStatePending, SendStateSent, SendStateViewed, SendStateClicked, SendStateBounced, SendStateRejected}
	if !reflect.DeepEqual(got, []SendState{"pending", "sent", "viewed", "clicked", "bounced", "rejected"}) {
		t.Fatal(got)
	}
}

func TestWritesANumberAsJavaScriptDoes(t *testing.T) {
	for f, want := range map[float64]string{
		1: "1", 0.5: "0.5", 1e-7: "1e-7", 1e21: "1e+21", 123456789012345680000: "123456789012345680000",
		-1.5: "-1.5", 0.000001: "0.000001", 1.25e-10: "1.25e-10",
	} {
		if got := jsNumberText(f); got != want {
			t.Fatalf("%v: %s", f, got)
		}
	}
	for text, want := range map[string]float64{" 12 ": 12, "1e3": 1000, "0x1F": 31, ".5": 0.5} {
		if got, ok := jsTextNumber(text); !ok || got != want {
			t.Fatal(text, got)
		}
	}
	for _, text := range []string{"", " ", "soon", "1e999", "1,5"} {
		if _, ok := jsTextNumber(text); ok {
			t.Fatalf("%q", text)
		}
	}
}
