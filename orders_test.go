package newsman

import (
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

func orderData() OrderData {
	return OrderData{
		OrderNo:   1042,
		Email:     " john@example.org ",
		Firstname: "John",
		Lastname:  "Doe",
		Phone:     "0723123456",
		Products: []OrderProduct{
			{ID: 23, Quantity: 3, Price: 24.99, VariationCode: "ZX-90"},
			{ID: "sku-7", Quantity: 1, Price: "5.00"},
		},
		Shipping: 15,
		Total:    89.97,
		Currency: "EUR",
	}
}

func orderWith(change func(*OrderData)) OrderData {
	d := orderData()
	if change != nil {
		change(&d)
	}
	return d
}

func mustOrder(t *testing.T, d OrderData) Order {
	t.Helper()
	o, err := CreateOrder(d)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func orderText(t *testing.T, o Order) string {
	t.Helper()
	raw, err := json.Marshal(o)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func orderRefusal(t *testing.T, d OrderData) string {
	t.Helper()
	_, err := CreateOrder(d)
	var ie *InvalidArgumentError
	if !errors.As(err, &ie) {
		t.Fatalf("no InvalidArgumentError: %v", err)
	}
	return ie.Message
}

const baseOrderJSON = `{"order_no":1042,"email":"john@example.org","firstname":"John","lastname":"Doe",` +
	`"phone":"0723123456","shipping":15,"fees":0,"total":89.97,"currency":"EUR",` +
	`"products":[{"id":23,"quantity":3,"price":24.99,"variation_code":"ZX-90"},` +
	`{"id":"sku-7","quantity":1,"price":"5.00","variation_code":""}]}`

func TestBecomesOneItemOfRemarketingSaveOrders(t *testing.T) {
	given := orderData()
	order := mustOrder(t, given)
	// The same text, key for key, as the other NewsMAN SDKs send.
	if got := orderText(t, order); got != baseOrderJSON {
		t.Fatalf("\n got %s\nwant %s", got, baseOrderJSON)
	}
	if given.Email != " john@example.org " || !reflect.DeepEqual(given, orderData()) {
		t.Fatal("what was given was changed")
	}
}

func TestCarriesTheOptionalFieldsOnlyWhenTheyAreGiven(t *testing.T) {
	order := mustOrder(t, orderWith(func(d *OrderData) {
		d.OrderNo = "A-1"
		d.Firstname = ""
		d.Phone = ""
		d.Status = Value("processing")
		d.CreatedAt = Any(time.Date(2026, 12, 5, 9, 7, 3, 0, time.UTC))
		d.Discount = Any(10)
		d.DiscountCode = Value("WELCOME")
		d.Rebates = Any(2)
		d.Fees = 1.5
	}))
	want := `{"order_no":"A-1","email":"john@example.org","firstname":"","lastname":"Doe","phone":"",` +
		`"status":"processing","created_at":"2026-12-05 09:07:03","discount":10,"discount_code":"WELCOME",` +
		`"rebates":2,"shipping":15,"fees":1.5,"total":89.97,"currency":"EUR","products":`
	if got := orderText(t, order); !strings.HasPrefix(got, want) {
		t.Fatalf("\n got %s\nwant %s", got, want)
	}
	if got := mustOrder(t, orderWith(func(d *OrderData) { d.CreatedAt = Any("2026-12-05 21:59:45") })).CreatedAt; got != Value("2026-12-05 21:59:45") {
		t.Fatal(got)
	}
	if strings.Contains(orderText(t, mustOrder(t, orderData())), "status") {
		t.Fatal("status sent")
	}
}

func TestSendsAnOptionalFieldGivenAsNullAsNull(t *testing.T) {
	order := mustOrder(t, orderWith(func(d *OrderData) {
		d.Status = Null[string]()
		d.CreatedAt = Null[any]()
		d.Discount = Null[any]()
		d.DiscountCode = Null[string]()
		d.Rebates = Null[any]()
	}))
	want := `"phone":"0723123456","status":null,"created_at":null,"discount":null,"discount_code":null,"rebates":null,"shipping":15,`
	if got := orderText(t, order); !strings.Contains(got, want) {
		t.Fatal(got)
	}
	// The shipping fee and the fees are always there.
	order = mustOrder(t, orderWith(func(d *OrderData) { d.Shipping, d.Fees = nil, nil }))
	if order.Shipping != 0 || order.Fees != 0 {
		t.Fatal(order.Shipping, order.Fees)
	}
}

func TestWritesTheDateOfTheOrderFromItsOwnFields(t *testing.T) {
	for name, c := range map[string]struct {
		createdAt any
		written   string
	}{
		"a time without the parts of a second":  {time.Date(2026, 1, 2, 3, 4, 5, 999_999_000, time.Local), "2026-01-02 03:04:05"},
		"a time in UTC, as its own clock shows": {time.Date(2026, 12, 5, 23, 30, 0, 0, time.UTC), "2026-12-05 23:30:00"},
		"a time in another zone, not converted": {time.Date(2026, 12, 5, 23, 30, 0, 0, time.FixedZone("", -8*3600)), "2026-12-05 23:30:00"},
		"a date, at midnight":                   {time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC), "2026-12-05 00:00:00"},
		"a year of 3 digits":                    {time.Date(987, 6, 5, 4, 3, 2, 0, time.UTC), "0987-06-05 04:03:02"},
		"a text, as it is":                      {"yesterday", "yesterday"},
	} {
		order := mustOrder(t, orderWith(func(d *OrderData) { d.CreatedAt = Any(c.createdAt) }))
		if got, _ := order.CreatedAt.Get(); got != c.written {
			t.Fatalf("%s: %s", name, got)
		}
	}
}

func TestWritesMoneyGivenAsAJSONNumberWithItsOwnDigits(t *testing.T) {
	order := mustOrder(t, orderWith(func(d *OrderData) {
		d.Total = json.Number("89.97")
		d.Shipping = json.Number("15.00")
		d.Fees = json.Number("0")
		d.Discount = Any(json.Number("10.5"))
		d.Rebates = Any(json.Number("1E+2"))
		d.Products = []OrderProduct{
			{ID: 23, Quantity: 3, Price: json.Number("24.990")},
			{ID: 24, Quantity: json.Number("2"), Price: json.Number("0.3")},
		}
	}))
	discount, _ := order.Discount.Get()
	rebates, _ := order.Rebates.Get()
	if order.Total != "89.97" || order.Shipping != "15.00" || order.Fees != "0" || discount != "10.5" || rebates != "100" {
		t.Fatal(order)
	}
	if order.Products[0].Price != "24.990" || order.Products[1].Price != "0.3" {
		t.Fatal(order.Products)
	}
	// Only money is written as text: a quantity stays the number it is.
	if order.Products[1].Quantity != json.Number("2") || !strings.Contains(orderText(t, order), `"quantity":2,`) {
		t.Fatal(orderText(t, order))
	}
}

func TestWritesADecimalNumberWithoutTheExponentAndWithoutRounding(t *testing.T) {
	for in, want := range map[string]string{
		"24.990": "24.990", "+5": "5", ".5": "0.5", "1.": "1", "007": "7", "-0": "-0", "0.0": "0.0", "1E+2": "100",
		"0E+2": "0", "1.5e-3": "0.0015", "-0.00": "-0.00", "12.34e1": "123.4", "1e-0": "1", "-1.2E+1": "-12", "0e-3": "0.000",
		"0.1234567890123456789012345": "0.1234567890123456789012345",
	} {
		if got, ok := decimalText(in); !ok || got != want {
			t.Fatalf("%s: %s", in, got)
		}
	}
	for _, in := range []string{"", ".", "NaN", "Infinity", "1e", "1,5", "e5", "1e99999"} {
		if _, ok := decimalText(in); ok {
			t.Fatalf("%q", in)
		}
	}
}

func TestLeavesMoneyGivenAsANumberOrATextAsItIs(t *testing.T) {
	order := mustOrder(t, orderWith(func(d *OrderData) {
		d.Total = "89.97"
		d.Shipping = 15.5
		d.Fees = 2
		d.Discount = Any("10,50")
		d.Products = []OrderProduct{{ID: 1, Quantity: 1, Price: 0.1}}
	}))
	discount, _ := order.Discount.Get()
	if order.Total != "89.97" || order.Shipping != 15.5 || order.Fees != 2 || discount != "10,50" || order.Products[0].Price != 0.1 {
		t.Fatal(order)
	}
	if mustOrder(t, orderWith(func(d *OrderData) { d.Total = 0 })).Total != 0 {
		t.Fatal()
	}
}

func TestRefusesMoneyThatIsNotAFiniteNumber(t *testing.T) {
	for _, c := range []struct {
		change  func(*OrderData)
		message string
	}{
		{func(d *OrderData) { d.Total = json.Number("NaN") }, "The total of order 1042 is not"},
		{func(d *OrderData) { d.Shipping = json.Number("Infinity") }, "The shipping of order 1042 is not"},
		{func(d *OrderData) { d.Fees = math.Inf(1) }, "The fees of order 1042 is not"},
		{func(d *OrderData) { d.Discount = Any(math.NaN()) }, "The discount of order 1042 is not"},
		{func(d *OrderData) { d.Products = []OrderProduct{{ID: 1, Quantity: 1, Price: json.Number("-Infinity")}} }, "The product price of order 1042 is not"},
	} {
		got := orderRefusal(t, orderWith(c.change))
		if !strings.HasPrefix(got, c.message) || !strings.HasSuffix(got, "a finite number.") {
			t.Fatal(got)
		}
	}
}

func TestRefusesMoneyOfAnotherType(t *testing.T) {
	if got := orderRefusal(t, orderWith(func(d *OrderData) { d.Total = true })); got != "The total of order 1042 must be a number, a text or a json.Number." {
		t.Fatal(got)
	}
}

func TestIsRefused(t *testing.T) {
	for name, c := range map[string]struct {
		change  func(*OrderData)
		message string
	}{
		"an empty order number":       {func(d *OrderData) { d.OrderNo = " " }, "order number must be"},
		"the order number 0":          {func(d *OrderData) { d.OrderNo = 0 }, "order number must be"},
		`the order number "0"`:        {func(d *OrderData) { d.OrderNo = "0" }, "order number must be"},
		"a fractional order number":   {func(d *OrderData) { d.OrderNo = 1.5 }, "order number must be"},
		"an order number as a float":  {func(d *OrderData) { d.OrderNo = 7.0 }, "order number must be"},
		"an order number that is yes": {func(d *OrderData) { d.OrderNo = true }, "order number must be"},
		"no order number":             {func(d *OrderData) { d.OrderNo = nil }, "order number must be"},
		"a negative order number":     {func(d *OrderData) { d.OrderNo = -3 }, "order number must be"},
		"no customer":                 {func(d *OrderData) { d.Email = "" }, "Order 1042 is missing the email of the customer (email)."},
		"a blank customer":            {func(d *OrderData) { d.Email = "  " }, "missing the email of the customer"},
		"no total":                    {func(d *OrderData) { d.Total = nil }, "missing the total and the currency"},
		"no currency":                 {func(d *OrderData) { d.Currency = "" }, "missing the total and the currency"},
		"no products":                 {func(d *OrderData) { d.Products = []OrderProduct{} }, "missing at least one product"},
		"products left out":           {func(d *OrderData) { d.Products = nil }, "missing at least one product"},
		"a date as a number":          {func(d *OrderData) { d.CreatedAt = Any(1_796_500_000) }, "not a valid date"},
		"a date that is not one":      {func(d *OrderData) { d.CreatedAt = Any(struct{}{}) }, "not a valid date"},
	} {
		if got := orderRefusal(t, orderWith(c.change)); !strings.Contains(got, c.message) {
			t.Fatalf("%s: %s", name, got)
		}
	}
}

func TestAcceptsAnyOrderNumberThatIsATextOrAWholeNumberAboveZero(t *testing.T) {
	for _, no := range []any{1, " A-1 ", "00", int64(7), uint8(3)} {
		if got := mustOrder(t, orderWith(func(d *OrderData) { d.OrderNo = no })).OrderNo; got != no {
			t.Fatal(got)
		}
	}
}

func TestNamesEverythingThatIsMissingAtOnce(t *testing.T) {
	if got := orderRefusal(t, OrderData{OrderNo: 7}); got != "Order 7 is missing the email of the customer (email), the total and the currency (total, currency), at least one product (products)." {
		t.Fatal(got)
	}
}

func TestKeepsOfAProductOnlyWhatIsGiven(t *testing.T) {
	order := mustOrder(t, orderWith(func(d *OrderData) {
		d.Products = []OrderProduct{{ID: 1, Quantity: 2, Price: 3}, {ID: 2}}
	}))
	if got := orderText(t, order); !strings.HasSuffix(got, `"products":[{"id":1,"quantity":2,"price":3,"variation_code":""},{"id":2,"variation_code":""}]}`) {
		t.Fatal(got)
	}
}

func TestIsSentByTheOrderSyncWithTheDetailsSplitFromTheProducts(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `"65f0c0ffee"`)
	order := mustOrder(t, orderWith(func(d *OrderData) {
		d.Total = json.Number("89.97")
		d.CreatedAt = Any(time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC))
	}))
	id, saved, err := newOrderSync(t, c).SaveOrder(bg, 1000, order)
	if err != nil || id != "65f0c0ffee" || !saved {
		t.Fatal(id, saved, err)
	}
	body := requestBody(t, api.last())
	details := body["order_details"].(map[string]any)
	if details["order_no"] != json.Number("1042") || details["total"] != "89.97" || details["currency"] != "EUR" || details["created_at"] != "2026-12-05 00:00:00" {
		t.Fatal(details)
	}
	if _, ok := details["products"]; ok || len(body["order_products"].([]any)) != 2 {
		t.Fatal(body)
	}
	if keys := requestKeys(t, api.last()); !reflect.DeepEqual(keys, []string{"list_id", "order_details", "order_products"}) {
		t.Fatal(keys)
	}
}
