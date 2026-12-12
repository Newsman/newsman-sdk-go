package newsman

// Sends the orders of a shop to NewsMAN remarketing.

import (
	"bytes"
	"encoding/json"
	"math"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// OrderData is what CreateOrder takes: the fields of one order of remarketing.saveOrders.
//
// OrderNo, Email, Total, Currency and Products are required.
//
// Money (Total, Shipping, Fees, Discount, Rebates, the Price of a product) is an int (any int or
// uint type), a float64 (or float32), a string or a json.Number. A number is sent as the number
// it is and a string as that text. A json.Number is the exact decimal (like a price read from a
// database as text): it is written as a text with exactly its own digits (json.Number("5.00") is
// "5.00", "1E+2" is "100"); nothing is rounded and no float arithmetic is done on it.
type OrderData struct {
	// OrderNo is the order id of the shop: a text, or a whole number above 0.
	OrderNo any
	// Email is the email of the customer.
	Email     string
	Firstname string
	Lastname  string
	Phone     string
	// Status is the status of the order in the words of the shop platform (for example
	// "processing"). Left unset it is not sent; Null[string]() sends null.
	Status Opt[string]
	// CreatedAt is when the order was placed: a time.Time, written "YYYY-MM-DD HH:MM:SS" from its
	// own wall clock (a time is NOT converted to another zone: give the time the shop shows,
	// NewsMAN reads it without a zone), or a string, sent as it is. Left unset it is not sent;
	// Null[any]() sends null.
	CreatedAt Opt[any]
	// Discount is the amount the total was reduced by.
	Discount Opt[any]
	// DiscountCode is the discount code used, when there was one.
	DiscountCode Opt[string]
	Rebates      Opt[any]
	// Shipping is the shipping fee; 0 when nil.
	Shipping any
	// Fees are the fees; 0 when nil.
	Fees any
	// Total is what the buyer pays in the end, after discounts and with shipping.
	Total any
	// Currency is the currency of the prices, for example "EUR".
	Currency string
	// Products are the products ordered, at least one.
	Products []OrderProduct
}

// OrderProduct is one product of an order.
type OrderProduct struct {
	// ID is the product id of the shop (a number or a text); nil leaves it out.
	ID any
	// Quantity is the quantity ordered (a number, sent as it is); nil leaves it out.
	Quantity any
	// Price is the sale price of one unit (money, see OrderData); nil leaves it out.
	Price any
	// VariationCode is the variation ordered; "" when the product has none.
	VariationCode string
}

// Order is a checked order, in the shape of one item of remarketing.saveOrders: what CreateOrder
// returns. It is written as JSON with its keys in the order the API was checked with; ID, the
// amounts and OrderNo are left out when nil, the Opt fields when unset.
type Order struct {
	OrderNo      any
	Email        string
	Firstname    string
	Lastname     string
	Phone        string
	Status       Opt[string]
	CreatedAt    Opt[string]
	Discount     Opt[any]
	DiscountCode Opt[string]
	Rebates      Opt[any]
	Shipping     any
	Fees         any
	Total        any
	Currency     string
	Products     []OrderProduct
}

// CreateOrder checks an order before it is sent and fills in what NewsMAN expects to be there:
// the shipping fee and the fees (0), and money given as a json.Number written as text.
//
//	order, err := newsman.CreateOrder(newsman.OrderData{
//		OrderNo: 1042,
//		Email:   "john@example.org", Firstname: "John", Lastname: "Doe",
//		Products: []newsman.OrderProduct{
//			{ID: 23, Quantity: 3, Price: json.Number("24.99"), VariationCode: "ZX-90"},
//		},
//		Shipping: 15,
//		Total:    json.Number("89.97"), Currency: "EUR",
//	})
//
// It returns an *InvalidArgumentError when the order number, the customer, the total, the
// currency or the products are missing, or an amount or the date cannot be written.
func CreateOrder(data OrderData) (Order, error) {
	no := data.OrderNo
	if !validOrderNo(no) {
		return Order{}, invalidArgument("The order number must be a text, or a whole number above 0.")
	}
	email := trimJSSpace(data.Email)
	var missing []string
	if email == "" {
		missing = append(missing, "the email of the customer (email)")
	}
	if data.Total == nil || data.Currency == "" {
		missing = append(missing, "the total and the currency (total, currency)")
	}
	if len(data.Products) == 0 {
		missing = append(missing, "at least one product (products)")
	}
	if len(missing) > 0 {
		return Order{}, invalidArgument("Order %v is missing %s.", no, strings.Join(missing, ", "))
	}

	o := Order{
		OrderNo: no, Email: email, Firstname: data.Firstname, Lastname: data.Lastname, Phone: data.Phone,
		Status: data.Status, DiscountCode: data.DiscountCode, Currency: data.Currency,
	}
	var err error
	if o.CreatedAt, err = orderDate(data.CreatedAt); err != nil {
		return Order{}, err
	}
	if o.Discount, err = optAmount(data.Discount, "discount", no); err != nil {
		return Order{}, err
	}
	if o.Rebates, err = optAmount(data.Rebates, "rebates", no); err != nil {
		return Order{}, err
	}
	for _, f := range []struct {
		to   *any
		from any
		name string
	}{{&o.Shipping, data.Shipping, "shipping"}, {&o.Fees, data.Fees, "fees"}, {&o.Total, data.Total, "total"}} {
		value := f.from
		if value == nil {
			value = 0
		}
		if *f.to, err = orderAmount(value, f.name, no); err != nil {
			return Order{}, err
		}
	}
	o.Products = make([]OrderProduct, len(data.Products))
	for i, p := range data.Products {
		if p.Price != nil {
			if p.Price, err = orderAmount(p.Price, "product price", no); err != nil {
				return Order{}, err
			}
		}
		o.Products[i] = p
	}
	return o, nil
}

func validOrderNo(v any) bool {
	if s, ok := v.(string); ok {
		t := trimJSSpace(s)
		return t != "" && t != "0"
	}
	if v == nil {
		return false
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int() >= 1
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return rv.Uint() >= 1
	}
	return false
}

func orderDate(v Opt[any]) (Opt[string], error) {
	value, ok := v.Get()
	if !ok {
		if v.IsNull() {
			return Null[string](), nil
		}
		return Opt[string]{}, nil
	}
	switch t := value.(type) {
	case string:
		return Value(t), nil
	case time.Time:
		return Value(t.Format(dateTimeLayout)), nil
	}
	return Opt[string]{}, invalidArgument("The date of the order is not a valid date.")
}

func optAmount(v Opt[any], name string, no any) (Opt[any], error) {
	value, ok := v.Get()
	if !ok {
		return v, nil
	}
	a, err := orderAmount(value, name, no)
	if err != nil {
		return Opt[any]{}, err
	}
	return Any(a), nil
}

// orderAmount is money as it is sent: a json.Number becomes a text with its own digits, the
// rest stays.
func orderAmount(v any, name string, no any) (any, error) {
	notFinite := func() error { return invalidArgument("The %s of order %v is not a finite number.", name, no) }
	switch x := v.(type) {
	case json.Number:
		text, ok := decimalText(string(x))
		if !ok {
			return nil, notFinite()
		}
		return text, nil
	case string:
		return x, nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil, notFinite()
		}
		return x, nil
	case float32:
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return nil, notFinite()
		}
		return x, nil
	}
	if v != nil {
		switch reflect.TypeOf(v).Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			return v, nil
		}
	}
	return nil, invalidArgument("The %s of order %v must be a number, a text or a json.Number.", name, no)
}

var decimalPattern = regexp.MustCompile(`^([+-]?)([0-9]*)(?:\.([0-9]*))?(?:[eE]([+-]?[0-9]+))?$`)

// decimalText writes a decimal number in text with exactly its own digits and never the
// exponent form ("1E+2" is "100", "24.990" stays "24.990"), without float arithmetic.
func decimalText(s string) (string, bool) {
	m := decimalPattern.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil || m[2]+m[3] == "" {
		return "", false
	}
	exp := 0
	if m[4] != "" {
		e, err := strconv.Atoi(m[4])
		if err != nil || e > 1000 || e < -1000 {
			return "", false
		}
		exp = e
	}
	sign := ""
	if m[1] == "-" {
		sign = "-"
	}
	digits := strings.TrimLeft(m[2]+m[3], "0")
	if digits == "" {
		digits = "0"
	}
	exp -= len(m[3])
	if exp >= 0 {
		if digits == "0" {
			return sign + "0", true
		}
		return sign + digits + strings.Repeat("0", exp), true
	}
	k := -exp
	if len(digits) < k+1 {
		digits = strings.Repeat("0", k+1-len(digits)) + digits
	}
	return sign + digits[:len(digits)-k] + "." + digits[len(digits)-k:], true
}

// MarshalJSON writes the order as one item of remarketing.saveOrders.
func (o Order) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	if err := o.writeJSON(&b, true); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// writeJSON writes the order, with its products or without them (the order_details of
// remarketing.saveOrder).
func (o Order) writeJSON(b *bytes.Buffer, withProducts bool) error {
	w := objectWriter{b: b}
	b.WriteByte('{')
	if o.OrderNo != nil {
		w.field("order_no", o.OrderNo)
	}
	w.field("email", o.Email)
	w.field("firstname", o.Firstname)
	w.field("lastname", o.Lastname)
	w.field("phone", o.Phone)
	optField(&w, "status", o.Status)
	optField(&w, "created_at", o.CreatedAt)
	optField(&w, "discount", o.Discount)
	optField(&w, "discount_code", o.DiscountCode)
	optField(&w, "rebates", o.Rebates)
	for _, f := range []struct {
		name  string
		value any
	}{{"shipping", o.Shipping}, {"fees", o.Fees}, {"total", o.Total}} {
		if f.value != nil {
			w.field(f.name, f.value)
		}
	}
	w.field("currency", o.Currency)
	if withProducts && w.err == nil {
		raw, err := orderProducts(o.Products)
		if err != nil {
			w.err = err
		} else {
			w.field("products", raw)
		}
	}
	b.WriteByte('}')
	return w.err
}

// MarshalJSON writes the product with the keys id, quantity, price, variation_code; the nil
// ones are left out.
func (p OrderProduct) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	w := objectWriter{b: &b}
	b.WriteByte('{')
	if p.ID != nil {
		w.field("id", p.ID)
	}
	if p.Quantity != nil {
		w.field("quantity", p.Quantity)
	}
	if p.Price != nil {
		w.field("price", p.Price)
	}
	w.field("variation_code", p.VariationCode)
	b.WriteByte('}')
	return b.Bytes(), w.err
}

// orderProducts are the products as JSON, never null.
func orderProducts(products []OrderProduct) (json.RawMessage, error) {
	var b bytes.Buffer
	b.WriteByte('[')
	for i, p := range products {
		if i > 0 {
			b.WriteByte(',')
		}
		raw, err := p.MarshalJSON()
		if err != nil {
			return nil, err
		}
		b.Write(raw)
	}
	b.WriteByte(']')
	return b.Bytes(), nil
}

// objectWriter writes the fields of a JSON object in order; the first error stays.
type objectWriter struct {
	b   *bytes.Buffer
	n   int
	err error
}

func (w *objectWriter) field(name string, value any) {
	if w.err != nil {
		return
	}
	if w.n > 0 {
		w.b.WriteByte(',')
	}
	w.n++
	if w.err = writeJSON(w.b, name); w.err == nil {
		w.b.WriteByte(':')
		w.err = writeJSON(w.b, value)
	}
}

func optField[T any](w *objectWriter, name string, o Opt[T]) {
	if v, ok := o.Get(); ok {
		w.field(name, v)
	} else if o.IsNull() {
		w.field(name, nil)
	}
}

// orderJSON is the order as JSON for a call, with its products or without them.
func orderJSON(o Order, withProducts bool) (json.RawMessage, error) {
	var b bytes.Buffer
	if err := o.writeJSON(&b, withProducts); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
