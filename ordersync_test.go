package newsman

import (
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"math"
	"reflect"
	"slices"
	"testing"
)

func newOrderSync(t *testing.T, c *Client, opts ...OrderSyncOption) *OrderSync {
	t.Helper()
	s, err := NewOrderSync(c, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// syncOrder is a small order, the way a shop would hand it over.
func syncOrder(number int) Order {
	return Order{
		OrderNo:  fmt.Sprint(number),
		Email:    fmt.Sprintf("buyer%d@newsman.dev", number),
		Products: []OrderProduct{{ID: "p1", Quantity: 1, Price: 10}},
	}
}

func syncOrders(numbers ...int) iter.Seq[Order] {
	var orders []Order
	for _, n := range numbers {
		orders = append(orders, syncOrder(n))
	}
	return slices.Values(orders)
}

func ordersSent(t *testing.T, api *fakeAPI) []int {
	t.Helper()
	var sizes []int
	for _, req := range api.requests {
		sizes = append(sizes, len(requestBody(t, req)["orders"].([]any)))
	}
	return sizes
}

func TestSavesOrdersInChunksAndMergesTheResults(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `{"1":{"saved":true,"errors":[]},"2":{"saved":false,"errors":["Invalid email"]}}`).reply(200, `{"3":true}`)

	results, err := newOrderSync(t, c, WithOrdersPerCall(2)).SaveOrders(bg, 1000, syncOrders(1, 2, 3))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(results, map[string]OrderSaveResult{
		"1": {Saved: true, Errors: []string{}},
		"2": {Saved: false, Errors: []string{"Invalid email"}},
		"3": {Saved: true, Errors: []string{}},
	}) {
		t.Fatal(results)
	}
	if got := ordersSent(t, api); !reflect.DeepEqual(got, []int{2, 1}) {
		t.Fatal(got)
	}
	for _, req := range api.requests {
		if req.URL != "https://api.newsman.app/v2/remarketing/saveOrders" {
			t.Fatal(req.URL)
		}
	}
	if requestBody(t, api.requests[0])["list_id"] != json.Number("1000") {
		t.Fatal(requestBody(t, api.requests[0]))
	}
}

func TestReadsTheOrdersFromAnIterator(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `{"1":true,"2":true}`)
	source := func(yield func(Order) bool) {
		for n := 1; n <= 2; n++ {
			if !yield(syncOrder(n)) {
				return
			}
		}
	}
	if _, err := newOrderSync(t, c).SaveOrders(bg, 1000, source); err != nil {
		t.Fatal(err)
	}
	want := `{"list_id":1000,"orders":[` +
		`{"order_no":"1","email":"buyer1@newsman.dev","firstname":"","lastname":"","phone":"","currency":"","products":[{"id":"p1","quantity":1,"price":10,"variation_code":""}]},` +
		`{"order_no":"2","email":"buyer2@newsman.dev","firstname":"","lastname":"","phone":"","currency":"","products":[{"id":"p1","quantity":1,"price":10,"variation_code":""}]}]}`
	if string(api.last().Body) != want {
		t.Fatalf("\n got %s\nwant %s", api.last().Body, want)
	}
}

func TestSendsNothingForNoOrders(t *testing.T) {
	c, api := newTestClient(t)
	sync := newOrderSync(t, c)
	for _, orders := range []iter.Seq[Order]{syncOrders(), nil} {
		results, err := sync.SaveOrders(bg, 1000, orders)
		if err != nil || len(results) != 0 || results == nil {
			t.Fatal(results, err)
		}
	}
	if api.count() != 0 {
		t.Fatal(api.count())
	}
}

func TestSavesOneOrderSplittingTheDetailsFromTheProducts(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `"65f0c0ffee"`).reply(200, `"already_saved"`).reply(200, `false`)
	sync := newOrderSync(t, c)
	given := syncOrder(7)

	id, saved, err := sync.SaveOrder(bg, 1000, given)
	if err != nil || id != "65f0c0ffee" || !saved {
		t.Fatal(id, saved, err)
	}
	if got := string(api.last().Body); got != `{"list_id":1000,"order_details":{"order_no":"7","email":"buyer7@newsman.dev","firstname":"","lastname":"","phone":"","currency":""},"order_products":[{"id":"p1","quantity":1,"price":10,"variation_code":""}]}` {
		t.Fatal(got)
	}
	if !reflect.DeepEqual(given, syncOrder(7)) {
		t.Fatal("the order given was changed")
	}
	if id, saved, _ := sync.SaveOrder(bg, 1000, syncOrder(7)); id != "already_saved" || !saved {
		t.Fatal(id, saved)
	}
	if id, saved, _ := sync.SaveOrder(bg, 1000, Order{OrderNo: "8"}); id != "" || saved {
		t.Fatal(id, saved)
	}
	if got := requestBody(t, api.last())["order_products"]; !reflect.DeepEqual(got, []any{}) {
		t.Fatal(got)
	}
}

func TestReportsAnAnswerThatIsNotAnIDAsSavedOrNot(t *testing.T) {
	for _, answer := range []string{`true`, `1`, `{"id":"x"}`} {
		c, api := newTestClient(t)
		api.reply(200, answer)
		if id, saved, err := newOrderSync(t, c).SaveOrder(bg, 1000, syncOrder(7)); err != nil || id != "" || !saved {
			t.Fatal(answer, id, saved, err)
		}
	}
	for _, answer := range []string{`null`, `0`, `[]`, `""`} {
		c, api := newTestClient(t)
		api.reply(200, answer)
		if _, saved, err := newOrderSync(t, c).SaveOrder(bg, 1000, syncOrder(7)); err != nil || saved {
			t.Fatal(answer, saved, err)
		}
	}
}

func TestRefusesANumberOfOrdersPerCallNewsmanDoesNotAccept(t *testing.T) {
	c, _ := newTestClient(t)
	for _, n := range []int{0, -1, 5001} {
		_, err := NewOrderSync(c, WithOrdersPerCall(n))
		var ie *InvalidArgumentError
		if !errors.As(err, &ie) || ie.Message != "Orders per call must be between 1 and 5000." {
			t.Fatal(n, err)
		}
	}
}

func TestAcceptsTheLargestNumberOfOrdersPerCall(t *testing.T) {
	c, _ := newTestClient(t)
	if MaxOrdersPerCall != 5000 || newOrderSync(t, c, WithOrdersPerCall(5000)).OrdersPerCall() != 5000 ||
		newOrderSync(t, c, WithOrdersPerCall(1)).OrdersPerCall() != 1 {
		t.Fatal()
	}
}

func TestSendsAThousandOrdersPerCallWhenNothingIsSaid(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `{}`)
	orders := func(yield func(Order) bool) {
		for range 2001 {
			if !yield(syncOrder(1)) {
				return
			}
		}
	}
	if _, err := newOrderSync(t, c).SaveOrders(bg, 1000, orders); err != nil {
		t.Fatal(err)
	}
	if got := ordersSent(t, api); !reflect.DeepEqual(got, []int{1000, 1000, 1}) {
		t.Fatal(got)
	}
}

func TestRefusesAnOrderThatCannotBeWrittenBeforeAnyCall(t *testing.T) {
	c, api := newTestClient(t)
	bad := syncOrder(1)
	bad.Total = math.NaN()
	_, _, err := newOrderSync(t, c).SaveOrder(bg, 1000, bad)
	if !isInvalidArgument(err) || api.count() != 0 {
		t.Fatal(err)
	}
}

func TestStopsAtAnOrderThatCannotBeWrittenAfterTheCallsAlreadyMade(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `{"1":true,"2":true}`)
	bad := syncOrder(4)
	bad.Total = math.Inf(1)
	orders := slices.Values([]Order{syncOrder(1), syncOrder(2), syncOrder(3), bad})

	results, err := newOrderSync(t, c, WithOrdersPerCall(2)).SaveOrders(bg, 1000, orders)
	if !isInvalidArgument(err) || api.count() != 1 {
		t.Fatal(err, api.count())
	}
	// The orders of the calls made are already queued: their results are given with the error.
	if len(results) != 2 || !results["1"].Saved {
		t.Fatal(results)
	}
}

func TestReportsACallThatFailsAsItIs(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `{"1":true}`).reply(400, `{"err":true,"code":403,"message":"No headers provided"}`)

	results, err := newOrderSync(t, c, WithOrdersPerCall(1)).SaveOrders(bg, 1000, syncOrders(1, 2))
	var ae *APIError
	if !errors.As(err, &ae) || ae.Operation != "remarketing.saveOrders" || api.count() != 2 {
		t.Fatal(err, api.count())
	}
	if len(results) != 1 || !results["1"].Saved {
		t.Fatal(results)
	}
}

func TestReportsNothingForAnAnswerThatIsNotAListOfResultsAndGoesOn(t *testing.T) {
	checked, err := CreateOrder(OrderData{OrderNo: "A1", Email: "a@example.org", Total: 10, Currency: "EUR", Products: []OrderProduct{{ID: 1, Quantity: 1, Price: 10}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, answer := range []string{`null`, `"queued"`, `true`, `12`} {
		c, api := newTestClient(t)
		api.reply(200, answer).reply(200, `{"A1":{"saved":true,"errors":[]}}`)
		results, err := newOrderSync(t, c, WithOrdersPerCall(1)).SaveOrders(bg, 1000, slices.Values([]Order{checked, checked}))
		if err != nil || !reflect.DeepEqual(results, map[string]OrderSaveResult{"A1": {Saved: true, Errors: []string{}}}) || api.count() != 2 {
			t.Fatal(answer, results, err)
		}
	}
}

func TestReadsAnAnswerThatCameAsAListByPosition(t *testing.T) {
	// Orders numbered 0, 1, 2 come back from NewsMAN as a list, not keyed by number.
	c, api := newTestClient(t)
	api.reply(200, `[true,{"saved":false,"errors":["Invalid email"],"note":"x"},0]`)
	results, err := newOrderSync(t, c).SaveOrders(bg, 1000, syncOrders(0, 1))
	if err != nil || !reflect.DeepEqual(results, map[string]OrderSaveResult{
		"0": {Saved: true, Errors: []string{}},
		"1": {Saved: false, Errors: []string{"Invalid email"}},
		"2": {Saved: false, Errors: []string{}},
	}) {
		t.Fatal(results, err)
	}
}

func TestNeedsAClientToSyncOrders(t *testing.T) {
	if _, err := NewOrderSync(nil); !isInvalidArgument(err) {
		t.Fatal(err)
	}
}
