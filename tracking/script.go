// Package tracking renders the NewsMAN Remarketing JavaScript for a page made on the server.
//
//	script, err := tracking.New("12345-67890-000000000000000000000000-0123456789abcdef")
//	script.SetCurrency("RON")
//	script.Identify("john@example.org", "John", "Doe")
//	err = script.ViewProduct(map[string]any{"id": "S-003", "name": "Elkton Jacket", "price": "249"})
//	page := script.HTML() // a <script> element, to print before </body>
//
// Every value is encoded in a way that cannot close the script element or break out of a
// string, so data coming from customers (names, search terms, product titles) is safe to pass.
// The text is, byte for byte, what the PHP, Node.js, Python and Ruby SDKs print.
//
// A value can be a string, a number, a bool, nil, a json.Number, a json.RawMessage, a
// time.Time (written "2006-01-02 15:04:05"), a slice, an array, a map (members sorted by
// name), a struct (written as encoding/json writes it, its fields in their order) or a
// pointer to one of them. To keep the members of an object in a chosen order, pass a struct or
// a json.RawMessage.
package tracking

import (
	"fmt"
	"html/template"
	"regexp"
	"strings"

	newsman "github.com/Newsman/newsman-sdk-go"
	"github.com/Newsman/newsman-sdk-go/internal/js"
)

// DefaultScriptHost is where the tracking script is loaded from.
const DefaultScriptHost = "https://t.newsmanapp.com"

var (
	remarketingIDPattern = regexp.MustCompile(`^[A-Za-z0-9]+(-[A-Za-z0-9]+){3}$`)
	scriptHost           = regexp.MustCompile(`^https://[A-Za-z0-9.-]+(:[0-9]+)?(/[A-Za-z0-9._~/-]*)?$`)
	optionName           = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

const loader = `(function(w, d, e, f, c, l, n) { ["identify", "track", "run"].map(function(m) ` +
	`{ w[f][m] = function() { w[f].push([m].concat([].slice.call(arguments))); }; });` +
	` l = d.createElement(e); l.async = 1; l.src = (w[c].js_prefix || %s) + "/jt/t.js";` +
	` l.setAttribute("data-site-id", %s);` +
	` n = d.getElementsByTagName(e)[0]; n.parentNode.insertBefore(l, n); })` +
	`(window, document, "script", "_nzm", "_nzm_config");`

func invalid(format string, args ...any) error {
	return &newsman.InvalidArgumentError{Message: fmt.Sprintf(format, args...)}
}

// Script renders the NewsMAN Remarketing JavaScript: the loader and the events of the page.
// Make one per page view with New or FromSettings. A method that refuses its input returns an
// *newsman.InvalidArgumentError and leaves the script as it was. A Script is not safe for use
// by many goroutines at once.
type Script struct {
	remarketingID string
	scriptHost    string
	nonce         string
	currency      string // already encoded; empty for none
	noPageview    bool
	ecommerce     bool
	configNames   []string
	config        map[string]string // option name => its value, already encoded
	statements    []string
}

// New makes a script for the remarketing id of a list, "site-list-form-hash", from the
// NewsMAN account (Settings > Remarketing). It returns an *newsman.InvalidArgumentError when
// the id does not have four parts joined by dashes.
func New(remarketingID string) (*Script, error) {
	id := strings.TrimSpace(remarketingID)
	if !remarketingIDPattern.MatchString(id) {
		return nil, invalid("The remarketing id must have four parts joined by dashes: site-list-form-hash.")
	}
	return &Script{remarketingID: id, scriptHost: DefaultScriptHost, config: map[string]string{}}, nil
}

// FromSettings makes a script for the list whose remarketing settings are given: the answer of
// remarketing.getSettings, decoded (result.Map()).
//
// It returns an *newsman.InvalidArgumentError when the settings lack one of the four parts of
// the id (site_id, list_id, form_id, control_list_hash).
func FromSettings(settings map[string]any) (*Script, error) {
	parts := make([]string, 0, 4)
	for _, key := range []string{"site_id", "list_id", "form_id", "control_list_hash"} {
		value := settings[key]
		text, _ := value.(string)
		if n, ok := js.NumberText(value); ok {
			text = n
		}
		if text == "" {
			return nil, invalid("The remarketing settings have no %s.", key)
		}
		parts = append(parts, text)
	}
	return New(strings.Join(parts, "-"))
}

// RemarketingID is the remarketing id the script reports to.
func (s *Script) RemarketingID() string { return s.remarketingID }

// SetNonce sets the nonce of the page's Content Security Policy on the script element; empty
// for no nonce.
func (s *Script) SetNonce(nonce string) { s.nonce = nonce }

// SetScriptHost loads the tracking script from another host (a first-party proxy of
// t.newsmanapp.com). It returns an *newsman.InvalidArgumentError when the address is not an
// https URL without a query string.
func (s *Script) SetScriptHost(url string) error {
	if !scriptHost.MatchString(url) {
		return invalid("The script host must be an https URL without a query string.")
	}
	s.scriptHost = strings.TrimRight(url, "/")
	return nil
}

// SetCurrency sets the currency of the prices on the page, for example "EUR"; empty for no
// currency.
func (s *Script) SetCurrency(code string) {
	if code == "" {
		s.currency = ""
		return
	}
	s.currency = encodeText(code)
}

// SetConfig sets one option of the tracker (_nzm_config), for example
// SetConfig("no_tracking", 1). The name is letters, digits and "_". It returns an
// *newsman.InvalidArgumentError when the name is not a name or the value cannot be encoded.
func (s *Script) SetConfig(name string, value any) error {
	if !optionName.MatchString(name) {
		return invalid("The option name is not valid.")
	}
	encoded, err := encode(value)
	if err != nil {
		return err
	}
	if _, ok := s.config[name]; !ok {
		s.configNames = append(s.configNames, name)
	}
	s.config[name] = encoded
	return nil
}

// WithoutPageview leaves out the page view the script sends at its end, for a script that only
// reports an action made on a page already tracked.
func (s *Script) WithoutPageview() { s.noPageview = true }

// Identify tells the tracker who the visitor is, after a login or once the email is known. An
// empty first or last name is left out.
func (s *Script) Identify(email, firstname, lastname string) {
	person := &object{keys: []string{"email"}, values: []any{email}}
	if firstname != "" {
		person.keys = append(person.keys, "first_name")
		person.values = append(person.values, firstname)
	}
	if lastname != "" {
		person.keys = append(person.keys, "last_name")
		person.values = append(person.values, lastname)
	}
	s.statements = append(s.statements, "_nzm.identify("+writeTree(person)+");")
}

// ViewProduct reports that a product page was viewed. The product has id, name, category,
// price, and optionally brand, variant. It returns an *newsman.InvalidArgumentError when the
// product has no id or cannot be encoded.
func (s *Script) ViewProduct(product any) error {
	p, err := checkedProduct(product)
	if err != nil {
		return err
	}
	s.ecommerceEvent(command("ec:addProduct", p), command("ec:setAction", "detail"))
	return nil
}

// ViewList reports products shown in a list (category page, search results): a slice or an
// array of products, each with id, name, category, and optionally list, position. It returns an
// *newsman.InvalidArgumentError when this is not a list of products, or one has no id.
func (s *Script) ViewList(products any) error {
	items, err := productList(products, "The products must be a list of products.")
	if err != nil {
		return err
	}
	statements := make([]string, len(items))
	for i, p := range items {
		statements[i] = command("ec:addImpression", p)
	}
	s.ecommerceEvent(statements...)
	return nil
}

// AddToCart reports a product added to the cart: id, name, price, quantity, and optionally
// brand, category. It returns an *newsman.InvalidArgumentError when the product has no id.
func (s *Script) AddToCart(product any) error {
	p, err := checkedProduct(product)
	if err != nil {
		return err
	}
	s.ecommerceEvent(
		command("ec:addProduct", p),
		command("ec:setAction", "add"),
		command("send", "event", "UX", "click", "add to cart"),
	)
	return nil
}

// RemoveFromCart reports a product removed from the cart: id and quantity. It returns an
// *newsman.InvalidArgumentError when the product has no id.
func (s *Script) RemoveFromCart(product any) error {
	p, err := checkedProduct(product)
	if err != nil {
		return err
	}
	s.ecommerceEvent(
		command("ec:addProduct", p),
		command("ec:setAction", "remove"),
		command("send", "event", "UX", "click", "remove from cart"),
	)
	return nil
}

// Purchase reports an order placed. Print it once, on the page shown right after the purchase.
//
// order has id and revenue, and optionally affiliation, tax, shipping; products is a slice or
// an array of products, each with id, name, category, price, quantity. It returns an
// *newsman.InvalidArgumentError when the order has no id, there is no product, or a product has
// no id.
func (s *Script) Purchase(order any, products any) error {
	o, err := tree(order)
	if err != nil {
		return cannotEncode(err)
	}
	if !hasID(o) {
		return invalid("The purchase needs the order id.")
	}
	items, err := productList(products, "The purchase needs at least one product.")
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return invalid("The purchase needs at least one product.")
	}
	statements := make([]string, 0, len(items)+1)
	for _, p := range items {
		statements = append(statements, command("ec:addProduct", p))
	}
	s.ecommerceEvent(append(statements, command("ec:setAction", "purchase", o))...)
	return nil
}

// Track reports a custom event with its properties (nil for none). It returns an
// *newsman.InvalidArgumentError when a value cannot be encoded.
func (s *Script) Track(event string, properties any) error {
	props, err := tree(properties)
	if err != nil {
		return cannotEncode(err)
	}
	if _, isNull := props.(null); isNull {
		props = &object{}
	}
	s.statements = append(s.statements, "_nzm.track("+encodeText(event)+", "+writeTree(props)+");")
	return nil
}

// Run adds any other tracker command: _nzm.run(name, ...arguments), for example
// Run("set", "page", "/search?q=jacket"). It returns an *newsman.InvalidArgumentError when a
// value cannot be encoded.
func (s *Script) Run(name string, arguments ...any) error {
	values := make([]any, 0, len(arguments)+1)
	values = append(values, name)
	for _, a := range arguments {
		v, err := tree(a)
		if err != nil {
			return cannotEncode(err)
		}
		values = append(values, v)
	}
	s.statements = append(s.statements, command(values...))
	return nil
}

// RenderJS is the JavaScript alone, without the script element, for a page that prints
// scripts through its own mechanism.
func (s *Script) RenderJS() string {
	lines := []string{"var _nzm = _nzm || []; var _nzm_config = _nzm_config || [];"}
	for _, name := range s.configNames {
		lines = append(lines, "_nzm_config["+encodeText(name)+"] = "+s.config[name]+";")
	}
	lines = append(lines, fmt.Sprintf(loader, encodeText(s.scriptHost), encodeText(s.remarketingID)))
	if s.ecommerce {
		lines = append(lines, `_nzm.run("require", "ec");`)
	}
	if s.currency != "" {
		lines = append(lines, `_nzm.run("set", "currencyCode", `+s.currency+`);`)
	}
	lines = append(lines, s.statements...)
	if !s.noPageview {
		lines = append(lines, `_nzm.run("send", "pageview");`)
	}
	return strings.Join(lines, "\n")
}

var htmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#039;")

// Render is the script element, ready to print before the closing body tag.
func (s *Script) Render() string {
	nonce := ""
	if s.nonce != "" {
		nonce = ` nonce="` + htmlEscaper.Replace(s.nonce) + `"`
	}
	return "<script" + nonce + ">\n" + s.RenderJS() + "\n</script>"
}

// HTML is Render as template.HTML, to print in an html/template without escaping:
// {{ .Tracking }}. Every value inside is already encoded safely.
func (s *Script) HTML() template.HTML {
	return template.HTML(s.Render())
}

// String is the same as Render.
func (s *Script) String() string { return s.Render() }

func (s *Script) ecommerceEvent(statements ...string) {
	s.ecommerce = true
	s.statements = append(s.statements, statements...)
}

// encode is the safe JSON text of a value.
func encode(value any) (string, error) {
	t, err := tree(value)
	if err != nil {
		return "", cannotEncode(err)
	}
	return writeTree(t), nil
}

func cannotEncode(err error) error {
	return invalid("A value of the tracking script cannot be encoded: %v.", err)
}

func encodeText(s string) string {
	var b strings.Builder
	writeString(&b, s)
	return b.String()
}

func writeTree(t any) string {
	var b strings.Builder
	write(&b, t)
	return b.String()
}

// command is a _nzm.run statement of values already in the tree (or strings).
func command(values ...any) string {
	parts := make([]string, len(values))
	for i, v := range values {
		parts[i] = writeTree(v)
	}
	return "_nzm.run(" + strings.Join(parts, ", ") + ");"
}

// hasID is true for an object whose "id" is non-empty text or a number.
func hasID(t any) bool {
	o, ok := t.(*object)
	if !ok {
		return false
	}
	for i, key := range o.keys {
		if key == "id" {
			switch id := o.values[i].(type) {
			case string:
				return id != ""
			case number:
				return true
			}
			return false
		}
	}
	return false
}

func checkedProduct(product any) (any, error) {
	p, err := tree(product)
	if err != nil {
		return nil, cannotEncode(err)
	}
	if !hasID(p) {
		return nil, invalid("A product needs an id.")
	}
	return p, nil
}

func productList(products any, notAList string) ([]any, error) {
	t, err := tree(products)
	if err != nil {
		return nil, cannotEncode(err)
	}
	items, ok := t.([]any)
	if !ok {
		return nil, invalid("%s", notAList)
	}
	for _, p := range items {
		if !hasID(p) {
			return nil, invalid("A product needs an id.")
		}
	}
	return items, nil
}
