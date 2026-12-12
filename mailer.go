package newsman

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/mail"
	"reflect"
	"strings"
	"unicode/utf8"
)

// SendResult is what NewsMAN answers for one recipient of a transactional send.
type SendResult struct {
	// Email is the address of the recipient.
	Email string `json:"email"`
	// Status is "queued" when NewsMAN took the message (not that it was delivered: see
	// TransactionalMailer.StatusOf), or "rejected".
	Status string `json:"status"`
	// Reason is why the message was not accepted; empty when it was.
	Reason string `json:"reason,omitempty"`
	// SendID is the id of the send, the one the history and the webhook events carry.
	SendID string `json:"send_id,omitempty"`
}

// TransactionalMailer sends transactional emails through the NewsMAN HTTP API.
//
//	mailer, err := newsman.NewTransactionalMailer(client, 1000)
//	results, err := mailer.Send(ctx, newsman.Email{
//		From:    newsman.Address{Email: "shop@example.org"},
//		To:      []newsman.Recipient{{Email: "john@example.org"}},
//		Subject: "Your order",
//		HTML:    "<p>Thank you.</p>",
//	})
//
// The timeout and the retries are those of the client; for other ones give the mailer a copy
// made with client.With(...). A mailer is safe for use by many goroutines at once.
type TransactionalMailer struct {
	client    *Client
	listID    any
	accountID string
}

// MailerOption changes a setting of NewTransactionalMailer.
type MailerOption func(*TransactionalMailer)

// WithSMTPAccount makes the mailer send through a specific SMTP account, when the list has
// several (the ID shown with the SMTP settings in NewsMAN).
func WithSMTPAccount(accountID string) MailerOption {
	return func(m *TransactionalMailer) { m.accountID = accountID }
}

// NewTransactionalMailer makes a mailer that sends with the client.
//
// listID is the list from which NewsMAN identifies the SMTP account: a whole number or a
// non-empty text. It returns an *InvalidArgumentError when the client is nil or the list is
// missing.
func NewTransactionalMailer(client *Client, listID any, opts ...MailerOption) (*TransactionalMailer, error) {
	if client == nil {
		return nil, invalidArgument("TransactionalMailer needs a client.")
	}
	if !isListID(listID) {
		return nil, invalidArgument("The mailer needs the list that owns the SMTP account: list_id.")
	}
	m := &TransactionalMailer{client: client, listID: listID}
	for _, opt := range opts {
		if opt != nil {
			opt(m)
		}
	}
	return m, nil
}

func isListID(v any) bool {
	if s, ok := v.(string); ok {
		return s != ""
	}
	if v == nil {
		return false
	}
	switch reflect.TypeOf(v).Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	}
	return false
}

// ListID is the list from which NewsMAN identifies the SMTP account.
func (m *TransactionalMailer) ListID() any { return m.listID }

// AccountID is the SMTP account the mailer sends through, or "" for the one of the list.
func (m *TransactionalMailer) AccountID() string { return m.accountID }

// String says what the mailer sends through (never the API key).
func (m *TransactionalMailer) String() string {
	return fmt.Sprintf("TransactionalMailer(list_id=%#v, account_id=%q)", m.listID, m.accountID)
}

// params are the parameters of a call: the list first, the SMTP account last when there is one.
func (m *TransactionalMailer) params(more Params) Params {
	p := Params{"list_id": m.listID}
	for k, v := range more {
		p[k] = v
	}
	if m.accountID != "" {
		p["account_id"] = m.accountID
	}
	return p
}

// Send checks the email and sends it. An email that names a stored template goes through
// transactional.messageSendTemplate, any other through messageSend.
//
// It returns one result per recipient. "queued" means NewsMAN took the message, not that it was
// delivered: see StatusOf. It returns an *InvalidArgumentError when the email is incomplete
// (nothing is sent), and the errors of the client when the call fails.
func (m *TransactionalMailer) Send(ctx context.Context, email Email) ([]SendResult, error) {
	built, err := email.Build()
	if err != nil {
		return nil, err
	}
	var params any // null, not an empty object, when there are none
	if built.Params != nil {
		params = built.Params
	}
	answer, err := m.client.call(ctx, built.Operation, m.params(Params{
		"message": built.Message, "recipients": built.Recipients, "params": params,
	}))
	if err != nil {
		return nil, err
	}
	return sendResults(answer), nil
}

// SendRaw sends a message that is already MIME encoded (RFC 822 / RFC 5322 text: its headers, an
// empty line, its body), for example one written by a MIME library, through
// transactional.messageSendRaw.
//
//	mailer.SendRaw(ctx, []byte("From: shop@example.org\r\nTo: john@example.org\r\n"+
//		"Subject: Hello\r\n\r\nThank you"))
//
// The message is sent to the recipients given, or, when none are given, to the addresses in its
// To, Cc and Bcc headers, each once. Its Bcc and Resent-Bcc headers are left out of what is sent,
// so the other recipients do not see the hidden ones; the rest is sent byte for byte. The bytes
// given are not changed. The message must be UTF-8 text (MIME messages are ASCII).
//
// NewsMAN takes the recipients of a MIME message as plain addresses (with the {"email", "name"}
// form of the other send operations it answers "queued" and delivers nothing).
//
// It returns one result per recipient, or an *InvalidArgumentError, before anything is sent,
// when the message is not text or has no recipient, or a recipient is blank.
func (m *TransactionalMailer) SendRaw(ctx context.Context, mime []byte, recipients ...string) ([]SendResult, error) {
	if !utf8.Valid(mime) {
		return nil, invalidArgument("The MIME message must be text: encode its parts that are not ASCII (base64 or quoted-printable).")
	}
	fields, body := splitHeader(mime)
	if len(recipients) == 0 {
		found, err := headerRecipients(fields)
		if err != nil {
			return nil, err
		}
		if len(found) == 0 {
			return nil, invalidArgument("The message has no recipient: set its To, Cc or Bcc header, or pass recipients.")
		}
		recipients = found
	}
	addresses := make([]string, 0, len(recipients))
	for _, r := range recipients {
		address := trimJSSpace(r)
		if address == "" {
			return nil, invalidArgument("A recipient of the message has no email address.")
		}
		addresses = append(addresses, address)
	}

	var out bytes.Buffer
	out.Grow(len(mime))
	for _, f := range fields {
		if !f.hidden() {
			out.Write(f.raw)
		}
	}
	out.Write(body)

	answer, err := m.client.call(ctx, "transactional.messageSendRaw", m.params(Params{
		"mime_message": out.String(), "recipients": addresses,
	}))
	if err != nil {
		return nil, err
	}
	return sendResults(answer), nil
}

// headerField is one field of the header of a MIME message, as written (with its folded lines
// and its line end).
type headerField struct {
	name string
	raw  []byte
}

func (f headerField) hidden() bool {
	return strings.EqualFold(f.name, "bcc") || strings.EqualFold(f.name, "resent-bcc")
}

// value is the unfolded value of the field.
func (f headerField) value() string {
	_, v, _ := strings.Cut(string(f.raw), ":")
	v = strings.NewReplacer("\r\n", "", "\n", "", "\r", "").Replace(v)
	return strings.TrimSpace(v)
}

// splitHeader cuts a message into the fields of its header and the rest: the empty line and the
// body. A message without an empty line is all header.
func splitHeader(mime []byte) ([]headerField, []byte) {
	var fields []headerField
	var starts []int
	pos := 0
	for pos < len(mime) {
		end := len(mime)
		if i := bytes.IndexByte(mime[pos:], '\n'); i >= 0 {
			end = pos + i + 1
		}
		line := mime[pos:end]
		if len(bytes.TrimRight(line, "\r\n")) == 0 {
			break // the empty line that ends the header
		}
		if (line[0] == ' ' || line[0] == '\t') && len(fields) > 0 {
			// A folded line belongs to the field before it.
			last := len(fields) - 1
			fields[last].raw = mime[starts[last]:end]
		} else {
			name, _, _ := bytes.Cut(line, []byte(":"))
			fields = append(fields, headerField{name: strings.TrimSpace(string(name)), raw: line})
			starts = append(starts, pos)
		}
		pos = end
	}
	return fields, mime[pos:]
}

// headerRecipients are the addresses in the To, Cc and Bcc fields, each once.
func headerRecipients(fields []headerField) ([]string, error) {
	var found []string
	seen := map[string]bool{}
	for _, name := range []string{"to", "cc", "bcc"} {
		for _, f := range fields {
			if !strings.EqualFold(f.name, name) || f.value() == "" {
				continue
			}
			list, err := mail.ParseAddressList(f.value())
			if err != nil {
				return nil, invalidArgument("The %s header of the message cannot be read: %v.", f.name, err)
			}
			for _, a := range list {
				if a.Address != "" && !seen[a.Address] {
					seen[a.Address] = true
					found = append(found, a.Address)
				}
			}
		}
	}
	return found, nil
}

// sendResults is the answer of a send as a list of results; what is not a result is left out.
func sendResults(answer Result) []SendResult {
	var items []json.RawMessage
	if json.Unmarshal(answer.raw, &items) != nil {
		return []SendResult{}
	}
	results := make([]SendResult, 0, len(items))
	for _, item := range items {
		var entry map[string]any
		if (Result{raw: item}).Decode(&entry) != nil || entry == nil {
			continue
		}
		text := func(key string) string {
			s, _ := scalarText(entry[key])
			return s
		}
		results = append(results, SendResult{Email: text("email"), Status: text("status"), Reason: text("reason"), SendID: text("send_id")})
	}
	return results
}
