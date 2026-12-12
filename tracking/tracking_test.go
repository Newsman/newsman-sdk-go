package tracking

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	newsman "github.com/Newsman/newsman-sdk-go"
)

const id = "12345-1234-000000000000000000000000-0123456789abcdef0123456789abcdef"

const (
	lineSeparator      = "\u2028"
	paragraphSeparator = "\u2029"
)

type contractCase struct {
	ID    string              `json:"id"`
	Steps [][]json.RawMessage `json:"steps"`
	JS    string              `json:"js"`
	HTML  string              `json:"html"`
}

func contractCases(t *testing.T) []contractCase {
	t.Helper()
	data, err := os.ReadFile("../testdata/contract/php-sdk.json")
	if err != nil {
		t.Fatal(err)
	}
	var contract struct {
		Tracking []contractCase `json:"tracking"`
	}
	if err := json.Unmarshal(data, &contract); err != nil {
		t.Fatal(err)
	}
	return contract.Tracking
}

func text(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("%s is not text: %v", raw, err)
	}
	return s
}

func values(raw []json.RawMessage) []any {
	out := make([]any, len(raw))
	for i, r := range raw {
		out[i] = r
	}
	return out
}

// apply runs one step of the contract (the method names of the PHP and Node.js SDKs).
func apply(t *testing.T, s *Script, step []json.RawMessage) error {
	t.Helper()
	name, args := text(t, step[0]), step[1:]
	switch name {
	case "nonce":
		s.SetNonce(text(t, args[0]))
	case "scriptHost":
		return s.SetScriptHost(text(t, args[0]))
	case "currency":
		s.SetCurrency(text(t, args[0]))
	case "config":
		return s.SetConfig(text(t, args[0]), args[1])
	case "withoutPageview":
		s.WithoutPageview()
	case "identify":
		names := []string{"", "", ""}
		for i, a := range args {
			names[i] = text(t, a)
		}
		s.Identify(names[0], names[1], names[2])
	case "viewProduct":
		return s.ViewProduct(args[0])
	case "viewList":
		return s.ViewList(args[0])
	case "addToCart":
		return s.AddToCart(args[0])
	case "removeFromCart":
		return s.RemoveFromCart(args[0])
	case "purchase":
		return s.Purchase(args[0], args[1])
	case "track":
		var props any
		if len(args) > 1 {
			props = args[1]
		}
		return s.Track(text(t, args[0]), props)
	case "run":
		return s.Run(text(t, args[0]), values(args[1:])...)
	default:
		t.Fatalf("a step this SDK does not know: %s", name)
	}
	return nil
}

func newScript(t *testing.T) *Script {
	t.Helper()
	s, err := New(id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// statements are the lines of the script that report something, without the loader.
func statements(s *Script) []string {
	var out []string
	for _, line := range strings.Split(s.RenderJS(), "\n") {
		if strings.HasPrefix(line, "_nzm.") {
			out = append(out, line)
		}
	}
	return out
}

// only is the one statement of a script made with WithoutPageview.
func only(t *testing.T, s *Script) string {
	t.Helper()
	lines := statements(s)
	if len(lines) != 1 {
		t.Fatalf("statements %q", lines)
	}
	return lines[0]
}

// runOf is the statement of Run("set", value).
func runOf(t *testing.T, value any) string {
	t.Helper()
	s := newScript(t)
	s.WithoutPageview()
	if err := s.Run("set", value); err != nil {
		t.Fatal(err)
	}
	return only(t, s)
}

func wantInvalid(t *testing.T, err error, message string) {
	t.Helper()
	var bad *newsman.InvalidArgumentError
	if !errors.As(err, &bad) {
		t.Fatalf("want an *InvalidArgumentError, got %v", err)
	}
	if !strings.Contains(bad.Message, message) {
		t.Fatalf("message %q does not contain %q", bad.Message, message)
	}
}

func TestTheContractHasTrackingCasesAndOnlyStepsThisSDKKnows(t *testing.T) {
	cases := contractCases(t)
	if len(cases) < 9 {
		t.Fatalf("%d tracking cases", len(cases))
	}
	known := map[string]bool{
		"nonce": true, "scriptHost": true, "currency": true, "config": true, "withoutPageview": true,
		"identify": true, "viewProduct": true, "viewList": true, "addToCart": true,
		"removeFromCart": true, "purchase": true, "track": true, "run": true,
	}
	for _, c := range cases {
		for _, step := range c.Steps {
			if name := text(t, step[0]); !known[name] {
				t.Errorf("unknown step %s", name)
			}
		}
	}
}

func TestTheScriptIsRenderedAsByTheOtherSDKs(t *testing.T) {
	for i, c := range contractCases(t) {
		t.Run(fmt.Sprintf("case %d", i), func(t *testing.T) {
			s, err := New(c.ID)
			if err != nil {
				t.Fatal(err)
			}
			for _, step := range c.Steps {
				if err := apply(t, s, step); err != nil {
					t.Fatal(err)
				}
			}
			if got := s.RenderJS(); got != c.JS {
				t.Errorf("RenderJS:\n%s\nwant:\n%s", got, c.JS)
			}
			if got := s.Render(); got != c.HTML {
				t.Errorf("Render:\n%s\nwant:\n%s", got, c.HTML)
			}
			if s.String() != c.HTML || string(s.HTML()) != c.HTML {
				t.Error("String or HTML differ from Render")
			}
		})
	}
}

func TestTheScriptCannotBeClosedOrBrokenOutOfByAValue(t *testing.T) {
	line := "a" + lineSeparator + "b" + paragraphSeparator + "c"
	s := newScript(t)
	s.Identify("a@example.org", "</script><script>alert(1)</script>", `"; alert(2); //`)
	if err := s.Track("it's", map[string]any{"html": "<!-- <b>&amp;</b> -->", "line": line}); err != nil {
		t.Fatal(err)
	}
	js := s.RenderJS()

	if regexp.MustCompile(`(?i)</script|<!--|-->`).MatchString(js) || strings.Contains(js, "'") ||
		regexp.MustCompile(`[^\x20-\x7e\n]`).MatchString(js) {
		t.Fatalf("unsafe script:\n%s", js)
	}
	// Still the same data once the browser reads it: what is between the brackets of a call is
	// JSON.
	var calls [][]any
	for _, l := range statements(s) {
		if strings.HasPrefix(l, "_nzm.run(") {
			continue
		}
		var call []any
		if err := json.Unmarshal([]byte("["+l[strings.Index(l, "(")+1:len(l)-2]+"]"), &call); err != nil {
			t.Fatal(err)
		}
		calls = append(calls, call)
	}
	want := [][]any{
		{map[string]any{"email": "a@example.org", "first_name": "</script><script>alert(1)</script>", "last_name": `"; alert(2); //`}},
		{"it's", map[string]any{"html": "<!-- <b>&amp;</b> -->", "line": line}},
	}
	if fmt.Sprint(calls) != fmt.Sprint(want) {
		t.Fatalf("calls %v, want %v", calls, want)
	}
}

func TestEveryDangerousCharacterIsWrittenAsTheOtherSDKsWriteIt(t *testing.T) {
	for _, c := range []struct {
		value any
		want  string
	}{
		{"<>&'", `"\u003C\u003E\u0026\u0027"`},
		{`a"b`, `"a\u0022b"`},
		{`a\b`, `"a\\b"`},
		{`a\"b`, `"a\\\u0022b"`},
		{"a\nb\tc\rd\be\ff", `"a\nb\tc\rd\be\ff"`},
		{"\x00\x1f", `"\u0000\u001f"`},
		{lineSeparator + paragraphSeparator, `"\u2028\u2029"`},
		{"ă\ufeff\U0001F600", `"\u0103\ufeff\ud83d\ude00"`},
		// Bytes that are not UTF-8 (Go's form of half a surrogate pair).
		{"\xed\xa0\x80", `"\ufffd\ufffd\ufffd"`},
		// JavaScript leaves this control character as it is, and so do the other SDKs.
		{"a\x7fb", "\"a\x7fb\""},
		{`\u007f`, `"\\u007f"`},
		{"a/b", `"a/b"`},
		{map[string]any{"<k>": []any{"'"}}, `{"\u003Ck\u003E":["\u0027"]}`},
	} {
		if got, want := runOf(t, c.value), `_nzm.run("set", `+c.want+`);`; got != want {
			t.Errorf("%q: %s, want %s", c.value, got, want)
		}
	}
}

func TestAValueIsWrittenAsJavaScriptWritesIt(t *testing.T) {
	tenth, fifth := 0.1, 0.2 // not a constant: Go would add them exactly
	thirty, _ := new(big.Int).SetString("1000000000000000000000000000000", 10)
	for _, c := range []struct {
		value   any
		written string
	}{
		{1, "1"},
		{-7, "-7"},
		{1.0, "1"},
		{12.5, "12.5"},
		{math.Copysign(0, -1), "0"},
		{tenth + fifth, "0.30000000000000004"},
		{1e20, "100000000000000000000"},
		{1e21, "1e+21"},
		{-1e21, "-1e+21"},
		{123456789012345680000.0, "123456789012345680000"},
		{0.000001, "0.000001"},
		{0.000001234, "0.000001234"},
		{1e-7, "1e-7"},
		{1.5e-7, "1.5e-7"},
		{-2.5e-9, "-2.5e-9"},
		{5e-324, "5e-324"},
		{1.7976931348623157e308, "1.7976931348623157e+308"},
		{math.NaN(), "null"},
		{math.Inf(1), "null"},
		{math.Inf(-1), "null"},
		{true, "true"},
		{false, "false"},
		{nil, "null"},
		{thirty, "1000000000000000000000000000000"},
		{uint64(math.MaxUint64), "18446744073709551615"},
		{float32(0.1), "0.1"},
		{json.Number("249.50"), "249.5"},
		{json.Number("3"), "3"},
		{json.Number("-0"), "0"},
		{time.Date(2026, 12, 8, 9, 5, 0, 0, time.UTC), `"2026-12-08 09:05:00"`},
		{[]any{}, "[]"},
		{map[string]any{}, "{}"},
		{[2]any{1, "a"}, `[1,"a"]`},
		{[]any{1.0, []any{2.50, nil}}, "[1,[2.5,null]]"},
		{map[string]any{"a": 1.0, "b": map[string]any{"c": []any{true}}}, `{"a":1,"b":{"c":[true]}}`},
		{map[any]string{1: "a", 2.5: "b", nil: "d"}, `{"1":"a","2.5":"b","null":"d"}`},
		{map[any]any{true: "c", "é": false}, `{"true":"c","\u00e9":false}`},
		{json.RawMessage(`{"b": 1.0, "a": [1e21]}`), `{"b":1,"a":[1e+21]}`},
		{struct {
			ID    string  `json:"id"`
			Price float64 `json:"price"`
			Skip  string  `json:"-"`
			Brand string  `json:"brand,omitempty"`
		}{ID: "S-003", Price: 249.5}, `{"id":"S-003","price":249.5}`},
		{(*int)(nil), "null"},
		{[]string(nil), "null"},
	} {
		if got, want := runOf(t, c.value), `_nzm.run("set", `+c.written+`);`; got != want {
			t.Errorf("%#v: %s, want %s", c.value, got, want)
		}
	}
}

func TestTheScriptIsBuiltFromTheRemarketingSettingsOfTheAPI(t *testing.T) {
	s, err := FromSettings(map[string]any{"site_id": 12345, "list_id": "1234", "form_id": "abc", "control_list_hash": "def"})
	if err != nil || s.RemarketingID() != "12345-1234-abc-def" {
		t.Fatalf("%v %v", s, err)
	}
	_, err = FromSettings(map[string]any{"site_id": 1, "list_id": 2, "form_id": 3})
	wantInvalid(t, err, "The remarketing settings have no control_list_hash.")
	_, err = FromSettings(nil)
	wantInvalid(t, err, "The remarketing settings have no site_id.")
	for _, bad := range []any{"", nil, true, []any{1}, map[string]any{"a": 1}} {
		_, err := FromSettings(map[string]any{"site_id": 1.0, "list_id": bad, "form_id": 3, "control_list_hash": "h"})
		wantInvalid(t, err, "The remarketing settings have no list_id.")
	}
	s, err = FromSettings(map[string]any{"site_id": 1.0, "list_id": json.Number("2"), "form_id": "3", "control_list_hash": "h"})
	if err != nil || s.RemarketingID() != "1-2-3-h" {
		t.Fatalf("%v %v", s, err)
	}
}

func TestTheScriptRefuses(t *testing.T) {
	for name, c := range map[string]struct {
		build   func(s *Script) error
		message string
	}{
		"a script host that is not https":      {func(s *Script) error { return s.SetScriptHost("http://t.example") }, "script host must be"},
		"a script host with a query":           {func(s *Script) error { return s.SetScriptHost("https://t.example/?a=1") }, "script host must be"},
		"a script host with a line end":        {func(s *Script) error { return s.SetScriptHost("https://t.example\n") }, "script host must be"},
		"an empty script host":                 {func(s *Script) error { return s.SetScriptHost("") }, "script host must be"},
		"an option name that is not a name":    {func(s *Script) error { return s.SetConfig("a]; alert(1); [", 1) }, "option name is not valid"},
		"an option name with a line end":       {func(s *Script) error { return s.SetConfig("name\n", 1) }, "option name is not valid"},
		"an option value that is not data":     {func(s *Script) error { return s.SetConfig("name", make(chan int)) }, "cannot be encoded"},
		"a product without an id":              {func(s *Script) error { return s.ViewProduct(map[string]any{"name": "x"}) }, "product needs an id"},
		"a list with a product without an id":  {func(s *Script) error { return s.ViewList([]any{map[string]any{"id": 1}, map[string]any{"name": "x"}}) }, "product needs an id"},
		"a list that is nil":                   {func(s *Script) error { return s.ViewList(nil) }, "must be a list of products"},
		"one product in place of a list":       {func(s *Script) error { return s.ViewList(map[string]any{"id": 1}) }, "must be a list of products"},
		"a purchase without an order id":       {func(s *Script) error { return s.Purchase(map[string]any{"revenue": 1}, []any{map[string]any{"id": 1}}) }, "needs the order id"},
		"a purchase with an empty order id":    {func(s *Script) error { return s.Purchase(map[string]any{"id": ""}, []any{map[string]any{"id": 1}}) }, "needs the order id"},
		"a purchase without an order":          {func(s *Script) error { return s.Purchase(nil, []any{map[string]any{"id": 1}}) }, "needs the order id"},
		"a purchase without products":          {func(s *Script) error { return s.Purchase(map[string]any{"id": 1}, []any{}) }, "at least one product"},
		"a purchase whose products are nil":    {func(s *Script) error { return s.Purchase(map[string]any{"id": 1}, nil) }, "at least one product"},
		"a purchase with one product, no list": {func(s *Script) error { return s.Purchase(map[string]any{"id": 1}, map[string]any{"id": 2}) }, "at least one product"},
		"a purchase with a product without an id": {func(s *Script) error {
			return s.Purchase(map[string]any{"id": 1}, []any{map[string]any{"id": 2}, map[string]any{}})
		}, "product needs an id"},
		"a value that is not data":               {func(s *Script) error { return s.Run("set", "x", complex(1, 2)) }, "cannot be encoded"},
		"a function as a value":                  {func(s *Script) error { return s.Run("set", func() int { return 1 }) }, "cannot be encoded"},
		"bytes as a value":                       {func(s *Script) error { return s.Run("set", []byte("bytes")) }, "cannot be encoded"},
		"a value that is not data, deep inside":  {func(s *Script) error { return s.Track("e", map[string]any{"a": []any{make(chan int)}}) }, "cannot be encoded"},
		"a key that is no name":                  {func(s *Script) error { return s.Track("e", map[[2]string]int{{"a", "b"}: 1}) }, "cannot be encoded"},
		"a raw message that is not JSON":         {func(s *Script) error { return s.Run("set", json.RawMessage("{")) }, "cannot be encoded"},
		"a json.Number that is no number":        {func(s *Script) error { return s.Run("set", json.Number("abc")) }, "cannot be encoded"},
		"a struct with a value that is not JSON": {func(s *Script) error { return s.Run("set", struct{ F float64 }{math.NaN()}) }, "cannot be encoded"},
	} {
		s := newScript(t)
		before := s.Render()

		wantInvalid(t, c.build(s), c.message)

		// What was refused left nothing behind.
		if s.Render() != before {
			t.Errorf("%s: the script changed", name)
		}
	}
}

func TestAValueThatContainsItselfIsRefused(t *testing.T) {
	circular := map[string]any{}
	circular["self"] = circular
	ring := []any{nil}
	ring[0] = []any{ring}
	type node struct{ Next *node }
	loop := &node{}
	loop.Next = loop
	pointer := new(any)
	*pointer = pointer
	twice := map[string]any{"a": 1}

	for _, value := range []any{circular, ring, pointer} {
		s := newScript(t)
		wantInvalid(t, s.Run("set", "x", value), "cannot be encoded: it contains itself")
	}
	wantInvalid(t, newScript(t).Run("set", loop), "cannot be encoded")
	// The same value in two places is not a value inside itself.
	if got := runOf(t, []any{twice, twice}); got != `_nzm.run("set", [{"a":1},{"a":1}]);` {
		t.Fatal(got)
	}
}

func TestTheScriptRefusesTheRemarketingID(t *testing.T) {
	for _, bad := range []string{"", "abc", "a-b-c", "a-b-c-d-e", `a-b-c-d"`, "a-b--d", "a-b-c-d e", "a-b-c-d\ne"} {
		_, err := New(bad)
		wantInvalid(t, err, "The remarketing id must have four parts joined by dashes: site-list-form-hash.")
	}
}

func TestTheRemarketingIDIsTrimmed(t *testing.T) {
	s, err := New(" 1-2-3-4 ")
	if err != nil || s.RemarketingID() != "1-2-3-4" {
		t.Fatalf("%v %v", s, err)
	}
}

func TestAProductOfTheTrackingScriptMustBeAnObjectWithAnID(t *testing.T) {
	s, _ := New("1-2-3-4")
	for _, product := range []any{
		nil, "p1", []any{"p1"}, map[string]any{}, map[string]any{"id": ""}, map[string]any{"id": nil},
		map[string]any{"id": true}, map[string]any{"id": []any{1}},
	} {
		wantInvalid(t, s.ViewProduct(product), "A product needs an id.")
	}
	if err := s.ViewProduct(json.RawMessage(`{"id": 23, "name": "Shirt"}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.ViewProduct(map[string]any{"id": 0}); err != nil {
		t.Fatal(err)
	}
	if got := statements(s)[1]; got != `_nzm.run("ec:addProduct", {"id":23,"name":"Shirt"});` {
		t.Fatal(got)
	}
}

func TestTheScriptAsksForTheEcommercePartForACartEventAlone(t *testing.T) {
	product := map[string]any{"id": "S-003"}
	for name, build := range map[string]func(s *Script) error{
		"add":      func(s *Script) error { return s.AddToCart(product) },
		"remove":   func(s *Script) error { return s.RemoveFromCart(product) },
		"view":     func(s *Script) error { return s.ViewProduct(product) },
		"list":     func(s *Script) error { return s.ViewList([]any{product}) },
		"purchase": func(s *Script) error { return s.Purchase(map[string]any{"id": 1}, []any{product}) },
	} {
		s := newScript(t)
		if err := build(s); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(s.RenderJS(), `_nzm.run("require", "ec");`) {
			t.Errorf("%s: no ec", name)
		}
	}
	plain, tracked, identified := newScript(t), newScript(t), newScript(t)
	_ = tracked.Track("e", nil)
	identified.Identify("a@b.c", "", "")
	for _, s := range []*Script{plain, tracked, identified} {
		if strings.Contains(s.RenderJS(), `"require"`) {
			t.Errorf("ec asked for:\n%s", s.RenderJS())
		}
	}
}

func TestTheProductsCanComeFromASliceOrAnArrayOfAnyType(t *testing.T) {
	type product struct {
		ID int `json:"id"`
	}
	s := newScript(t)
	s.WithoutPageview()
	if err := s.ViewList([]product{{1}, {2}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Purchase(map[string]string{"id": "A1"}, [2]map[string]int{{"id": 1}, {"id": 2}}); err != nil {
		t.Fatal(err)
	}

	want := []string{
		`_nzm.run("require", "ec");`,
		`_nzm.run("ec:addImpression", {"id":1});`,
		`_nzm.run("ec:addImpression", {"id":2});`,
		`_nzm.run("ec:addProduct", {"id":1});`,
		`_nzm.run("ec:addProduct", {"id":2});`,
		`_nzm.run("ec:setAction", "purchase", {"id":"A1"});`,
	}
	if fmt.Sprint(statements(s)) != fmt.Sprint(want) {
		t.Fatalf("%q", statements(s))
	}
	empty := newScript(t)
	empty.WithoutPageview()
	if err := empty.ViewList([]any{}); err != nil {
		t.Fatal(err)
	}
	if got := statements(empty); len(got) != 1 || got[0] != `_nzm.run("require", "ec");` {
		t.Fatalf("%q", got)
	}
}

func TestTheNamesOfTheVisitorAreLeftOutWhenEmpty(t *testing.T) {
	identified := func(first, last string) string {
		s := newScript(t)
		s.WithoutPageview()
		s.Identify("a@example.org", first, last)
		return only(t, s)
	}
	for _, c := range [][3]string{
		{"", "", `_nzm.identify({"email":"a@example.org"});`},
		{"", "Pop", `_nzm.identify({"email":"a@example.org","last_name":"Pop"});`},
		{"Ana", "", `_nzm.identify({"email":"a@example.org","first_name":"Ana"});`},
	} {
		if got := identified(c[0], c[1]); got != c[2] {
			t.Errorf("%q %q: %s", c[0], c[1], got)
		}
	}
}

func TestTheNonceIsWrittenOnTheElementAndOnlyThere(t *testing.T) {
	s := newScript(t)
	s.SetNonce(`abc"'<&>`)

	if !strings.HasPrefix(s.Render(), "<script nonce=\"abc&quot;&#039;&lt;&amp;&gt;\">\n") ||
		!strings.HasSuffix(s.Render(), "\n</script>") || strings.Contains(s.RenderJS(), "nonce") {
		t.Fatal(s.Render())
	}
	s.SetNonce("")
	if !strings.HasPrefix(s.Render(), "<script>\n") {
		t.Fatal(s.Render())
	}
}

func TestTheScriptHostAndTheOptionsAreWrittenBeforeTheLoader(t *testing.T) {
	s := newScript(t)
	for _, err := range []error{
		s.SetScriptHost("https://t.shop.example:8443/nzm//"),
		s.SetConfig("b", "</script>"),
		s.SetConfig("a", []any{1.0}),
		s.SetConfig("b", 2),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	s.SetCurrency("RON")
	s.SetCurrency("")
	lines := strings.Split(s.RenderJS(), "\n")

	if DefaultScriptHost != "https://t.newsmanapp.com" {
		t.Fatal(DefaultScriptHost)
	}
	if fmt.Sprint(lines[1:3]) != fmt.Sprint([]string{`_nzm_config["b"] = 2;`, `_nzm_config["a"] = [1];`}) {
		t.Fatalf("%q", lines[1:3])
	}
	if !strings.Contains(lines[3], `(w[c].js_prefix || "https://t.shop.example:8443/nzm") + "/jt/t.js"`) ||
		!strings.Contains(lines[3], `l.setAttribute("data-site-id", "`+id+`");`) {
		t.Fatal(lines[3])
	}
	if fmt.Sprint(lines[4:]) != fmt.Sprint([]string{`_nzm.run("send", "pageview");`}) || strings.Contains(s.RenderJS(), "currencyCode") {
		t.Fatalf("%q", lines[4:])
	}
	s.SetCurrency("</RON>")
	if got := strings.Split(s.RenderJS(), "\n")[4]; got != `_nzm.run("set", "currencyCode", "\u003C/RON\u003E");` {
		t.Fatal(got)
	}
}

func TestAValueChangedAfterItWasGivenDoesNotChangeTheScript(t *testing.T) {
	product := map[string]any{"id": 1, "name": "Shirt"}
	option := []any{1}
	s := newScript(t)
	if err := s.SetConfig("list", option); err != nil {
		t.Fatal(err)
	}
	if err := s.ViewProduct(product); err != nil {
		t.Fatal(err)
	}
	before := s.Render()

	product["name"] = "Hat"
	option[0] = 2

	if s.Render() != before {
		t.Fatal("the script changed")
	}
}
