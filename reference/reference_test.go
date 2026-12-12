package reference_test

import (
	"encoding/json"
	"strings"
	"testing"

	newsman "github.com/Newsman/newsman-sdk-go"
	"github.com/Newsman/newsman-sdk-go/reference"
)

func TestAnOperationDescriptionNamesTheGoMethod(t *testing.T) {
	op, ok := reference.Describe("subscriber.saveSubscribe")
	info, _ := newsman.OperationInfo("subscriber.saveSubscribe")

	if !ok || op.GoName != info.GoName || op.GoName != "Subscriber.SaveSubscribe" {
		t.Fatalf("GoName = %q, want %q", op.GoName, info.GoName)
	}
}

func TestAnOperationThatIsNotDeprecatedIsNotDescribedAsDeprecated(t *testing.T) {
	op, ok := reference.Describe("list.all")

	if !ok || op.Deprecated {
		t.Fatalf("list.all: ok %v, deprecated %v", ok, op.Deprecated)
	}
}

func TestAnUnknownOperationIsNotDescribed(t *testing.T) {
	if _, ok := reference.Describe("future.thing"); ok {
		t.Fatal("future.thing was described")
	}
	if reference.Summary("future.thing") != "" {
		t.Fatal("future.thing has a summary")
	}
}

func TestEveryOperationIsDescribedWithItsTexts(t *testing.T) {
	for _, id := range newsman.Operations() {
		op, ok := reference.Describe(id)
		if !ok {
			t.Fatalf("%s is not described", id)
		}
		if op.Summary == "" || op.Summary != reference.Summary(id) {
			t.Errorf("%s has no summary", id)
		}
		if op.Effect != newsman.OperationRisk(id) || op.HTTP == "" || op.Notes == nil || op.Errors == nil {
			t.Errorf("%s is described incompletely: %+v", id, op)
		}
		info, _ := newsman.OperationInfo(id)
		if len(op.Params) != len(info.Params) {
			t.Errorf("%s: %d parameters, want %d", id, len(op.Params), len(info.Params))
		}
		if _, err := json.Marshal(op); err != nil {
			t.Errorf("%s: %v", id, err)
		}
	}
}

func TestDescribesTheParametersTheAnswerTheLimitAndThePaging(t *testing.T) {
	op, _ := reference.Describe("subscriber.search")

	listID, ok := op.Params.Get("list_id")
	if !ok || !listID.Required || listID.Description == "" || listID.Types == "" {
		t.Fatalf("list_id = %+v", listID)
	}
	if op.Params[0].Name != "list_id" {
		t.Fatalf("the parameters start with %s", op.Params[0].Name)
	}
	if op.Paging == nil || op.Paging.Style != "page" || op.Paging.SizeParam != "limit" || op.Paging.ItemsKey != nil {
		t.Fatalf("paging = %+v", op.Paging)
	}
	if op.RateLimit == nil || op.RateLimit.Bucket == "" {
		t.Fatalf("rate limit = %+v", op.RateLimit)
	}
	if len(op.Notes) == 0 || op.Returns.Types == "" {
		t.Fatalf("notes %v, returns %+v", op.Notes, op.Returns)
	}

	catalog, _ := reference.Describe("whatsapp.listCatalogProducts")
	if catalog.Paging == nil || catalog.Paging.ItemsKey == nil || *catalog.Paging.ItemsKey != "records" {
		t.Fatalf("paging = %+v", catalog.Paging)
	}
}

func TestWritesTheParametersAsAnObjectKeyedByNameInTheirOrder(t *testing.T) {
	op, _ := reference.Describe("subscriber.saveSubscribe")

	data, err := json.Marshal(op)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	order := []string{`"id":`, `"http":`, `"go":`, `"effect":`, `"summary":`, `"description":`, `"notes":`,
		`"params":{"list_id":{"types":`, `"email":{`, `"returns":`, `"errors":`, `"rate_limit":`, `"paging":null`, `"csv":false`, `"deprecated":false`}
	at := 0
	for _, part := range order {
		i := strings.Index(text[at:], part)
		if i < 0 {
			t.Fatalf("%s is missing or out of order in %s", part, text)
		}
		at += i
	}
	var back map[string]any
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	params := back["params"].(map[string]any)
	if len(params) != len(op.Params) {
		t.Fatalf("params = %v", params)
	}
}

func TestKeepsAnExampleThatIsNullApartFromNoExample(t *testing.T) {
	nulls := 0
	for _, id := range newsman.Operations() {
		op, _ := reference.Describe(id)
		for _, p := range op.Params {
			if string(p.Example) == "null" {
				nulls++
			}
		}
	}
	if nulls == 0 {
		t.Fatal("no parameter has the example null")
	}
	data, _ := json.Marshal(reference.Param{Name: "x", Types: "string"})
	if strings.Contains(string(data), "example") {
		t.Fatalf("a parameter without an example is written with one: %s", data)
	}
}

func TestGivesTheNotesFromPractice(t *testing.T) {
	op, _ := reference.Describe("subscriber.saveSubscribe")

	if !strings.Contains(strings.Join(op.Notes, " "), "127.0.0.1") {
		t.Fatalf("notes = %v", op.Notes)
	}
	if len(reference.Notes("list.all")) != 0 {
		t.Fatal("list.all has notes")
	}
}

func TestEveryNoteIsOnAnOperationOfTheAPI(t *testing.T) {
	for _, id := range reference.NotedOperations() {
		if _, ok := newsman.OperationInfo(id); !ok {
			t.Errorf("%s has notes but is not an operation", id)
		}
		for _, note := range reference.Notes(id) {
			if strings.Contains(note, "paginate()") || strings.Contains(note, "send_raw") && !strings.Contains(note, "message.send_raw") {
				t.Errorf("%s: a note names a method of another SDK: %s", id, note)
			}
		}
	}
}

func TestAChangeToADescriptionDoesNotReachTheNextOne(t *testing.T) {
	first, _ := reference.Describe("subscriber.saveSubscribe")
	first.Notes[0] = "changed"
	first.Params[0].Description = "changed"
	first.Returns.Example[0] = 'X'

	again, _ := reference.Describe("subscriber.saveSubscribe")

	if again.Notes[0] == "changed" || again.Params[0].Description == "changed" || again.Returns.Example[0] == 'X' {
		t.Fatal("a change to one description reached the next one")
	}
}
