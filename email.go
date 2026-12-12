package newsman

// Transactional email: the message as an Email value, sent with a TransactionalMailer.

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// MaxCc is the most people in Cc that NewsMAN takes.
const MaxCc = 50

// Address is an email address with the name shown next to it.
//
//	newsman.Address{Email: "shop@example.org", Name: "My Shop"}
type Address struct {
	// Email is the address: "shop@example.org".
	Email string `json:"email"`
	// Name is the name shown with the address, on one line; "" for none.
	Name string `json:"name"`
}

// Recipient is one recipient of a message. Each recipient gets their own copy.
//
//	newsman.Recipient{Email: "john@example.org", Name: "John", Params: map[string]any{"order": "1042"}}
type Recipient struct {
	// Email is the address.
	Email string `json:"email"`
	// Name is the name shown with the address, on one line; "" for none.
	Name string `json:"name"`
	// Params are values for this recipient only, for the placeholders of the message.
	Params map[string]any `json:"params,omitempty"`
}

// Header is an extra header of a message.
type Header struct {
	// Name is the header name: letters, digits and !#$%&'*+.^_`|~- only.
	Name string `json:"name"`
	// Value is the header value, on one line.
	Value string `json:"value"`
}

// Attachment is a file sent with a message, by its content: Content (the bytes) or Base64 (the
// bytes already encoded in base64). See AttachmentFromFile for a file on disk.
//
//	newsman.Attachment{Name: "invoice.pdf", Content: pdf, ContentType: "application/pdf"}
type Attachment struct {
	// Name is the file name the recipient sees.
	Name string
	// Content is the bytes of the file. A non-nil empty slice is an empty file.
	Content []byte
	// Base64 is the file already encoded in base64, in place of Content. White space in it is
	// left out.
	Base64 string
	// ContentType is what the file is, for example "application/pdf"; default
	// "application/octet-stream".
	ContentType string
}

// InlineImage is an image shown inside the HTML body. The HTML refers to it as "cid:" and the
// id: <img src="cid:logo">.
//
//	newsman.InlineImage{CID: "logo", Content: png, ContentType: "image/png", Name: "logo.png"}
type InlineImage struct {
	// CID is the id the HTML refers to: letters, digits, dot, dash, underscore.
	CID string
	// Content is the bytes of the image.
	Content []byte
	// Base64 is the image already encoded in base64, in place of Content.
	Base64 string
	// ContentType is what the image is, for example "image/png"; default
	// "application/octet-stream".
	ContentType string
	// Name is the file name of the image; the id when empty. Give one with an extension.
	Name string
}

// Email is a transactional email.
//
//	email := newsman.Email{
//		From:    newsman.Address{Email: "shop@example.org", Name: "My Shop"},
//		To:      []newsman.Recipient{{Email: "john@example.org", Name: "John"}},
//		Subject: "Your order",
//		HTML:    "<p>Thank you.</p>",
//	}
//
// From, To and Subject are always needed. The body is either given here (HTML, Text) or taken
// from a template stored in NewsMAN (Template, HTMLTemplate, TextTemplate). A field left empty
// is not set.
type Email struct {
	// From is the sender.
	From Address
	// To are the recipients. Each recipient gets their own copy of the message.
	To []Recipient
	// Subject is the subject, on one line.
	Subject string
	// HTML is the body as HTML.
	HTML string
	// Text is the body as plain text. Given with HTML, a mail program shows the one it prefers.
	Text string
	// Template is the id of a template stored in the NewsMAN account, used for the body.
	Template string
	// HTMLTemplate is the id of a stored template used for the HTML body only.
	HTMLTemplate string
	// TextTemplate is the id of a stored template used for the text body only.
	TextTemplate string
	// TemplateEngine is the engine that fills the placeholders, for example "handlebars".
	TemplateEngine string
	// Params are the values shared by all recipients, for the placeholders of the message.
	Params map[string]any
	// Headers are extra headers, sent in their order. A later header with the same name replaces
	// the value of an earlier one.
	Headers []Header
	// ReplyTo is the address the answers go to (the Reply-To header); nil for none. It replaces
	// a Reply-To header given in Headers.
	ReplyTo *Address
	// Cc are people in Cc, at most MaxCc. Every copy of the message shows them in its Cc header,
	// and they get a copy of their own with the copy of each recipient: with two recipients,
	// two copies. See ToAndCc.
	Cc []Address
	// Bcc are addresses that get a hidden copy of every message.
	Bcc []string
	// Attachments are the files sent with the message.
	Attachments []Attachment
	// Images are the images the HTML body shows with <img src="cid:...">.
	Images []InlineImage
}

// BuiltEmail is an Email turned into the parameters of the API.
type BuiltEmail struct {
	// Operation is "transactional.messageSend", or "transactional.messageSendTemplate" for a
	// stored template.
	Operation string
	// Message is the "message" parameter.
	Message EmailMessage
	// Recipients is the "recipients" parameter.
	Recipients []Recipient
	// Params is the "params" parameter: the values shared by all recipients, nil when there are
	// none (sent as null).
	Params map[string]any
}

// EmailMessage is the "message" parameter of the transactional send operations. Its fields are
// written in the order NewsMAN was checked with; the empty ones are left out.
type EmailMessage struct {
	FromName       string      `json:"from_name"`
	FromEmail      string      `json:"from_email"`
	Subject        string      `json:"subject"`
	HTML           string      `json:"html,omitempty"`
	Text           string      `json:"text,omitempty"`
	TemplateID     string      `json:"template_id,omitempty"`
	HTMLTemplateID string      `json:"html_template_id,omitempty"`
	TextTemplateID string      `json:"text_template_id,omitempty"`
	TemplateEngine string      `json:"template_engine,omitempty"`
	Cc             []Address   `json:"cc,omitempty"`
	Bcc            []string    `json:"bcc,omitempty"`
	ReplyToEmail   string      `json:"replyto_email,omitempty"`
	ReplyToName    string      `json:"replyto_name,omitempty"`
	Headers        []Header    `json:"headers,omitempty"`
	Images         []EmailFile `json:"images,omitempty"`
	Attachments    []EmailFile `json:"attachments,omitempty"`
}

// EmailFile is an attachment or an inline image as NewsMAN takes it, the content in base64.
// CID is set for an image only.
type EmailFile struct {
	Name        string `json:"name"`
	CID         string `json:"cid,omitempty"`
	ContentType string `json:"content_type"`
	Content     string `json:"content"`
}

var (
	// The characters a header name may hold (RFC 9110 "token").
	headerNamePattern = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")
	contentIDPattern  = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	base64Pattern     = regexp.MustCompile(`^[A-Za-z0-9+/]*={0,2}$`)
)

// notInAddress is what no part of an address may hold: white space, control characters, and the
// characters that would start a second address or a display name.
const notInAddress = `\t\n\v\f\r \x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}\x00-\x1f\x7f-\x9f@<>,;"`

var addressPattern = regexp.MustCompile(`^[^` + notInAddress + `]+@[^` + notInAddress + `]+\.[^` + notInAddress + `]+$`)

// Build checks the email and turns it into the parameters of the API: those of
// transactional.messageSend, or of messageSendTemplate when the email names a stored template.
// TransactionalMailer.Send calls it; call it directly to see what would be sent.
//
// It returns an *InvalidArgumentError when the sender, a recipient, the subject or the body is
// missing or not valid. The email is not changed.
func (e Email) Build() (BuiltEmail, error) {
	if e.From.Email == "" {
		return BuiltEmail{}, invalidArgument(`The email has no sender: set "from".`)
	}
	if e.Subject == "" {
		return BuiltEmail{}, invalidArgument(`The email has no subject: set "subject".`)
	}
	var m EmailMessage
	var err error
	if m.FromName, err = singleLine(e.From.Name, "The sender name"); err != nil {
		return BuiltEmail{}, err
	}
	if m.FromEmail, err = checkAddress(e.From.Email); err != nil {
		return BuiltEmail{}, err
	}
	if m.Subject, err = singleLine(e.Subject, "The subject"); err != nil {
		return BuiltEmail{}, err
	}

	stored := e.Template != "" || e.HTMLTemplate != "" || e.TextTemplate != ""
	if stored {
		if e.HTML != "" || e.Text != "" {
			return BuiltEmail{}, invalidArgument("The email has both a stored template and a body: keep one.")
		}
		m.TemplateID, m.HTMLTemplateID, m.TextTemplateID = e.Template, e.HTMLTemplate, e.TextTemplate
	} else {
		if e.HTML == "" && e.Text == "" {
			return BuiltEmail{}, invalidArgument(`The email has no body: set "html", "text" or "template".`)
		}
		m.HTML, m.Text = e.HTML, e.Text
	}
	m.TemplateEngine = e.TemplateEngine

	// One entry per address (in any case): the place of the first, the name of the last.
	position := map[string]int{}
	for _, person := range e.Cc {
		address, err := checkAddress(person.Email)
		if err != nil {
			return BuiltEmail{}, err
		}
		name, err := singleLine(person.Name, "The Cc name")
		if err != nil {
			return BuiltEmail{}, err
		}
		key := strings.ToLower(address)
		if i, ok := position[key]; ok {
			m.Cc[i] = Address{Email: address, Name: name}
			continue
		}
		position[key] = len(m.Cc)
		m.Cc = append(m.Cc, Address{Email: address, Name: name})
	}
	if len(m.Cc) > MaxCc {
		return BuiltEmail{}, invalidArgument("An email may have at most %d people in Cc.", MaxCc)
	}

	seen := map[string]bool{}
	for _, entry := range e.Bcc {
		address, err := checkAddress(entry)
		if err != nil {
			return BuiltEmail{}, err
		}
		if !seen[address] {
			seen[address] = true
			m.Bcc = append(m.Bcc, address)
		}
	}

	if e.ReplyTo != nil {
		if m.ReplyToEmail, err = checkAddress(e.ReplyTo.Email); err != nil {
			return BuiltEmail{}, err
		}
		if m.ReplyToName, err = singleLine(e.ReplyTo.Name, "The reply-to name"); err != nil {
			return BuiltEmail{}, err
		}
	}

	headerAt := map[string]int{}
	for _, h := range e.Headers {
		if !headerNamePattern.MatchString(h.Name) {
			return BuiltEmail{}, invalidArgument("The header name is not valid.")
		}
		if e.ReplyTo != nil && strings.EqualFold(h.Name, "reply-to") {
			// The ReplyTo of the email replaces a Reply-To header given by hand.
			continue
		}
		value, err := singleLine(h.Value, "The header value")
		if err != nil {
			return BuiltEmail{}, err
		}
		if i, ok := headerAt[h.Name]; ok {
			m.Headers[i].Value = value
			continue
		}
		headerAt[h.Name] = len(m.Headers)
		m.Headers = append(m.Headers, Header{Name: h.Name, Value: value})
	}

	for _, image := range e.Images {
		if !contentIDPattern.MatchString(image.CID) {
			return BuiltEmail{}, invalidArgument("The content id of an image may hold letters, digits, dots, dashes and underscores only.")
		}
		name := image.Name
		if name == "" {
			name = image.CID
		}
		file, err := encodeFile(name, image.Content, image.Base64, image.ContentType)
		if err != nil {
			return BuiltEmail{}, err
		}
		file.CID = image.CID
		m.Images = append(m.Images, file)
	}
	for _, a := range e.Attachments {
		file, err := encodeFile(a.Name, a.Content, a.Base64, a.ContentType)
		if err != nil {
			return BuiltEmail{}, err
		}
		m.Attachments = append(m.Attachments, file)
	}

	if len(e.To) == 0 {
		return BuiltEmail{}, invalidArgument(`The email has no recipient: set "to".`)
	}
	recipients := make([]Recipient, 0, len(e.To))
	for _, r := range e.To {
		address, err := checkAddress(r.Email)
		if err != nil {
			return BuiltEmail{}, err
		}
		name, err := singleLine(r.Name, "The recipient name")
		if err != nil {
			return BuiltEmail{}, err
		}
		built := Recipient{Email: address, Name: name}
		if len(r.Params) > 0 {
			built.Params = r.Params
		}
		recipients = append(recipients, built)
	}

	operation := "transactional.messageSend"
	if stored {
		operation = "transactional.messageSendTemplate"
	}
	var params map[string]any
	if len(e.Params) > 0 {
		params = e.Params
	}
	return BuiltEmail{Operation: operation, Message: m, Recipients: recipients, Params: params}, nil
}

// ToAndCc gives the recipients and the people in Cc of a message written for an ordinary mail
// server the way NewsMAN can deliver them: with one recipient the people in Cc are a real Cc;
// with several recipients (or none) they are recipients too, each with a copy of their own, so
// that nobody gets the message twice.
//
//	email.To, email.Cc = newsman.ToAndCc(to, cc)
//
// The slices returned are new ones.
func ToAndCc(to []Recipient, cc []Address) ([]Recipient, []Address) {
	all := append([]Recipient(nil), to...)
	if len(to) == 1 && len(cc) > 0 {
		return all, append([]Address(nil), cc...)
	}
	for _, person := range cc {
		all = append(all, Recipient{Email: person.Email, Name: person.Name})
	}
	return all, nil
}

// AttachmentFromFile reads a file on disk into an attachment named after the file, of the type
// "application/octet-stream". Change Name and ContentType of the result as needed:
//
//	invoice, err := newsman.AttachmentFromFile("/path/invoice.pdf")
//	invoice.ContentType = "application/pdf"
//
// The file is read at once. It returns an *InvalidArgumentError when the file cannot be read.
func AttachmentFromFile(path string) (Attachment, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return Attachment{}, invalidArgument("The file %s cannot be read.", path)
	}
	if content == nil {
		content = []byte{}
	}
	return Attachment{Name: filepath.Base(path), Content: content, ContentType: "application/octet-stream"}, nil
}

func checkAddress(value string) (string, error) {
	trimmed := trimJSSpace(value)
	if !addressPattern.MatchString(trimmed) {
		return "", invalidArgument("The email address is not valid.")
	}
	return trimmed, nil
}

// singleLine refuses what ends a line in a mail header, and the character that ends a text for
// many programs.
func singleLine(value, what string) (string, error) {
	if strings.ContainsAny(value, "\r\n\x00") {
		return "", invalidArgument("%s must be a single line.", what)
	}
	return value, nil
}

func encodeFile(name string, content []byte, encoded, contentType string) (EmailFile, error) {
	if trimJSSpace(name) == "" {
		return EmailFile{}, invalidArgument("The file needs a name.")
	}
	var text string
	switch {
	case encoded != "":
		text = strings.Map(func(r rune) rune {
			if isJSSpace(r) {
				return -1
			}
			return r
		}, encoded)
		if !base64Pattern.MatchString(text) {
			return EmailFile{}, invalidArgument("The file %s is not valid base64.", name)
		}
	case content != nil:
		text = base64.StdEncoding.EncodeToString(content)
	default:
		return EmailFile{}, invalidArgument("The file %s has no content.", name)
	}
	if _, err := singleLine(name, "The file name"); err != nil {
		return EmailFile{}, err
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	if _, err := singleLine(contentType, "The content type"); err != nil {
		return EmailFile{}, err
	}
	return EmailFile{Name: name, ContentType: contentType, Content: text}, nil
}
