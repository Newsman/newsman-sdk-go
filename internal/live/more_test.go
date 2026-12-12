//go:build live

package live

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	newsman "github.com/Newsman/newsman-sdk-go"
)

func TestAGetOperationSentAsPostAnswersTheSame(t *testing.T) {
	c, e := client(t)
	viaGet, err := c.Call(ctx(t), "list.count", newsman.Params{"list_id": e["NEWSMAN_TEST_LIST_ID"]})
	if err != nil {
		t.Fatal(err)
	}
	viaPost, err := c.Call(ctx(t), "list.count", newsman.Params{"list_id": e["NEWSMAN_TEST_LIST_ID"], "padding": strings.Repeat("x", 5000)})
	if err != nil || viaGet.String() != viaPost.String() {
		t.Fatal(viaGet, viaPost, err)
	}
}

func TestAWrongKeyIsAnAuthenticationError(t *testing.T) {
	_, e := client(t)
	id, _, _ := strings.Cut(e["NEWSMAN_API_TOKEN"], "-")
	c, _ := newsman.New(id+"-0000000000000000000000000000dead", newsman.WithMaxRetries(0))
	_, err := c.List.All(ctx(t))
	var ae *newsman.APIError
	if !errors.Is(err, newsman.ErrAuthentication) || !errors.As(err, &ae) || ae.Code != 403 {
		t.Fatal(err)
	}
}

func TestNamesAMissingParameterAndAnUnknownNamespace(t *testing.T) {
	c, _ := client(t)
	_, err := c.Call(ctx(t), "list.count", nil)
	var ae *newsman.APIError
	if !errors.As(err, &ae) || ae.Parameter() != "list_id" {
		t.Fatal(err)
	}
	if _, err := c.Call(ctx(t), "nope.nope", nil); !errors.Is(err, newsman.ErrUnknownOperation) {
		t.Fatal(err)
	}
}

func TestReadsACSVAnswer(t *testing.T) {
	c, e := client(t)
	text, err := c.Newsletter.AllCSV(ctx(t), newsman.NewsletterAllParams{ListID: e["NEWSMAN_TEST_LIST_ID"], Limit: newsman.Any(2)})
	if err != nil || !strings.Contains(strings.SplitN(text, "\n", 2)[0], ",") {
		t.Fatal(err, text)
	}
}

func TestWalksTheSubscribersPageByPage(t *testing.T) {
	c, e := client(t)
	n := 0
	for row, err := range c.Paginate(ctx(t), "subscriber.search", newsman.Params{"list_id": e["NEWSMAN_TEST_LIST_ID"], "keywords": "", "status": "subscribed"}, newsman.PageSize(3)) {
		if err != nil {
			t.Fatal(err)
		}
		if row.Map()["email"] == nil {
			t.Fatal(row)
		}
		if n++; n == 10 {
			break
		}
	}
	if n < 4 {
		t.Fatalf("only %d rows: not enough to page", n)
	}
}

func TestWalksTheHistoryToTheSameEntriesAsOneCall(t *testing.T) {
	c, e := client(t)
	whole, err := c.Call(ctx(t), "list.subscribersHistory", newsman.Params{"list_id": e["NEWSMAN_TEST_LIST_ID"], "count": 5000, "before_timestamp": 0})
	if err != nil {
		t.Fatal(err)
	}
	var all []any
	whole.Decode(&all)
	if len(all) < 8 {
		t.Skip("the history of the test list is too short to page")
	}
	wanted := all[:min(60, len(all))]
	for _, size := range []int{4, 7, 50} {
		var walked []any
		for row, err := range c.Paginate(ctx(t), "list.subscribersHistory", newsman.Params{"list_id": e["NEWSMAN_TEST_LIST_ID"]}, newsman.PageSize(size)) {
			if err != nil {
				t.Fatal(err)
			}
			walked = append(walked, row.Value())
			if len(walked) == len(wanted) {
				break
			}
		}
		if !reflect.DeepEqual(walked, wanted) {
			t.Fatalf("page size %d: walked %d entries, not the same as one call", size, len(walked))
		}
	}
}

// Writes: the test list only, the test address only. Nothing is sent to anyone.

func save(t *testing.T, c *newsman.Client, e map[string]string) string {
	t.Helper()
	id, err := c.Subscriber.SaveSubscribe(ctx(t), newsman.SubscriberSaveSubscribeParams{
		ListID: e["NEWSMAN_TEST_LIST_ID"], Email: e["NEWSMAN_TEST_EMAIL"],
		Firstname: newsman.Value("12.50"), Lastname: newsman.Value("1e3"), IP: "203.0.113.10",
		Props: newsman.Any(map[string]any{"sdk_check": "yes"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	return id.String()
}

func TestKeepsValuesThatLookLikeNumbersThroughASaveAndARead(t *testing.T) {
	c, e := client(t)
	id := save(t, c, e)
	r, err := c.Subscriber.GetByEmail(ctx(t), newsman.SubscriberGetByEmailParams{ListID: e["NEWSMAN_TEST_LIST_ID"], Email: e["NEWSMAN_TEST_EMAIL"]})
	if err != nil {
		t.Fatal(err)
	}
	s := r.Map()
	props, _ := s["props"].(map[string]any)
	if s["firstname"] != "12.50" || s["lastname"] != "1e3" || toString(s["subscriber_id"]) != id || props["sdk_check"] != "yes" {
		t.Fatal(s)
	}
}

func TestKeepsValuesThatLookLikeOtherTypesThroughAnUpdate(t *testing.T) {
	c, e := client(t)
	id := save(t, c, e)
	updated, err := c.Call(ctx(t), "subscriber.update", newsman.Params{"subscriber_id": id, "email": e["NEWSMAN_TEST_EMAIL"], "firstname": "true", "lastname": `"quoted"`})
	if err != nil || !updated.Bool() {
		t.Fatal(updated, err)
	}
	r, _ := c.Call(ctx(t), "subscriber.get", newsman.Params{"subscriber_id": id})
	if s := r.Map(); s["firstname"] != "true" || s["lastname"] != `"quoted"` {
		t.Fatal(s)
	}
}

func TestStoresTheSameTextWithoutTheProtectionAsANumber(t *testing.T) {
	c, e := client(t)
	id := save(t, c, e)
	raw, _ := c.With(newsman.WithoutTextProtection())
	if _, err := raw.Call(ctx(t), "subscriber.update", newsman.Params{"subscriber_id": id, "email": e["NEWSMAN_TEST_EMAIL"], "firstname": "Sdk", "lastname": "1e3"}); err != nil {
		t.Fatal(err)
	}
	// A read right after an update was seen to give the value from before: read again.
	last := "1e3"
	for i := 0; i < 4 && last == "1e3"; i++ {
		r, _ := c.Call(ctx(t), "subscriber.get", newsman.Params{"subscriber_id": id})
		last = toString(r.Map()["lastname"])
		if last == "1e3" {
			time.Sleep(1500 * time.Millisecond)
		}
	}
	if last == "1e3" {
		t.Fatal("stored as text even without the protection")
	}
	t.Logf("without the protection, 1e3 was stored as %q", last)
}

func TestCarriesAJSONArrayInAGetRequest(t *testing.T) {
	c, e := client(t)
	save(t, c, e)
	r, err := c.Call(ctx(t), "subscriber.getSubscribersBatch", newsman.Params{"list_id": e["NEWSMAN_TEST_LIST_ID"], "subscribers": []string{e["NEWSMAN_TEST_EMAIL"]}})
	if err != nil || len(r.List()) != 1 || r.List()[0].(map[string]any)["email"] != e["NEWSMAN_TEST_EMAIL"] {
		t.Fatal(r, err)
	}
}

func TestSavesReadsRendersAndDeletesAStoredTemplate(t *testing.T) {
	c, e := client(t)
	if e["NEWSMAN_SMTP_ACCOUNT_ID"] == "" {
		t.Skip("no SMTP account")
	}
	where := newsman.Params{"list_id": e["NEWSMAN_TEST_LIST_ID"], "account_id": e["NEWSMAN_SMTP_ACCOUNT_ID"]}
	with := func(more newsman.Params) newsman.Params {
		p := newsman.Params{}
		for k, v := range where {
			p[k] = v
		}
		for k, v := range more {
			p[k] = v
		}
		return p
	}
	const id = "sdk_go_live_test_html"
	defer func() {
		r, err := c.Call(context.Background(), "transactional.templateDelete", with(newsman.Params{"template_id": id}))
		if err != nil || !r.Bool() {
			t.Error("delete", r, err)
		}
		all, _ := c.Call(context.Background(), "transactional.templateAll", where)
		if _, still := all.Map()[id]; still {
			t.Error("the template is still there")
		}
	}()
	r, err := c.Call(ctx(t), "transactional.templateSave", with(newsman.Params{"template_id": id, "type": "html", "content": "<p>Hello {{name}}</p>"}))
	if err != nil || !r.Bool() {
		t.Fatal(r, err)
	}
	one, _ := c.Call(ctx(t), "transactional.templateGet", with(newsman.Params{"template_id": id}))
	if one.Map()["content"] != "<p>Hello {{name}}</p>" {
		t.Fatal(one)
	}
	rendered, err := c.Call(ctx(t), "transactional.templateRender", with(newsman.Params{"template_id": id, "template_engine": "handlebars", "params": map[string]any{"name": "Ana & <b>"}}))
	if err != nil || rendered.Map()["content"] != "<p>Hello Ana &amp; &lt;b&gt;</p>" {
		t.Fatal(rendered, err)
	}
}

func TestImportsTwoTestSubscribersAndFollowsTheImport(t *testing.T) {
	c, e := client(t)
	im, err := newsman.NewSubscriberImporter(c)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := im.Import(ctx(t), e["NEWSMAN_TEST_LIST_ID"], []map[string]any{
		{"email": "sdk-go-import-1@newsman.dev", "firstname": "Go One"},
		{"email": "sdk-go-import-2@newsman.dev", "firstname": "1e3"},
	})
	if err != nil || len(ids) != 1 {
		t.Fatal(ids, err)
	}
	waitCtx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	statuses, err := im.Wait(waitCtx, ids)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("import %s: %+v", ids[0], statuses[ids[0]])
	r, err := c.Subscriber.GetByEmail(ctx(t), newsman.SubscriberGetByEmailParams{ListID: e["NEWSMAN_TEST_LIST_ID"], Email: "sdk-go-import-2@newsman.dev"})
	if err != nil || r.Map()["firstname"] != "1e3" {
		t.Fatal(r, err)
	}
}
