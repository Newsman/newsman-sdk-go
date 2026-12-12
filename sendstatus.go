package newsman

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// SendState is how far a transactional message got.
type SendState string

// The values of SendState.
const (
	// SendStatePending: the history has nothing about the message (yet); ask again a little
	// later.
	SendStatePending SendState = "pending"
	// SendStateSent: NewsMAN handed the message to the recipient's mail server.
	SendStateSent SendState = "sent"
	// SendStateViewed: the recipient opened the message.
	SendStateViewed SendState = "viewed"
	// SendStateClicked: the recipient clicked a link in the message.
	SendStateClicked SendState = "clicked"
	// SendStateBounced: the recipient's mail server gave the message back.
	SendStateBounced SendState = "bounced"
	// SendStateRejected: NewsMAN did not send the message.
	SendStateRejected SendState = "rejected"
)

// The actions of the transactional history.
const (
	historySend   = "send"
	historyView   = "view"
	historyClick  = "click"
	historyBounce = "bounce"
	historyReject = "reject"
)

// The furthest point first: the state of a message is the first of these its history has.
var sendStates = []struct {
	action string
	state  SendState
}{
	{historyReject, SendStateRejected},
	{historyBounce, SendStateBounced},
	{historyClick, SendStateClicked},
	{historyView, SendStateViewed},
	{historySend, SendStateSent},
}

// SendStatus is what became of a transactional message for one recipient. The answer to a send
// says only "queued"; this says what happened after:
//
//	status, err := mailer.StatusOf(ctx, result)
//	if status.IsFailed() {
//		// status.State() is "rejected" or "bounced", status.Reason() says why
//	}
//
// The state is the furthest point the message reached: a message that was sent and then opened
// is "viewed".
type SendStatus struct {
	// SendID is the id NewsMAN answered the send with.
	SendID string
	// Email is the address of the recipient.
	Email string
	// Events are the history entries of the message (transactional.emailHistory), newest first,
	// as NewsMAN gave them.
	Events []Result
}

// State is one of the SendState values.
func (s *SendStatus) State() SendState {
	for _, st := range sendStates {
		if s.Has(st.action) {
			return st.state
		}
	}
	return SendStatePending
}

// IsPending is true when the history has nothing about the message (yet).
func (s *SendStatus) IsPending() bool { return s.State() == SendStatePending }

// IsSent is true when NewsMAN handed the message to the recipient's mail server, whatever came
// after: it stays true for a message that was opened, or given back.
func (s *SendStatus) IsSent() bool { return s.Has(historySend) }

// IsViewed is true when the recipient opened the message.
func (s *SendStatus) IsViewed() bool { return s.Has(historyView) }

// IsBounced is true when the recipient's mail server gave the message back.
func (s *SendStatus) IsBounced() bool { return s.Has(historyBounce) }

// IsRejected is true when NewsMAN did not send the message.
func (s *SendStatus) IsRejected() bool { return s.Has(historyReject) }

// IsFailed is true when the message did not reach the recipient: rejected by NewsMAN or given
// back.
func (s *SendStatus) IsFailed() bool { return s.IsRejected() || s.IsBounced() }

// Reason is why the message was rejected or given back; empty when it was not.
func (s *SendStatus) Reason() string {
	for _, action := range []string{historyReject, historyBounce} {
		for _, e := range s.Events {
			event := e.Map()
			if actionOf(event) == action {
				if r := metaText(event, "reason"); r != "" {
					return r
				}
				return metaText(event, "bounce_error_message")
			}
		}
	}
	return ""
}

// Has is true when the history has an entry with this action ("send", "view", "click",
// "bounce", "reject", or another action NewsMAN records).
func (s *SendStatus) Has(action string) bool {
	for _, e := range s.Events {
		if actionOf(e.Map()) == action {
			return true
		}
	}
	return false
}

// MarshalJSON writes the status as an object with the keys "send_id", "email", "state",
// "reason" and "events", for a log or a JSON answer.
func (s *SendStatus) MarshalJSON() ([]byte, error) {
	events := s.Events
	if events == nil {
		events = []Result{}
	}
	return json.Marshal(struct {
		SendID string    `json:"send_id"`
		Email  string    `json:"email"`
		State  SendState `json:"state"`
		Reason string    `json:"reason"`
		Events []Result  `json:"events"`
	}{s.SendID, s.Email, s.State(), s.Reason(), events})
}

// String is a short description: the id, the address, the state and the number of entries.
func (s *SendStatus) String() string {
	return fmt.Sprintf("SendStatus(send_id=%q, email=%q, state=%q, events=%d)", s.SendID, s.Email, s.State(), len(s.Events))
}

func actionOf(event map[string]any) any { return event["action"] }

func metaText(event map[string]any, key string) string {
	data, _ := event["data"].(map[string]any)
	meta, _ := data["meta"].(map[string]any)
	switch v := meta[key].(type) {
	case string:
		return v
	case json.Number:
		if i, err := strconv.ParseInt(v.String(), 10, 64); err == nil {
			return strconv.FormatInt(i, 10)
		}
		if f, err := v.Float64(); err == nil {
			return jsNumberText(f)
		}
		return v.String()
	}
	return ""
}

const (
	// How many history entries of a recipient Status reads at most.
	statusHistoryLimit = 1000
	statusPageSize     = 100
	// A reject is recorded without the send id, about a second after the send. It is taken as
	// this send's when it falls between these seconds before and after the time of the send.
	rejectBefore = 2
	rejectAfter  = 30
)

var timeBasedID = regexp.MustCompile(`(?i)^([0-9a-f]{8})-([0-9a-f]{4})-1([0-9a-f]{3})-[0-9a-f]{4}-[0-9a-f]{12}$`)

// stepsTo1970 are the 100-nanosecond steps from 1582-10-15, where a time-based id starts
// counting, to 1970.
const stepsTo1970 = 122192928000000000

// timeOfSendID is the moment a send id was made, in seconds since 1970 (cut towards zero);
// false when it carries none. NewsMAN's send ids are time-based UUIDs (version 1).
func timeOfSendID(sendID string) (int64, bool) {
	p := timeBasedID.FindStringSubmatch(sendID)
	if p == nil {
		return 0, false
	}
	steps, err := strconv.ParseInt(p[3]+p[2]+p[1], 16, 64)
	if err != nil {
		return 0, false
	}
	return (steps - stepsTo1970) / 10000000, true
}

// StatusOf says what became of a message for one recipient: sent, viewed, bounced, rejected,
// or nothing known yet. It reads the history of the recipient (transactional.emailHistory).
//
//	results, err := mailer.Send(ctx, email)
//	for _, result := range results {
//		status, err := mailer.StatusOf(ctx, result)
//	}
//
// NewsMAN writes the history a moment after the send (about a second, in what was seen), so a
// status asked at once is usually pending.
//
// It returns an *InvalidArgumentError when the result has no send id (the recipient was
// refused) or no address, and the errors of the client when a call fails.
func (m *TransactionalMailer) StatusOf(ctx context.Context, result SendResult) (*SendStatus, error) {
	return m.Status(ctx, result.SendID, result.Email)
}

// Status is StatusOf from a send id and the recipient's address, for a send made earlier:
//
//	status, err := mailer.Status(ctx, "d28a6e4a-f0e7-11f1-b74a-f779be742060", "john@example.org")
//	status.State() // "viewed"
//
// A message NewsMAN rejected is recorded without its send id. Such an entry is taken as this
// send's when it is for the same recipient and from the moment of the send, which is read from
// the send id (NewsMAN's ids carry their time). Two messages to one recipient within half a
// minute, both rejected, cannot be told apart.
//
// It returns an *InvalidArgumentError when the send id or the address is blank, and the errors
// of the client when a call fails.
func (m *TransactionalMailer) Status(ctx context.Context, sendID, email string) (*SendStatus, error) {
	id := trimJSSpace(sendID)
	recipient := trimJSSpace(email)
	if id == "" {
		return nil, invalidArgument("The status needs the send id NewsMAN answered the send with.")
	}
	if recipient == "" {
		return nil, invalidArgument("The status needs the email address of the recipient.")
	}

	sentAt, timed := timeOfSendID(id)
	var own, rejects []Result
	read := 0
	history := m.client.Paginate(ctx, "transactional.emailHistory", m.params(Params{"email": recipient}), PageSize(statusPageSize))
	for entry, err := range history {
		if err != nil {
			return nil, err
		}
		event := entry.Map()
		timestamp := historySeconds(event, "timestamp")
		if timed && timestamp < float64(sentAt-rejectBefore) {
			break
		}
		data, _ := event["data"].(map[string]any)
		eventSendID, _ := data["send_id"].(string)
		switch {
		case strings.EqualFold(eventSendID, id):
			own = append(own, entry)
		case timed && eventSendID == "" && event["action"] == historyReject && timestamp <= float64(sentAt+rejectAfter):
			rejects = append(rejects, entry)
		}
		read++
		if read >= statusHistoryLimit {
			break
		}
	}

	// An entry that carries the send id is certain; a reject matched by time is not, so it
	// counts only when the message left no entry of its own.
	events := own
	if len(events) == 0 {
		events = rejects
	}
	return &SendStatus{SendID: id, Email: recipient, Events: events}, nil
}

// historySeconds is a timestamp of the history as a number: 0 when it is missing or blank,
// not-a-number when it is not a number.
func historySeconds(event map[string]any, key string) float64 {
	switch v := event[key].(type) {
	case nil:
		return 0
	case json.Number:
		if f, err := v.Float64(); err == nil {
			return f
		}
	case string:
		if trimJSSpace(v) == "" {
			return 0
		}
		if f, ok := jsTextNumber(v); ok {
			return f
		}
	}
	return math.NaN()
}
