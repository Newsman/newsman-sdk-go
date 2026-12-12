package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	newsman "github.com/Newsman/newsman-sdk-go"
	"github.com/Newsman/newsman-sdk-go/internal/js"
)

// DefaultMaxBytes is the largest request body read, in bytes, unless another limit is given:
// 5 MB.
const DefaultMaxBytes = 5_000_000

const (
	tooLarge = "The webhook request is larger than the accepted size."
	notAList = "The NewsMAN webhook events are not a JSON list."
)

func invalid(message string) error { return &newsman.InvalidArgumentError{Message: message} }

// Parse reads the value of the "newsman_events" field: JSON text holding a list of events, or
// one event on its own, or an object whose values are events (read in their order).
//
//	events, err := webhook.Parse([]byte(`[{"type": "unsub", "data": {"email": "ana@example.org"}}]`))
//
// The items that are not events (no type) are left out. It returns an
// *newsman.InvalidArgumentError when the text does not hold a list of events.
func Parse(text []byte) ([]Event, error) {
	if !json.Valid(text) {
		return nil, invalid(notAList)
	}
	items, err := topItems(bytes.TrimSpace(text))
	if err != nil {
		return nil, err
	}
	var events []Event
	for _, item := range items {
		item = bytes.TrimSpace(item)
		if len(item) == 0 || item[0] != '{' {
			continue
		}
		var fields map[string]any
		dec := json.NewDecoder(bytes.NewReader(item))
		dec.UseNumber()
		if dec.Decode(&fields) != nil {
			continue
		}
		typ, _ := fields["type"].(string)
		if typ == "" {
			continue
		}
		data, _ := fields["data"].(map[string]any)
		if data == nil {
			data = map[string]any{}
		}
		events = append(events, Event{typ: typ, data: data, raw: fields})
	}
	return events, nil
}

// ParseValue reads events that were already decoded from JSON: a []any of events, one event as
// a map[string]any, or a map whose values are events (read in the order of their keys). It
// returns an *newsman.InvalidArgumentError when the value does not hold a list of events.
func ParseValue(v any) ([]Event, error) {
	switch t := v.(type) {
	case string:
		return Parse([]byte(t))
	case []byte:
		return Parse(t)
	case json.RawMessage:
		return Parse(t)
	}
	text, err := json.Marshal(v)
	if err != nil {
		return nil, invalid(notAList)
	}
	return Parse(text)
}

// topItems is the events of the top-level value, in their order.
func topItems(text []byte) ([]json.RawMessage, error) {
	switch text[0] {
	case '[':
		var items []json.RawMessage
		if json.Unmarshal(text, &items) != nil {
			return nil, invalid(notAList)
		}
		return items, nil
	case '{':
		keys, values, err := orderedObject(text)
		if err != nil {
			return nil, invalid(notAList)
		}
		for _, key := range keys {
			if key == "type" {
				// One event sent on its own, not wrapped in a list.
				return []json.RawMessage{text}, nil
			}
		}
		return values, nil
	}
	return nil, invalid(notAList)
}

// orderedObject reads the members of a JSON object in their order; a name given twice keeps
// its first place and its last value.
func orderedObject(text []byte) ([]string, []json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(text))
	if _, err := dec.Token(); err != nil {
		return nil, nil, err
	}
	var keys []string
	var values []json.RawMessage
	index := map[string]int{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, nil, err
		}
		key, _ := tok.(string)
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, nil, err
		}
		if i, seen := index[key]; seen {
			values[i] = value
			continue
		}
		index[key] = len(keys)
		keys = append(keys, key)
		values = append(values, value)
	}
	return keys, values, nil
}

// FromForm reads the events from the form fields of the request (r.PostForm after
// r.ParseForm()). When the field comes twice, the first value counts.
//
// It returns no events when the request is not a NewsMAN webhook call, and an
// *newsman.InvalidArgumentError when the field is there but does not hold a list of events.
func FromForm(form url.Values) ([]Event, error) {
	values := form[Field]
	if len(values) == 0 {
		return nil, nil
	}
	return eventsOfField(values[0])
}

func eventsOfField(value string) ([]Event, error) {
	if value == "" {
		return nil, nil
	}
	return Parse([]byte(value))
}

// FromBody reads the events from the body of a request and its Content-Type header.
//
// NewsMAN sends a form ("application/x-www-form-urlencoded"); anything but "application/json"
// is read as one. A JSON body is read too, for who forwards the events that way: the list
// itself, or {"newsman_events": [...]}; a JSON body that cannot be read gives no events.
// maxBytes is the largest body accepted (0 or less: DefaultMaxBytes).
//
// It returns no events when the request is not a NewsMAN webhook call, and an
// *newsman.InvalidArgumentError when the body is larger than maxBytes or the field does not
// hold a list of events.
func FromBody(body []byte, contentType string, maxBytes int64) ([]Event, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	if int64(len(body)) > maxBytes {
		return nil, invalid(tooLarge)
	}
	if strings.Contains(strings.ToLower(contentType), "application/json") {
		return fromJSON(body)
	}
	for _, pair := range js.ParseQuery(strings.TrimPrefix(string(body), "?")) {
		if pair.Name == Field {
			return eventsOfField(pair.Value)
		}
	}
	return nil, nil
}

// fromJSON reads a JSON body: not what NewsMAN sends, but harmless to accept.
func fromJSON(body []byte) ([]Event, error) {
	body = bytes.TrimSpace(body)
	if !json.Valid(body) {
		return nil, nil
	}
	if body[0] == '{' {
		var fields map[string]json.RawMessage
		if json.Unmarshal(body, &fields) == nil {
			if field, ok := fields[Field]; ok {
				field = bytes.TrimSpace(field)
				switch {
				case string(field) == "null":
					return nil, nil
				case field[0] == '"':
					var text string
					if json.Unmarshal(field, &text) != nil {
						return nil, nil
					}
					return eventsOfField(text)
				}
				return Parse(field)
			}
		}
	}
	if string(body) == "null" {
		return nil, nil
	}
	return Parse(body)
}

// FromRequest reads the events of a NewsMAN webhook call from an *http.Request. The body is
// consumed. A body larger than maxBytes (0 or less: DefaultMaxBytes) is refused; when its
// declared size is already larger, it is refused unread. When the body was already read into
// r.PostForm, the events are taken from there.
//
// It returns no events when the request is not a NewsMAN webhook call, an
// *newsman.InvalidArgumentError when the body is too large or does not hold a list of events,
// and the error of the body when it could not be read.
func FromRequest(r *http.Request, maxBytes int64) ([]Event, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	if r.ContentLength > maxBytes {
		return nil, invalid(tooLarge)
	}
	var body []byte
	if r.Body != nil {
		var err error
		body, err = io.ReadAll(io.LimitReader(r.Body, maxBytes+1))
		if err != nil {
			return nil, fmt.Errorf("newsman: the webhook request could not be read: %w", err)
		}
		if int64(len(body)) > maxBytes {
			return nil, invalid(tooLarge)
		}
	}
	if len(body) == 0 && r.PostForm != nil {
		return FromForm(r.PostForm)
	}
	return FromBody(body, r.Header.Get("Content-Type"), maxBytes)
}

// IsSecretValid compares the secret the webhook URL carries with the expected one, in
// constant time. It is false for an empty expected secret.
//
//	if !webhook.IsSecretValid(os.Getenv("NEWSMAN_WEBHOOK_SECRET"), r.URL.Query().Get("secret")) {
//		http.Error(w, "Forbidden", http.StatusForbidden)
//		return
//	}
func IsSecretValid(expected, given string) bool { return js.EqualSecret(expected, given) }

// DefaultSecretParam is the query parameter Handler reads the secret from.
const DefaultSecretParam = "secret"

// Handler is an http.Handler for the webhook URL: it checks the secret, reads the events and
// calls Handle for each, in their order.
//
// It answers 200 when every event was handled, 403 when the secret is wrong, 413 when the body
// is larger than MaxBytes, 400 when the body does not hold a list of events, and 500 when Handle
// returns an error (the events after it are not handled).
type Handler struct {
	// Handle is called once per event, with the context of the request.
	Handle func(ctx context.Context, event Event) error
	// Secret is the secret the webhook URL was registered with. When it is set, a request
	// whose query parameter SecretParam does not carry it is refused. Leave it empty only
	// when the URL is checked another way.
	Secret string
	// SecretParam is the query parameter that carries the secret (default "secret").
	SecretParam string
	// MaxBytes is the largest body read (0: DefaultMaxBytes).
	MaxBytes int64
}

// ServeHTTP answers one webhook call.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.Secret != "" {
		param := h.SecretParam
		if param == "" {
			param = DefaultSecretParam
		}
		if !IsSecretValid(h.Secret, r.URL.Query().Get(param)) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
	}
	events, err := FromRequest(r, h.MaxBytes)
	if err != nil {
		var bad *newsman.InvalidArgumentError
		switch {
		case errors.As(err, &bad) && bad.Message == tooLarge:
			http.Error(w, tooLarge, http.StatusRequestEntityTooLarge)
		case errors.As(err, &bad):
			http.Error(w, bad.Message, http.StatusBadRequest)
		default:
			http.Error(w, "The webhook request could not be read.", http.StatusBadRequest)
		}
		return
	}
	if h.Handle != nil {
		for _, event := range events {
			if err := h.Handle(r.Context(), event); err != nil {
				http.Error(w, "An event could not be handled.", http.StatusInternalServerError)
				return
			}
		}
	}
	w.WriteHeader(http.StatusOK)
}
