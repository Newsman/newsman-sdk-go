package tracking_test

import (
	"fmt"
	"log"

	"github.com/Newsman/newsman-sdk-go/tracking"
)

func ExampleNew() {
	// The remarketing id of the list: Settings > Remarketing in the NewsMAN account.
	script, err := tracking.New("12345-12345-000000000000000000000000-0123456789abcdef")
	if err != nil {
		log.Fatal(err)
	}
	script.SetCurrency("EUR")
	script.Identify("john@example.org", "John", "Doe")
	if err := script.ViewProduct(map[string]any{"id": "S-003", "name": "Elkton Jacket", "price": "249"}); err != nil {
		log.Fatal(err)
	}
	fmt.Println(script.RenderJS())
	// Output:
	// var _nzm = _nzm || []; var _nzm_config = _nzm_config || [];
	// (function(w, d, e, f, c, l, n) { ["identify", "track", "run"].map(function(m) { w[f][m] = function() { w[f].push([m].concat([].slice.call(arguments))); }; }); l = d.createElement(e); l.async = 1; l.src = (w[c].js_prefix || "https://t.newsmanapp.com") + "/jt/t.js"; l.setAttribute("data-site-id", "12345-12345-000000000000000000000000-0123456789abcdef"); n = d.getElementsByTagName(e)[0]; n.parentNode.insertBefore(l, n); })(window, document, "script", "_nzm", "_nzm_config");
	// _nzm.run("require", "ec");
	// _nzm.run("set", "currencyCode", "EUR");
	// _nzm.identify({"email":"john@example.org","first_name":"John","last_name":"Doe"});
	// _nzm.run("ec:addProduct", {"id":"S-003","name":"Elkton Jacket","price":"249"});
	// _nzm.run("ec:setAction", "detail");
	// _nzm.run("send", "pageview");
}
