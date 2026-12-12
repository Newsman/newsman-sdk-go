// Package webhook reads the events NewsMAN posts to a webhook.
//
// NewsMAN sends a form POST with one field, "newsman_events", holding a JSON list of events.
//
//	http.Handle("/newsman/webhook", &webhook.Handler{
//		Secret: os.Getenv("NEWSMAN_WEBHOOK_SECRET"), // the URL carries ?secret=...
//		Handle: func(ctx context.Context, event webhook.Event) error {
//			if event.ShouldStopSending() {
//				return shop.Unsubscribe(ctx, event.Email())
//			}
//			return nil
//		},
//	})
//
// Or, inside a handler of your own:
//
//	events, err := webhook.FromRequest(r, 0)
//
// NewsMAN does not sign these calls. Give the webhook a URL that carries a long random secret
// and check it (Handler.Secret, or IsSecretValid) before trusting the events.
package webhook

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"reflect"
	"strings"
	"time"

	"github.com/Newsman/newsman-sdk-go/internal/js"
)

// Field is the name of the form field that holds the events.
const Field = "newsman_events"

// The types of the events.
//
//	if event.Type() == webhook.TypeClick { ... } // event.Link() was clicked
const (
	TypeSubscribe        = "subscribe"
	TypeSubscribeConfirm = "subscribe_confirm"
	TypeUnsubscribe      = "unsub"
	TypeImport           = "import"
	TypeBounce           = "bounce"
	TypeSpam             = "spam"
	TypeView             = "view"
	TypeClick            = "click"
	TypeNewsletterStatus = "newsletter_status"
	TypeWhatsApp         = "whatsapp"
	// TypeReject is seen on transactional mail: the message was refused before it was sent.
	TypeReject = "reject"
)

// ListEvents returns the event names webhook.setListWebhook accepts (a new slice each time).
func ListEvents() []string {
	return []string{
		TypeImport, TypeSubscribe, TypeNewsletterStatus, TypeUnsubscribe, TypeSpam,
		TypeBounce, TypeView, TypeClick, TypeWhatsApp,
	}
}

// Event is one event NewsMAN sent to a webhook: its type, the time it happened and its data.
//
// The payloads are not part of the published API reference. The fields with a method here are
// the ones NewsMAN's own plugins and other integrations read, and the ones of the view, click
// and newsletter_status events as NewsMAN describes them; Data and Get reach
// the rest. An Event cannot be changed: Data and Raw return copies.
//
// Numbers in the data of a parsed event are json.Number values.
type Event struct {
	typ  string
	data map[string]any
	raw  map[string]any
}

// NewEvent makes an event (for tests, or events kept elsewhere). data is the "data" part (nil
// for none); raw is the whole event as it was received (nil: the type and the data). Both are
// copied.
func NewEvent(typ string, data, raw map[string]any) Event {
	d := deepCopyMap(data)
	if d == nil {
		d = map[string]any{}
	}
	r := deepCopyMap(raw)
	if r == nil {
		r = map[string]any{"type": typ, "data": deepCopyMap(d)}
	}
	return Event{typ: typ, data: d, raw: r}
}

// Type is the type of the event, for example "unsub" (see the Type constants).
func (e Event) Type() string { return e.typ }

// Data is a copy of the "data" part of the event.
func (e Event) Data() map[string]any {
	d := deepCopyMap(e.data)
	if d == nil {
		d = map[string]any{}
	}
	return d
}

// Raw is a copy of the whole event as it was received.
func (e Event) Raw() map[string]any { return deepCopyMap(e.raw) }

// MarshalJSON writes the whole event as it was received.
func (e Event) MarshalJSON() ([]byte, error) {
	if e.raw == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(e.raw)
}

// Equal is true when the two events have the same type, data and whole event.
func (e Event) Equal(other Event) bool {
	return e.typ == other.typ && reflect.DeepEqual(e.data, other.data) && reflect.DeepEqual(e.raw, other.raw)
}

// String shows the type and the data of the event.
func (e Event) String() string {
	return fmt.Sprintf("webhook.Event{type: %q, data: %v}", e.typ, e.data)
}

// IsSubscribe is true for both kinds of subscription event: a direct subscribe and a
// confirmed opt-in.
func (e Event) IsSubscribe() bool { return e.typ == TypeSubscribe || e.typ == TypeSubscribeConfirm }

// IsUnsubscribe is true for an unsubscribe.
func (e Event) IsUnsubscribe() bool { return e.typ == TypeUnsubscribe }

// ShouldStopSending is true when the address should not be written to again: an unsubscribe,
// a spam complaint or a hard bounce.
func (e Event) ShouldStopSending() bool {
	return e.typ == TypeUnsubscribe || e.typ == TypeSpam || e.IsHardBounce()
}

// Email is the email address the event is about; empty when the event carries none.
func (e Event) Email() string {
	if s, ok := e.data["email"].(string); ok {
		return js.Trim(s)
	}
	return ""
}

// IsHardBounce is true for a bounce that is a hard one: NewsMAN marks it as one (hard_bounce
// true, 1, "1" or "true"), or, without that mark, gives a reason that is not "soft".
func (e Event) IsHardBounce() bool {
	if e.typ != TypeBounce {
		return false
	}
	if flag, ok := e.data["hard_bounce"]; ok {
		switch f := flag.(type) {
		case bool:
			return f
		case string:
			return f == "1" || f == "true"
		}
		n, isNumber := js.Float(flag)
		return isNumber && n == 1
	}
	reason, _ := e.Meta("reason").(string)
	return reason != "" && !strings.Contains(strings.ToLower(reason), "soft")
}

// SendID is, on transactional mail, the id of the send (the send_id the send answered with).
func (e Event) SendID() string {
	v := e.data["send_id"]
	if s, ok := v.(string); ok {
		return s
	}
	text, _ := js.NumberText(v)
	return text
}

// Timestamp is when it happened, in seconds since 1970 (the "timestamp" beside "type"). ok is
// false when the event carries none.
func (e Event) Timestamp() (seconds float64, ok bool) { return number(e.raw["timestamp"]) }

// Date is when it happened, in UTC. ok is false when the event carries no timestamp, or one
// that is not a date (outside the years 1 to 9999).
func (e Event) Date() (t time.Time, ok bool) {
	seconds, ok := e.Timestamp()
	if !ok || seconds < -62135596800 || seconds >= 253402300800 {
		return time.Time{}, false
	}
	whole := math.Floor(seconds)
	micro := math.RoundToEven((seconds - whole) * 1e6)
	if micro >= 1e6 {
		whole++
		micro = 0
	}
	t = time.Unix(int64(whole), int64(micro)*1000).UTC()
	if t.Year() > 9999 {
		return time.Time{}, false
	}
	return t, true
}

// NewsletterID is, on view, click and newsletter_status, the id of the newsletter; empty when
// the event carries none.
func (e Event) NewsletterID() string { return e.text("newsletter_id") }

// SubscriberID is, on view and click, the id of the subscriber; empty when the event carries
// none.
func (e Event) SubscriberID() string { return e.text("subscriber_id") }

// Subject is the subject of the newsletter (view, click) or of the transactional message (from
// the "meta" part); empty when the event carries none.
func (e Event) Subject() string {
	if s := e.text("subject"); s != "" {
		return s
	}
	s, _ := e.Meta("subject").(string)
	return s
}

// Link is, on click, the link that was clicked; empty on the other events.
func (e Event) Link() string { return e.text("link") }

// ViewOnlineURL is, on view and click, the address of the newsletter's "view online" page.
func (e Event) ViewOnlineURL() string { return e.text("view_online_url") }

// Firstname is the first name of the subscriber, where the event carries it (view, click).
func (e Event) Firstname() string { return e.text("firstname") }

// Lastname is the last name of the subscriber, where the event carries it (view, click).
func (e Event) Lastname() string { return e.text("lastname") }

// NewsletterStatus is, on newsletter_status, the new status of the newsletter, a number as
// newsletter.all gives it (5 is sent). ok is false on the other events.
func (e Event) NewsletterStatus() (status float64, ok bool) {
	if e.typ != TypeNewsletterStatus {
		return 0, false
	}
	return number(e.data["status"])
}

// Meta is one value of the "meta" part of the data (for example "subject", "reason", "ip"),
// or nil when it is not there.
func (e Event) Meta(name string) any {
	if meta, ok := e.data["meta"].(map[string]any); ok {
		return deepCopy(meta[name])
	}
	return nil
}

// Get is one value of the data (for example "list_id"), or nil when it is not there.
func (e Event) Get(name string) any { return deepCopy(e.data[name]) }

// text is a text or a finite number of the data, as text; empty for anything else.
func (e Event) text(name string) string {
	v := e.data[name]
	if s, ok := v.(string); ok {
		return js.Trim(s)
	}
	if f, ok := js.Float(v); ok && !math.IsInf(f, 0) && !math.IsNaN(f) {
		text, _ := js.NumberText(v)
		return text
	}
	return ""
}

// number is a finite number, or a text that holds one.
func number(v any) (float64, bool) {
	if s, ok := v.(string); ok {
		return js.FromText(s)
	}
	f, ok := js.Float(v)
	if !ok || math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, false
	}
	return f, true
}

func deepCopyMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	c := maps.Clone(m)
	for k, v := range c {
		c[k] = deepCopy(v)
	}
	return c
}

func deepCopy(v any) any {
	switch t := v.(type) {
	case map[string]any:
		return deepCopyMap(t)
	case []any:
		c := make([]any, len(t))
		for i, item := range t {
			c[i] = deepCopy(item)
		}
		return c
	}
	return v
}
