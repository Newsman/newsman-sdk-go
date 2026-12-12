package oauth

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sort"
	"strconv"

	newsman "github.com/Newsman/newsman-sdk-go"
	"github.com/Newsman/newsman-sdk-go/internal/js"
)

// List is one list the key may work with.
type List struct {
	ListID string `json:"list_id"`
	Name   string `json:"name"`
	// Type is "newsletter" or "sms".
	Type string `json:"type"`
}

// Token is what NewsMAN returns when an authorization code is exchanged: an API key for the
// customer's account, the lists it may work with, and the API endpoint of the account.
//
//	token, err := client.ExchangeCode(ctx, code)
//	store(token.AccessToken(), token.UserID(), token.APIEndpoint())
//	api, err := token.Client()
//
// The key does not expire; it stops working when the customer or the application revokes it.
// Store AccessToken, UserID and APIEndpoint. The key is kept out of fmt output, logs and
// json.Marshal (which writes the user id, the endpoint and the lists, with the key masked). A
// Token cannot be changed: the methods return copies.
type Token struct {
	accessToken string
	userID      string
	apiEndpoint string
	lists       []string
	listsData   map[string]List
	username    string
	firstname   string
	lastname    string
	raw         map[string]any
}

// NewToken reads a token answer (the decoded JSON NewsMAN sent). Values of the wrong type are
// read as empty; numbers are read as text.
func NewToken(data map[string]any) *Token {
	t := &Token{
		raw:         deepCopy(data).(map[string]any),
		accessToken: text(data["access_token"]),
		userID:      text(data["user_id"]),
		username:    text(data["username"]),
		firstname:   text(data["firstname"]),
		lastname:    text(data["lastname"]),
		listsData:   listsData(data["lists_data"]),
		lists:       []string{},
	}
	if t.raw == nil {
		t.raw = map[string]any{}
	}
	t.apiEndpoint, _ = data["api_endpoint"].(string)
	if lists, ok := data["lists"].([]any); ok {
		for _, id := range lists {
			if s := text(id); s != "" {
				t.lists = append(t.lists, s)
			}
		}
	}
	return t
}

// AccessToken is the API key of the customer's account. Store it together with the user id.
func (t *Token) AccessToken() string { return t.accessToken }

// UserID is the numeric user id of the customer's account.
func (t *Token) UserID() string { return t.userID }

// APIEndpoint is the API base URL of the account, or empty when NewsMAN gave none. Store it: it
// may differ from the default.
func (t *Token) APIEndpoint() string { return t.apiEndpoint }

// Lists are the ids of the lists the key may work with.
func (t *Token) Lists() []string { return slices.Clone(t.lists) }

// ListsData is list id => id, name and type; may be empty, rely on Lists.
func (t *Token) ListsData() map[string]List { return maps.Clone(t.listsData) }

// Username is the user name of the customer at NewsMAN.
func (t *Token) Username() string { return t.username }

// Firstname is the first name of the customer.
func (t *Token) Firstname() string { return t.firstname }

// Lastname is the last name of the customer.
func (t *Token) Lastname() string { return t.lastname }

// Raw is a copy of the whole answer of NewsMAN, the key included.
func (t *Token) Raw() map[string]any { return deepCopy(t.raw).(map[string]any) }

// Client makes a client for the customer's account, at the API endpoint the exchange returned.
// opts are more settings of newsman.New (WithTimeout, WithUserAgentSuffix, ...); a
// WithEndpoint among them replaces the endpoint of the token.
//
//	api, err := token.Client(newsman.WithTimeout(10 * time.Second))
//
// It returns an *newsman.InvalidArgumentError when the token holds no usable key or endpoint.
func (t *Token) Client(opts ...newsman.Option) (*newsman.Client, error) {
	all := make([]newsman.Option, 0, len(opts)+1)
	if t.apiEndpoint != "" {
		all = append(all, newsman.WithEndpoint(t.apiEndpoint))
	}
	return newsman.NewWithKey(t.userID, t.accessToken, append(all, opts...)...)
}

// String shows the user id, the endpoint and the lists, with the key masked.
func (t *Token) String() string {
	return fmt.Sprintf("oauth.Token{access_token: ***, user_id: %q, api_endpoint: %q, lists: %q}",
		t.userID, t.apiEndpoint, t.lists)
}

// GoString keeps the key out of %#v.
func (t *Token) GoString() string { return t.String() }

// LogValue keeps the key out of log/slog output.
func (t *Token) LogValue() slog.Value { return slog.StringValue(t.String()) }

// MarshalJSON writes what can be logged: the user id, the endpoint and the lists, with the key
// masked. Read AccessToken to store the key.
func (t *Token) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		AccessToken string   `json:"access_token"`
		UserID      string   `json:"user_id"`
		APIEndpoint string   `json:"api_endpoint"`
		Lists       []string `json:"lists"`
	}{"***", t.userID, t.apiEndpoint, t.lists})
}

// text is a text, or a number as text; empty for anything else.
func text(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	s, _ := js.NumberText(v)
	return s
}

func listsData(given any) map[string]List {
	type entry struct {
		key   string
		value any
	}
	var entries []entry
	switch g := given.(type) {
	case map[string]any:
		keys := slices.Collect(maps.Keys(g))
		sort.Strings(keys)
		for _, k := range keys {
			entries = append(entries, entry{k, g[k]})
		}
	case []any:
		for i, v := range g {
			entries = append(entries, entry{strconv.Itoa(i), v})
		}
	}
	lists := map[string]List{}
	for _, e := range entries {
		fields, ok := e.value.(map[string]any)
		if !ok {
			continue
		}
		id := text(fields["list_id"])
		if id == "" {
			id = e.key
		}
		lists[id] = List{ListID: id, Name: text(fields["name"]), Type: text(fields["type"])}
	}
	return lists
}

func deepCopy(v any) any {
	switch t := v.(type) {
	case map[string]any:
		if t == nil {
			return map[string]any(nil)
		}
		c := make(map[string]any, len(t))
		for k, item := range t {
			c[k] = deepCopy(item)
		}
		return c
	case []any:
		c := make([]any, len(t))
		for i, item := range t {
			c[i] = deepCopy(item)
		}
		return c
	}
	return v
}
