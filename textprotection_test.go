package newsman

import (
	"strings"
	"testing"
)

func bodyOf(t *testing.T, opts []Option, op string, params Params) string {
	t.Helper()
	c, api := newTestClient(t, opts...)
	if _, err := c.Call(bg, op, params); err != nil {
		t.Fatal(err)
	}
	r := api.last()
	if r.Body == nil {
		return r.URL
	}
	return string(r.Body)
}

func TestTextProtection(t *testing.T) {
	save := func(extra Params) Params {
		p := Params{"list_id": 1, "email": "a@newsman.dev", "ip": "1.2.3.4"}
		for k, v := range extra {
			p[k] = v
		}
		return p
	}
	cases := []struct {
		params Params
		want   string
	}{
		// The last name "Null" would arrive as null, "1e3" as 1000: they go JSON-encoded once more.
		{save(Params{"lastname": "1e3"}), `"lastname":"\"1e3\""`},
		{save(Params{"lastname": "null"}), `"lastname":"\"null\""`},
		{save(Params{"lastname": "true"}), `"lastname":"\"true\""`},
		{save(Params{"lastname": `"x"`}), `"lastname":"\"\\\"x\\\"\""`},
		{save(Params{"lastname": "Popescu"}), `"lastname":"Popescu"`},
		{save(Params{"lastname": ""}), `"lastname":""`},
		{save(Params{"lastname": nil}), `"lastname":null`},
		// Not text only: list_id "123" stays (its type is integer|string).
		{save(Params{"list_id": "123"}), `{"list_id":"123"`},
		// ip is left alone.
		{save(Params{"ip": "1"}), `"ip":"1"`},
		// Values inside props are left alone.
		{save(Params{"props": map[string]any{"a": "1"}}), `"props":{"a":"1"}`},
		// A parameter the registry does not know is left alone.
		{save(Params{"other": "1"}), `"other":"1"`},
	}
	for _, c := range cases {
		if got := bodyOf(t, nil, "subscriber.saveSubscribe", c.params); !strings.Contains(got, c.want) {
			t.Errorf("want %s in %s", c.want, got)
		}
	}
	if got := bodyOf(t, nil, "foo.bar", Params{"lastname": "1"}); got != `{"lastname":"1"}` {
		t.Error("unknown operation:", got)
	}
	if got := bodyOf(t, []Option{WithoutTextProtection()}, "subscriber.saveSubscribe", save(Params{"lastname": "1e3"})); !strings.Contains(got, `"lastname":"1e3"`) {
		t.Error("switched off:", got)
	}
	// prop_value is protected unless prop_name names a phone or an ip.
	if got := bodyOf(t, nil, "subscriber.setProp", Params{"list_id": 1, "subscriber_id": 2, "prop_name": "phone", "prop_value": "0722"}); !strings.Contains(got, `"prop_value":"0722"`) {
		t.Error("phone:", got)
	}
	if got := bodyOf(t, nil, "subscriber.setProp", Params{"list_id": 1, "subscriber_id": 2, "prop_name": "city", "prop_value": "0722"}); !strings.Contains(got, `"prop_value":"\"0722\""`) && !strings.Contains(got, `"prop_value":"0722"`) {
		t.Error("city:", got)
	}
	// In the query string of a GET too.
	if got := bodyOf(t, nil, "subscriber.getByEmail", Params{"list_id": 1, "email": "123"}); !strings.HasSuffix(got, "email=%22123%22") {
		t.Error("query:", got)
	}
}
