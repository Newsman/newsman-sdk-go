# Ecommerce: orders and the tracking script

NewsMAN Remarketing needs two things from a shop: the orders, and what visitors do on the
site. The orders are sent from the server; the visits are reported by a script in the page.

The examples use `ctx`, a `context.Context`, and `client`, a `*newsman.Client`: see
[Getting started](getting-started.md). The list id 12345 is the list linked to the website in
NewsMAN.

## Orders

```go
order, err := newsman.CreateOrder(newsman.OrderData{
	OrderNo:   1042,
	Email:     "john@example.org",
	Firstname: "John",
	Lastname:  "Doe",
	Phone:     "40700000000",
	Products: []newsman.OrderProduct{
		{ID: 23, Quantity: 3, Price: json.Number("24.99"), VariationCode: "ZX-90"},
		{ID: "sku-2", Quantity: 1, Price: 10},
	},
	Shipping:     15,
	Discount:     newsman.Any(5),
	DiscountCode: newsman.Value("SAVE5"),
	Status:       newsman.Value("processing"),
	CreatedAt:    newsman.Any(time.Now()),
	Total:        json.Number("94.97"),
	Currency:     "EUR",
})
if err != nil {
	return err
}

sync, err := newsman.NewOrderSync(client)
if err != nil {
	return err
}
purchaseID, saved, err := sync.SaveOrder(ctx, 12345, order) // one order, when it is placed
```

`newsman.CreateOrder` checks the order and fills in what NewsMAN expects to be there. It makes
no API call; the result is a `newsman.Order`, written as JSON in the shape NewsMAN takes.

- Required: `OrderNo` (a text, or a whole number above 0), `Email`, `Total` with `Currency`,
  and at least one product. Without them it returns an `*newsman.InvalidArgumentError`.
- A product has `ID`, `Quantity`, `Price` (the sale price of one unit) and, when it has one,
  `VariationCode`.
- `Total` is what the buyer pays in the end: after discounts and with shipping.
- An amount (`Price`, `Total`, `Shipping`, `Fees`, `Discount`, `Rebates`) takes an integer, a
  float, a string or a `json.Number`. A `json.Number` is the exact decimal, the way a price
  column of a database is often read as text: it is sent with its own digits, never through a
  float, so `json.Number("94.97")` arrives as 94.97 and not as 94.96999.
- `CreatedAt` takes a `time.Time` or a text. A text ("YYYY-MM-DD HH:MM:SS") is sent as it is. A
  `time.Time` is sent in that form too, from its own wall clock: it is not converted to another
  time zone, and the offset is not sent. Give the time the shop shows.
- `Shipping` and `Fees` are 0 when left nil. The optional ones are `Firstname`, `Lastname`,
  `Phone`, `Status`, `CreatedAt`, `Discount`, `DiscountCode` and `Rebates`; the `Opt` ones are
  not sent when unset.

`SaveOrder` answers with the NewsMAN id of the saved purchase and true; the id is
`"already_saved"` when the same order was received in the last hour, and it answers `""` and
false when the order could not be queued.

### Many orders

For the order history of a shop, send any number of orders. The SDK groups them into calls and
NewsMAN saves them in the background:

```go
// shopOrders reads the orders of your shop a page at a time and hands over one at a time.
func shopOrders() iter.Seq[newsman.Order] {
	return func(yield func(newsman.Order) bool) {
		order, err := newsman.CreateOrder(newsman.OrderData{
			OrderNo:  1042,
			Email:    "john@example.org",
			Products: []newsman.OrderProduct{{ID: 23, Quantity: 3, Price: "24.99"}},
			Total:    "74.97",
			Currency: "EUR",
		})
		if err != nil {
			return // write the order number down and go on, in a real load
		}
		if !yield(order) {
			return
		}
	}
}

func sendHistory(ctx context.Context, client *newsman.Client) error {
	sync, err := newsman.NewOrderSync(client)
	if err != nil {
		return err
	}
	results, err := sync.SaveOrders(ctx, 12345, shopOrders())
	if err != nil {
		return err
	}
	for orderNo, result := range results {
		if !result.Saved {
			fmt.Println(orderNo, result.Errors)
		}
	}
	return nil
}
```

- The orders are an `iter.Seq[newsman.Order]`: a function that hands over one order at a time,
  and is asked for the next one only when it is needed. This way a long history is never all
  in memory. For a slice, `slices.Values(orders)` gives one.
- The answer has one entry per order, keyed by the order number: an `OrderSaveResult` with
  `Saved` and `Errors`. NewsMAN leaves out an order whose order number it does not accept.
- One call carries 1000 orders (`newsman.DefaultOrdersPerCall`).
  `newsman.NewOrderSync(client, newsman.WithOrdersPerCall(5000))` changes that; 5000 is the most
  NewsMAN accepts.
- NewsMAN takes 30 of these calls a minute (together with `remarketing.saveOrdersFromXML`). For
  a very long history, give the client a rate limiter (see
  [Rate limits](configuration.md#rate-limits)) so the calls are paced instead of refused.
- When a call fails, the error is returned with the results of the earlier calls: those orders
  are already queued.
- A list that has no remarketing is refused (error 1508).
- For another timeout, give it a copy of the client: `client.With(newsman.WithTimeout(2 * time.Minute))`.

A first load of several years of orders is in [Data work](data-work.md).

## Order status

When the status of an order changes in the shop:

```go
_, err := client.Remarketing.SetPurchaseStatus(ctx, newsman.RemarketingSetPurchaseStatusParams{
	ListID: 12345, OrderID: "1042", Status: "completed",
})
```

The status is the shop platform's own word for it (pending, processing, on-hold, completed,
canceled...). `OrderID` is a text. With `Email`, the cart of that customer is cleared as well.
When NewsMAN does not have the order yet, it tries again in the background.

## The tracking script

Package `tracking` writes the script element that reports what a visitor does, for pages whose
HTML is made on the server (`html/template`, or any other way).

It needs the remarketing id of the list: four parts joined by dashes, "site-list-form-hash",
from the NewsMAN account (Settings > Remarketing). It is not a secret: it is printed in the
page.

```go
settings, err := client.Remarketing.GetSettings(ctx, newsman.RemarketingGetSettingsParams{ListID: 12345})
if err != nil {
	return err
}
script, err := tracking.FromSettings(settings.Map())
if err != nil {
	return err
}
script.SetCurrency("EUR")

// When the site has a Content Security Policy: the nonce your server made for this page.
script.SetNonce("bm9uY2U")

// On a product page:
err = script.ViewProduct(map[string]any{"id": "S-003", "name": "Elkton Jacket", "category": "Jackets", "price": "249"})
if err != nil {
	return err
}

// Once the visitor is known (logged in, or gave an email):
script.Identify("john@example.org", "John", "Doe")

html := script.Render() // a <script> element, to print before </body>
```

`remarketing.getSettings` is an API call: read the remarketing id once
(`script.RemarketingID()`), keep it in your configuration, and make the script from it on every
page:

```go
package main

import (
	"html/template"
	"log"
	"net/http"

	"github.com/Newsman/newsman-sdk-go/tracking"
)

const remarketingID = "12345-12345-000000000000000000000000-0123456789abcdef" // from your configuration

var page = template.Must(template.New("page").Parse(
	`<!doctype html><html><body><h1>Welcome</h1>{{ .Tracking }}</body></html>`))

func home(w http.ResponseWriter, r *http.Request) {
	script, err := tracking.New(remarketingID) // one per page view
	if err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	script.SetCurrency("EUR")
	_ = page.Execute(w, map[string]any{"Tracking": script.HTML()})
}

func main() {
	http.HandleFunc("/", home)
	log.Fatal(http.ListenAndServe("localhost:8000", nil))
}
```

`script.HTML()` is a `template.HTML`, so `html/template` prints it as it is. `Render()` gives the
same as a plain string, for pages made another way. The values you gave the script are already
encoded.

| Page or action           | Method                                   |
| ------------------------ | ---------------------------------------- |
| Any page                 | nothing more: a page view is always sent |
| Category, search results | `ViewList(products)`                     |
| Product page             | `ViewProduct(product)`                   |
| Add to cart              | `AddToCart(product)`                     |
| Remove from cart         | `RemoveFromCart(product)`                |
| Order placed             | `Purchase(order, products)`, once        |
| Anything else            | `Track(event, properties)`, `Run(...)`   |

- The events are printed in the order of the calls. A method that refuses its input returns an
  `*newsman.InvalidArgumentError` and leaves the script as it was.
- A product is a map (or a struct) with an `id` and what the event needs: `name`, `category`,
  `price`, `quantity`, and optionally `brand`, `variant`, `list`, `position`. A product without
  an id is refused.
- `Purchase` takes the order (`id` and `revenue`, and optionally `affiliation`, `tax`,
  `shipping`) and a slice of its products. Print it once, on the page shown right after the
  purchase.
- A value may be a string, a number, a `json.Number`, a bool, a `time.Time` (written
  "2006-01-02 15:04:05"), a slice, a map or a struct. A map is written with its keys sorted; to
  keep an order of your own, pass a struct.
- Names, search terms and product titles can be passed as they are: every value is encoded so
  it cannot close the script element or break out of a string.
- `RenderJS()` gives the JavaScript without the `<script>` element, for a page that prints
  scripts through its own mechanism.
- `WithoutPageview()` leaves out the page view, for a script that only reports an action made
  on a page already tracked.
- `SetScriptHost(url)` loads NewsMAN's script from another host (your own proxy of
  `t.newsmanapp.com`), and `SetConfig(name, value)` sets one option of the tracker.
- A `Script` is for one page view: make one per request, not one for the whole program.

```go
script, err := tracking.New("12345-12345-000000000000000000000000-0123456789abcdef")
if err != nil {
	return err
}
script.SetCurrency("EUR")
err = script.Purchase(
	map[string]any{"id": "1042", "revenue": json.Number("94.97"), "shipping": "15"},
	[]map[string]any{
		{"id": "23", "name": "Elkton Jacket", "category": "Jackets", "price": "24.99", "quantity": 3},
		{"id": "sku-2", "name": "Wool Socks", "category": "Socks", "price": "10", "quantity": 1},
	},
)
```

What was seen of NewsMAN's script in a browser:

- It reports nothing from an address whose host name has no dot, such as
  `http://localhost:8000`. To see the tracking work on your own computer, open the site as
  `http://shop.localhost:8000`: Chrome and Firefox send any name ending in `.localhost` to your
  own computer. Elsewhere the site needs HTTPS, which the cookie of the script asks for.
- It drops a purchase from a visitor it does not know yet. So call `Identify` before
  `Purchase` whenever the page knows the buyer.

The SDK has no helper for pages that change in the browser without a reload (React, Vue): that
code is JavaScript, and the NewsMAN SDK for Node.js has it.

### Send the order from the server too

`Purchase` reports the order from the browser of the visitor, where a blocked script or a failed
request can lose it. `SaveOrder` from the server does not depend on the browser, so send the
order that way too.

Next: [Webhooks](webhooks.md)
