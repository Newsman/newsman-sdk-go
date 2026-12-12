package newsman

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const noAddress = "The email address is not valid."

func baseEmail() Email {
	return Email{
		From:    Address{Email: "shop@example.org", Name: "My Shop"},
		To:      []Recipient{{Email: "john@example.org", Name: "John", Params: map[string]any{"order": "1042"}}},
		Subject: "Your order {{order}}",
		HTML:    "<p>Thank you for order {{order}}.</p>",
	}
}

func emailWith(change func(*Email)) Email {
	e := baseEmail()
	if change != nil {
		change(&e)
	}
	return e
}

// refusal is the message of the error Build returns for an email.
func refusal(t *testing.T, e Email) string {
	t.Helper()
	_, err := e.Build()
	var ie *InvalidArgumentError
	if !errors.As(err, &ie) {
		t.Fatalf("no InvalidArgumentError: %v", err)
	}
	return ie.Message
}

func mustBuild(t *testing.T, e Email) BuiltEmail {
	t.Helper()
	built, err := e.Build()
	if err != nil {
		t.Fatal(err)
	}
	return built
}

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	text, err := toJSON(v)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

// requestBody is the JSON body of a request, numbers kept as written.
func requestBody(t *testing.T, req *HTTPRequest) map[string]any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(req.Body))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		t.Fatal(err)
	}
	return m
}

// requestKeys are the top-level keys of the JSON body of a request, in their order.
func requestKeys(t *testing.T, req *HTTPRequest) []string {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(req.Body))
	if _, err := dec.Token(); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, key.(string))
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			t.Fatal(err)
		}
	}
	return keys
}

func newMailer(t *testing.T, c *Client, listID any, opts ...MailerOption) *TransactionalMailer {
	t.Helper()
	m, err := NewTransactionalMailer(c, listID, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func isInvalidArgument(err error) bool {
	var ie *InvalidArgumentError
	return errors.As(err, &ie)
}

// -- building an email -------------------------------------------------------------------------

func TestCarriesNoneOfTheExtrasWhenThereAreNone(t *testing.T) {
	built := mustBuild(t, baseEmail())
	if built.Operation != "transactional.messageSend" || built.Params != nil {
		t.Fatal(built.Operation, built.Params)
	}
	if got := jsonOf(t, built.Message); got != `{"from_name":"My Shop","from_email":"shop@example.org","subject":"Your order {{order}}","html":"<p>Thank you for order {{order}}.</p>"}` {
		t.Fatal(got)
	}
	if got := jsonOf(t, built.Recipients); got != `[{"email":"john@example.org","name":"John","params":{"order":"1042"}}]` {
		t.Fatal(got)
	}
}

func TestTakesAddressesAsPlainTextAndSeveralRecipients(t *testing.T) {
	built := mustBuild(t, emailWith(func(e *Email) {
		e.From = Address{Email: " shop@example.org "}
		e.To = []Recipient{{Email: "a@example.org"}, {Email: "b@example.org", Params: map[string]any{}}}
		e.Text = "Thank you"
		e.Params = map[string]any{"shop": "My Shop"}
	}))
	m := built.Message
	if m.FromName != "" || m.FromEmail != "shop@example.org" || m.Text != "Thank you" {
		t.Fatal(m)
	}
	if got := jsonOf(t, built.Recipients); got != `[{"email":"a@example.org","name":""},{"email":"b@example.org","name":""}]` {
		t.Fatal(got)
	}
	if !reflect.DeepEqual(built.Params, map[string]any{"shop": "My Shop"}) {
		t.Fatal(built.Params)
	}
}

func TestGivesAttachmentsImagesHeadersAndHiddenCopiesTheShapeTheAPIAccepts(t *testing.T) {
	built := mustBuild(t, emailWith(func(e *Email) {
		e.TemplateEngine = "handlebars"
		e.Headers = []Header{{"X-Order", "1042"}}
		e.ReplyTo = &Address{Email: "help@example.org", Name: "Help desk"}
		e.Cc = []Address{{Email: "boss@example.org"}, {Email: "team@example.org", Name: "Team"}}
		e.Bcc = []string{"audit@example.org", "audit@example.org", "boss@example.org"}
		e.Attachments = []Attachment{
			{Name: "a.txt", Content: []byte("héllo")},
			{Name: "b.bin", Content: []byte{0, 255, 16}, ContentType: "application/x-thing"},
			{Name: "c.bin", Content: []byte{1, 2}},
			{Name: "d.pdf", Base64: "JVBERi0x\nLjQ=", ContentType: "application/pdf"},
		}
		e.Images = []InlineImage{{CID: "logo", Content: []byte{137, 80, 78, 71}, ContentType: "image/png"}}
	}))
	// The order of the keys is the order they are sent in, the same as the other NewsMAN SDKs.
	want := `{"from_name":"My Shop","from_email":"shop@example.org","subject":"Your order {{order}}",` +
		`"html":"<p>Thank you for order {{order}}.</p>","template_engine":"handlebars",` +
		`"cc":[{"email":"boss@example.org","name":""},{"email":"team@example.org","name":"Team"}],` +
		`"bcc":["audit@example.org","boss@example.org"],"replyto_email":"help@example.org","replyto_name":"Help desk",` +
		`"headers":[{"name":"X-Order","value":"1042"}],` +
		`"images":[{"name":"logo","cid":"logo","content_type":"image/png","content":"iVBORw=="}],` +
		`"attachments":[{"name":"a.txt","content_type":"application/octet-stream","content":"aMOpbGxv"},` +
		`{"name":"b.bin","content_type":"application/x-thing","content":"AP8Q"},` +
		`{"name":"c.bin","content_type":"application/octet-stream","content":"AQI="},` +
		`{"name":"d.pdf","content_type":"application/pdf","content":"JVBERi0xLjQ="}]}`
	if got := jsonOf(t, built.Message); got != want {
		t.Fatalf("\n got %s\nwant %s", got, want)
	}
}

func TestEncodesALargeAttachmentWhole(t *testing.T) {
	data := make([]byte, 200_000)
	for i := range data {
		data[i] = byte(i % 251)
	}
	built := mustBuild(t, emailWith(func(e *Email) { e.Attachments = []Attachment{{Name: "big.bin", Content: data}} }))
	decoded, err := base64.StdEncoding.DecodeString(built.Message.Attachments[0].Content)
	if err != nil || !bytes.Equal(decoded, data) {
		t.Fatal(err)
	}
}

func TestUsesTheTemplateOperationForAStoredTemplate(t *testing.T) {
	built := mustBuild(t, Email{
		From: Address{Email: "shop@example.org"}, To: []Recipient{{Email: "john@example.org"}}, Subject: "Hello",
		Template: "welcome", HTMLTemplate: "welcome_html", TextTemplate: "welcome_text",
	})
	if built.Operation != "transactional.messageSendTemplate" {
		t.Fatal(built.Operation)
	}
	if got := jsonOf(t, built.Message); got != `{"from_name":"","from_email":"shop@example.org","subject":"Hello","template_id":"welcome","html_template_id":"welcome_html","text_template_id":"welcome_text"}` {
		t.Fatal(got)
	}
}

func TestRefuses(t *testing.T) {
	cases := []struct {
		name    string
		change  func(*Email)
		message string
	}{
		{"no sender", func(e *Email) { e.From = Address{} }, `The email has no sender: set "from".`},
		{"no subject", func(e *Email) { e.Subject = "" }, `The email has no subject: set "subject".`},
		{"no recipient", func(e *Email) { e.To = []Recipient{} }, `The email has no recipient: set "to".`},
		{"no body", func(e *Email) { e.HTML = "" }, `The email has no body: set "html", "text" or "template".`},
		{"a stored template and a body", func(e *Email) { e.Template = "welcome" }, "The email has both a stored template and a body: keep one."},
		{"a sender that is not an address", func(e *Email) { e.From = Address{Email: "shop"} }, noAddress},
		{"a recipient that is not an address", func(e *Email) { e.To = []Recipient{{Email: "john@example"}} }, noAddress},
		{"two addresses in one", func(e *Email) { e.To = []Recipient{{Email: "a@example.org, b@example.org"}} }, noAddress},
		{"a hidden copy that is not an address", func(e *Email) { e.Bcc = []string{"nobody"} }, noAddress},
		{"a reply address that is not an address", func(e *Email) { e.ReplyTo = &Address{Email: "x"} }, noAddress},
		{"a Cc that is not an address", func(e *Email) { e.Cc = []Address{{Email: "a@example.org, b@example.org"}} }, noAddress},
		{"a line break in a Cc name", func(e *Email) { e.Cc = []Address{{Email: "a@example.org", Name: "A\nBcc: x@y.ro"}} }, "The Cc name must be a single line."},
		{"a line break in the reply-to name", func(e *Email) { e.ReplyTo = &Address{Email: "a@example.org", Name: "A\nB"} }, "The reply-to name must be a single line."},
		{"a subject with a line break", func(e *Email) { e.Subject = "Hi\r\nBcc: evil@example.org" }, "The subject must be a single line."},
		{"a sender name with a line break", func(e *Email) { e.From = Address{Email: "a@example.org", Name: "A\nB"} }, "The sender name must be a single line."},
		{"a recipient name with a line break", func(e *Email) { e.To = []Recipient{{Email: "a@example.org", Name: "A\rB"}} }, "The recipient name must be a single line."},
		{"a header value with a line break", func(e *Email) { e.Headers = []Header{{"X-A", "a\nb"}} }, "The header value must be a single line."},
		{"a header name with a colon", func(e *Email) { e.Headers = []Header{{"X-A: b", "a"}} }, "The header name is not valid."},
		{"a file without a name", func(e *Email) { e.Attachments = []Attachment{{Name: " ", Content: []byte("x")}} }, "The file needs a name."},
		{"a file name with a line break", func(e *Email) { e.Attachments = []Attachment{{Name: "a\nb", Content: []byte("x")}} }, "The file name must be a single line."},
		{"a file without content", func(e *Email) { e.Attachments = []Attachment{{Name: "a.txt"}} }, "The file a.txt has no content."},
		{"a file with broken base64", func(e *Email) { e.Attachments = []Attachment{{Name: "a.txt", Base64: "a b*c"}} }, "The file a.txt is not valid base64."},
		{"an image id that could not be referred to", func(e *Email) {
			e.Images = []InlineImage{{CID: "my logo", Content: []byte("x"), ContentType: "image/png"}}
		}, "The content id of an image may hold letters, digits, dots, dashes and underscores only."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := refusal(t, emailWith(c.change)); got != c.message {
				t.Fatal(got)
			}
		})
	}
}

func TestRefusesAnEmailWithANeededFieldLeftOut(t *testing.T) {
	for _, c := range []struct {
		change  func(*Email)
		message string
	}{
		{func(e *Email) { e.From = Address{} }, `The email has no sender: set "from".`},
		{func(e *Email) { e.From = Address{Name: "Shop"} }, `The email has no sender: set "from".`},
		{func(e *Email) { e.Subject = "" }, `The email has no subject: set "subject".`},
		{func(e *Email) { e.To = nil }, `The email has no recipient: set "to".`},
		{func(e *Email) { e.HTML = "" }, `The email has no body: set "html", "text" or "template".`},
	} {
		if got := refusal(t, emailWith(c.change)); got != c.message {
			t.Fatal(got)
		}
	}
}

func TestTakesAFieldLeftEmptyAsNotSet(t *testing.T) {
	built := mustBuild(t, emailWith(func(e *Email) {
		e.From.Name = ""
		e.To = []Recipient{{Email: "john@example.org"}}
		e.Params = map[string]any{}
		e.Headers = []Header{}
		e.Bcc = []string{}
		e.Attachments = []Attachment{}
		e.Images = nil
	}))
	if got := jsonOf(t, built.Message); got != `{"from_name":"","from_email":"shop@example.org","subject":"Your order {{order}}","html":"<p>Thank you for order {{order}}.</p>"}` {
		t.Fatal(got)
	}
	if got := jsonOf(t, built.Recipients); got != `[{"email":"john@example.org","name":""}]` || built.Params != nil {
		t.Fatal(got, built.Params)
	}
}

func TestTakesOneHiddenCopy(t *testing.T) {
	built := mustBuild(t, emailWith(func(e *Email) { e.Bcc = []string{" audit@example.org "} }))
	if !reflect.DeepEqual(built.Message.Bcc, []string{"audit@example.org"}) {
		t.Fatal(built.Message.Bcc)
	}
	built = mustBuild(t, emailWith(func(e *Email) { e.Bcc = []string{} }))
	if strings.Contains(jsonOf(t, built.Message), "bcc") {
		t.Fatal("bcc sent")
	}
}

func TestRefusesBase64ThatIsNotBase64Text(t *testing.T) {
	built := mustBuild(t, emailWith(func(e *Email) {
		e.Attachments = []Attachment{{Name: "a.pdf", Base64: base64.StdEncoding.EncodeToString([]byte("%PDF-1.4"))}}
	}))
	if built.Message.Attachments[0].Content != "JVBERi0xLjQ=" {
		t.Fatal(built.Message.Attachments[0].Content)
	}
	if got := refusal(t, emailWith(func(e *Email) { e.Attachments = []Attachment{{Name: "a.pdf", Base64: "\xff\xfe"}} })); got != "The file a.pdf is not valid base64." {
		t.Fatal(got)
	}
}

func TestTakesAnEmptyFile(t *testing.T) {
	built := mustBuild(t, emailWith(func(e *Email) { e.Attachments = []Attachment{{Name: "a.txt", Content: []byte{}}} }))
	if built.Message.Attachments[0].Content != "" {
		t.Fatal(built.Message.Attachments[0])
	}
}

func TestNamesAnImageAfterItsIDUnlessItHasAName(t *testing.T) {
	image := InlineImage{CID: "logo", Base64: "iVBORw==", ContentType: "image/png"}
	named := image
	named.Name = "logo.png"
	built := mustBuild(t, emailWith(func(e *Email) { e.Images = []InlineImage{image, named} }))
	if built.Message.Images[0].Name != "logo" || built.Message.Images[1].Name != "logo.png" {
		t.Fatal(built.Message.Images)
	}
	built = mustBuild(t, emailWith(func(e *Email) { e.Images = []InlineImage{{CID: "l", Content: []byte("x")}} }))
	if got := jsonOf(t, built.Message.Images); got != `[{"name":"l","cid":"l","content_type":"application/octet-stream","content":"eA=="}]` {
		t.Fatal(got)
	}
}

func TestTheReplyAddressReplacesAReplyToHeaderGivenByHand(t *testing.T) {
	built := mustBuild(t, emailWith(func(e *Email) {
		e.Headers = []Header{{"Reply-To", "old@example.org"}, {"X-A", "1"}}
		e.ReplyTo = &Address{Email: "new@example.org"}
	}))
	if !reflect.DeepEqual(built.Message.Headers, []Header{{"X-A", "1"}}) || built.Message.ReplyToEmail != "new@example.org" {
		t.Fatal(built.Message)
	}
}

func TestALaterHeaderWithTheSameNameReplacesTheValue(t *testing.T) {
	built := mustBuild(t, emailWith(func(e *Email) {
		e.Headers = []Header{{"X-A", "1"}, {"X-B", "2"}, {"X-A", "3"}}
	}))
	if !reflect.DeepEqual(built.Message.Headers, []Header{{"X-A", "3"}, {"X-B", "2"}}) {
		t.Fatal(built.Message.Headers)
	}
}

func TestSendsOneCcEntryPerAddressWithTheLastName(t *testing.T) {
	built := mustBuild(t, emailWith(func(e *Email) {
		e.Cc = []Address{{Email: "boss@example.org", Name: "The Boss"}, {Email: "team@example.org"}, {Email: "BOSS@example.org", Name: "Boss again"}}
		e.ReplyTo = &Address{Email: "help@example.org"}
	}))
	if !reflect.DeepEqual(built.Message.Cc, []Address{{"BOSS@example.org", "Boss again"}, {"team@example.org", ""}}) {
		t.Fatal(built.Message.Cc)
	}
	if built.Message.ReplyToEmail != "help@example.org" || strings.Contains(jsonOf(t, built.Message), "replyto_name") {
		t.Fatal(built.Message)
	}
}

func TestTakesAtMostFiftyPeopleInCc(t *testing.T) {
	var cc []Address
	for i := range MaxCc {
		cc = append(cc, Address{Email: "cc" + string(rune('a'+i/26)) + string(rune('a'+i%26)) + "@example.org"})
	}
	mustBuild(t, emailWith(func(e *Email) { e.Cc = append(append([]Address{}, cc...), cc[0]) }))
	if got := refusal(t, emailWith(func(e *Email) { e.Cc = append(append([]Address{}, cc...), Address{Email: "one-more@example.org"}) })); got != "An email may have at most 50 people in Cc." {
		t.Fatal(got)
	}
}

func TestToAndCcMakesARealCcWithOneRecipientOnly(t *testing.T) {
	boss := Address{Email: "boss@example.org", Name: "Boss"}
	ana, dan := Recipient{Email: "ana@example.org"}, Recipient{Email: "dan@example.org"}

	to, cc := ToAndCc([]Recipient{ana}, []Address{boss})
	if !reflect.DeepEqual(to, []Recipient{ana}) || !reflect.DeepEqual(cc, []Address{boss}) {
		t.Fatal(to, cc)
	}
	to, cc = ToAndCc([]Recipient{ana, dan}, []Address{{Email: "boss@example.org"}})
	if !reflect.DeepEqual(to, []Recipient{ana, dan, {Email: "boss@example.org"}}) || cc != nil {
		t.Fatal(to, cc)
	}
	to, cc = ToAndCc(nil, []Address{{Email: "boss@example.org"}})
	if !reflect.DeepEqual(to, []Recipient{{Email: "boss@example.org"}}) || cc != nil {
		t.Fatal(to, cc)
	}
	to, cc = ToAndCc([]Recipient{ana}, nil)
	if !reflect.DeepEqual(to, []Recipient{ana}) || cc != nil {
		t.Fatal(to, cc)
	}
}

func TestTrimsAnAddressAsTheOtherSDKsDo(t *testing.T) {
	// A file exported from a spreadsheet often starts with the byte order mark.
	built := mustBuild(t, emailWith(func(e *Email) { e.To = []Recipient{{Email: "\ufeff john@example.org\u00a0\r\n"}} }))
	if built.Recipients[0].Email != "john@example.org" {
		t.Fatal(built.Recipients[0].Email)
	}
}

func TestRefusesAnAddressWithWhiteSpaceAControlCharacterOrASecondAddress(t *testing.T) {
	for _, address := range []string{
		"john@exam ple.org", "john@example.org\nBcc: evil@example.org", "jo\rhn@example.org", "john\t@example.org",
		"john@example.org\x00", "jo\x07hn@example.org", "john@example.org\x1f", "john@example\x7f.org",
		"john@example.org\u0085", "jo hn@example.org", "John <john@example.org>", `"john"@example.org`,
		"john@@example.org", "john@example.org;ana@example.org", "", "   ", "@example.org", "john@.org", "john@example.",
	} {
		for _, change := range []func(*Email){
			func(e *Email) { e.From = Address{Email: address} },
			func(e *Email) { e.To = []Recipient{{Email: address}} },
			func(e *Email) { e.Bcc = []string{address} },
			func(e *Email) { e.ReplyTo = &Address{Email: address} },
			func(e *Email) { e.Cc = []Address{{Email: address}} },
		} {
			if got := refusal(t, emailWith(change)); got != noAddress && got != `The email has no sender: set "from".` {
				t.Fatalf("%q: %s", address, got)
			}
		}
	}
}

func TestDoesNotLetALineBreakAtTheEndThrough(t *testing.T) {
	for _, c := range []struct {
		change  func(*Email)
		message string
	}{
		{func(e *Email) { e.Headers = []Header{{"X-A\n", "a"}} }, "The header name is not valid."},
		{func(e *Email) { e.Headers = []Header{{"X-A", "a\n"}} }, "The header value must be a single line."},
		{func(e *Email) { e.Subject = "Hello\n" }, "The subject must be a single line."},
		{func(e *Email) { e.From = Address{Email: "a@example.org", Name: "A\n"} }, "The sender name must be a single line."},
		{func(e *Email) { e.To = []Recipient{{Email: "a@example.org", Name: "A\n"}} }, "The recipient name must be a single line."},
		{func(e *Email) { e.Images = []InlineImage{{CID: "logo\n", Content: []byte("x")}} }, "The content id of an image may hold letters, digits, dots, dashes and underscores only."},
		{func(e *Email) { e.Attachments = []Attachment{{Name: "a.txt\n", Content: []byte("x")}} }, "The file name must be a single line."},
		{func(e *Email) {
			e.Attachments = []Attachment{{Name: "a", Content: []byte("x"), ContentType: "text/x\n"}}
		}, "The content type must be a single line."},
		{func(e *Email) { e.Attachments = []Attachment{{Name: "a", Base64: "AAAA=\n=\n="}} }, "The file a is not valid base64."},
	} {
		if got := refusal(t, emailWith(c.change)); got != c.message {
			t.Fatal(got)
		}
	}
}

func TestRefusesALineBreakOrANullCharacterAnywhereInALine(t *testing.T) {
	for _, character := range []string{"\r", "\n", "\x00"} {
		value := "a" + character + "b"
		if got := refusal(t, emailWith(func(e *Email) { e.Subject = value })); got != "The subject must be a single line." {
			t.Fatal(got)
		}
		if got := refusal(t, emailWith(func(e *Email) { e.Headers = []Header{{"X-A", value}} })); got != "The header value must be a single line." {
			t.Fatal(got)
		}
		if got := refusal(t, emailWith(func(e *Email) { e.Headers = []Header{{"X" + character + "A", "a"}} })); got != "The header name is not valid." {
			t.Fatal(got)
		}
	}
}

func TestRefusesAHeaderNameThatIsNotAToken(t *testing.T) {
	for _, name := range []string{"", "X A", "X-Ä", "X\tA", "X:A", "(X)"} {
		if got := refusal(t, emailWith(func(e *Email) { e.Headers = []Header{{name, "a"}} })); got != "The header name is not valid." {
			t.Fatalf("%q: %s", name, got)
		}
	}
}

func TestDoesNotChangeTheEmailGiven(t *testing.T) {
	given := emailWith(func(e *Email) {
		e.From.Email = " shop@example.org "
		e.Headers = []Header{{"X-Order", "1042"}, {"X-Order", "7"}}
		e.ReplyTo = &Address{Email: " help@example.org "}
		e.Cc = []Address{{Email: "a@example.org"}, {Email: "A@example.org", Name: "A"}}
		e.Bcc = []string{" audit@example.org "}
		e.Attachments = []Attachment{{Name: "a.txt", Content: []byte("x")}}
		e.Images = []InlineImage{{CID: "logo", Content: []byte("x"), ContentType: "image/png"}}
	})
	before := emailWith(func(e *Email) {
		e.From.Email = " shop@example.org "
		e.Headers = []Header{{"X-Order", "1042"}, {"X-Order", "7"}}
		e.ReplyTo = &Address{Email: " help@example.org "}
		e.Cc = []Address{{Email: "a@example.org"}, {Email: "A@example.org", Name: "A"}}
		e.Bcc = []string{" audit@example.org "}
		e.Attachments = []Attachment{{Name: "a.txt", Content: []byte("x")}}
		e.Images = []InlineImage{{CID: "logo", Content: []byte("x"), ContentType: "image/png"}}
	})
	mustBuild(t, given)
	if !reflect.DeepEqual(given, before) {
		t.Fatal("the email was changed")
	}
}

func TestAnEmailWrittenWithItsTypeIsAccepted(t *testing.T) {
	typed := Email{
		From:        Address{Email: "shop@example.org", Name: "My Shop"},
		To:          []Recipient{{Email: "john@example.org"}, {Email: "ana@example.org", Params: map[string]any{"order": "7"}}},
		Subject:     "Hello",
		Text:        "Thank you",
		ReplyTo:     &Address{Email: "help@example.org"},
		Attachments: []Attachment{{Name: "a.txt", Content: []byte("x")}},
	}
	if mustBuild(t, typed).Operation != "transactional.messageSend" {
		t.Fatal()
	}
}

// -- sending a transactional email ------------------------------------------------------------

func TestPostsTheMessageWithTheListIDAndGivesOneResultPerRecipient(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[{"email":"john@example.org","status":"queued","send_id":"d28a6e4a-f0e7-11f1-b74a-f779be742060"},`+
		`{"email":"bad@example.org","status":"rejected","reason":"blacklisted"}]`)
	mailer := newMailer(t, c, 1000)

	results, err := mailer.Send(bg, emailWith(func(e *Email) { e.To = append(e.To, Recipient{Email: "bad@example.org"}) }))
	if err != nil {
		t.Fatal(err)
	}
	req := api.last()
	if req.Method != "POST" || !strings.HasSuffix(req.URL, "/transactional/messageSend") {
		t.Fatal(req)
	}
	if keys := requestKeys(t, req); !reflect.DeepEqual(keys, []string{"list_id", "message", "recipients", "params"}) {
		t.Fatal(keys)
	}
	want := `{"list_id":1000,"message":` + jsonOf(t, mustBuild(t, baseEmail()).Message) +
		`,"recipients":[{"email":"john@example.org","name":"John","params":{"order":"1042"}},{"email":"bad@example.org","name":""}],"params":null}`
	if string(req.Body) != want {
		t.Fatalf("\n got %s\nwant %s", req.Body, want)
	}
	if !reflect.DeepEqual(results, []SendResult{
		{Email: "john@example.org", Status: "queued", SendID: "d28a6e4a-f0e7-11f1-b74a-f779be742060"},
		{Email: "bad@example.org", Status: "rejected", Reason: "blacklisted"},
	}) {
		t.Fatal(results)
	}
}

func TestSendsTheAccountIDWhenTheMailerHasOneAndUsesTheTemplateOperation(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[]`)
	mailer := newMailer(t, c, "1000", WithSMTPAccount("acc1"))

	if _, err := mailer.Send(bg, Email{From: Address{Email: "shop@example.org"}, To: []Recipient{{Email: "john@example.org"}}, Subject: "Hello", Template: "welcome"}); err != nil {
		t.Fatal(err)
	}
	req := api.last()
	body := requestBody(t, req)
	if !strings.HasSuffix(req.URL, "/transactional/messageSendTemplate") || body["list_id"] != "1000" || body["account_id"] != "acc1" || body["params"] != nil {
		t.Fatal(req.URL, body)
	}
	if keys := requestKeys(t, req); !reflect.DeepEqual(keys, []string{"list_id", "message", "recipients", "params", "account_id"}) {
		t.Fatal(keys)
	}
}

func TestSendsTheSameBodyAsTheOtherSDKsForTheSameEmail(t *testing.T) {
	// The body below is what the Node.js SDK sends for this email, byte for byte.
	c, api := newTestClient(t)
	api.reply(200, `[]`)
	mailer := newMailer(t, c, "1000", WithSMTPAccount("acc1"))

	_, err := mailer.Send(bg, Email{
		From:           Address{Email: " shop@example.org "},
		To:             []Recipient{{Email: "a@example.org"}, {Email: "  c@example.org\n", Name: "Țărână 日本", Params: map[string]any{"n": 1}}},
		Subject:        `Șubiect cu "ghilimele" / tab` + "\taici <b>",
		HTML:           "<p>é</p>",
		Text:           "Thank you\r\nline two",
		TemplateEngine: "handlebars",
		Params:         map[string]any{"shop": "My Shop"},
		Headers:        []Header{{"X-Order", "1042"}, {"X-Num", "7"}},
		ReplyTo:        &Address{Email: " help@example.org ", Name: "Help"},
		Cc:             []Address{{Email: "boss@example.org"}},
		Bcc:            []string{"audit@example.org", "audit@example.org"},
		Attachments:    []Attachment{{Name: "a.txt", Content: []byte("héllo")}},
		Images:         []InlineImage{{CID: "logo", Content: []byte("\x89PNG"), ContentType: "image/png"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"list_id":"1000","message":{"from_name":"","from_email":"shop@example.org",` +
		`"subject":"Șubiect cu \"ghilimele\" / tab\taici <b>","html":"<p>é</p>",` +
		`"text":"Thank you\r\nline two","template_engine":"handlebars",` +
		`"cc":[{"email":"boss@example.org","name":""}],"bcc":["audit@example.org"],` +
		`"replyto_email":"help@example.org","replyto_name":"Help",` +
		`"headers":[{"name":"X-Order","value":"1042"},{"name":"X-Num","value":"7"}],` +
		`"images":[{"name":"logo","cid":"logo","content_type":"image/png","content":"iVBORw=="}],` +
		`"attachments":[{"name":"a.txt","content_type":"application/octet-stream",` +
		`"content":"aMOpbGxv"}]},"recipients":[{"email":"a@example.org","name":""},` +
		`{"email":"c@example.org","name":"Țărână 日本","params":{"n":1}}],` +
		`"params":{"shop":"My Shop"},"account_id":"acc1"}`
	if string(api.last().Body) != want {
		t.Fatalf("\n got %s\nwant %s", api.last().Body, want)
	}
}

func TestRefusesAnIncompleteEmailAndSendsNothing(t *testing.T) {
	c, api := newTestClient(t)
	_, err := newMailer(t, c, 1000).Send(bg, emailWith(func(e *Email) { e.Subject = "" }))
	if !isInvalidArgument(err) || api.count() != 0 {
		t.Fatal(err, api.count())
	}
}

func TestNeedsAList(t *testing.T) {
	c, _ := newTestClient(t)
	for _, missing := range []any{"", nil, true, 1.5} {
		_, err := NewTransactionalMailer(c, missing)
		var ie *InvalidArgumentError
		if !errors.As(err, &ie) || ie.Message != "The mailer needs the list that owns the SMTP account: list_id." {
			t.Fatalf("%v: %v", missing, err)
		}
	}
	if newMailer(t, c, 0).ListID() != 0 {
		t.Fatal()
	}
}

func TestNeedsAClient(t *testing.T) {
	if _, err := NewTransactionalMailer(nil, 1); !isInvalidArgument(err) {
		t.Fatal(err)
	}
}

func TestSaysWhatItSendsThroughAndNeverShowsTheKey(t *testing.T) {
	c, _ := newTestClient(t)
	mailer := newMailer(t, c, 1000, WithSMTPAccount("acc1"))
	plain := newMailer(t, c, "7")

	if mailer.ListID() != 1000 || mailer.AccountID() != "acc1" || plain.ListID() != "7" || plain.AccountID() != "" {
		t.Fatal(mailer, plain)
	}
	if mailer.String() != `TransactionalMailer(list_id=1000, account_id="acc1")` {
		t.Fatal(mailer.String())
	}
	if strings.Contains(mailer.String(), "0123456789abcdef") {
		t.Fatal("the key is shown")
	}
}

func TestGivesNoResultForAnAnswerThatIsNotAListOfResults(t *testing.T) {
	c, api := newTestClient(t)
	mailer := newMailer(t, c, 1000)
	api.reply(200, `{"status":"queued"}`).reply(200, `[{"email":"a@example.org","status":"queued"},"queued",null,5]`)

	if results, err := mailer.Send(bg, baseEmail()); err != nil || len(results) != 0 {
		t.Fatal(results, err)
	}
	results, err := mailer.Send(bg, baseEmail())
	if err != nil || !reflect.DeepEqual(results, []SendResult{{Email: "a@example.org", Status: "queued"}}) {
		t.Fatal(results, err)
	}
}

func TestHandsOverTheErrorOfTheAPIAndDoesNotSendAgain(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(400, `{"err":true,"code":17003,"message":"Could not find the SMTP account"}`)

	_, err := newMailer(t, c, 1000).Send(bg, baseEmail())
	var ae *APIError
	if !errors.As(err, &ae) || ae.Code != 17003 || ae.Operation != "transactional.messageSend" || api.count() != 1 {
		t.Fatal(err, api.count())
	}
}

// -- sending a MIME message -------------------------------------------------------------------

func TestSendsAMIMEMessageToPlainAddresses(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[{"email":"john@example.org","status":"queued","send_id":"x"}]`)
	mailer := newMailer(t, c, 1000, WithSMTPAccount("acc1"))

	results, err := mailer.SendRaw(bg, []byte("From: a@example.org\r\n\r\nHello"), " john@example.org ", "ana@example.org")
	if err != nil || len(results) != 1 {
		t.Fatal(results, err)
	}
	req := api.last()
	if !strings.HasSuffix(req.URL, "/transactional/messageSendRaw") {
		t.Fatal(req.URL)
	}
	if string(req.Body) != `{"list_id":1000,"mime_message":"From: a@example.org\r\n\r\nHello","recipients":["john@example.org","ana@example.org"],"account_id":"acc1"}` {
		t.Fatal(string(req.Body))
	}
}

func TestSendsAMIMEMessageToOneAddressGivenAlone(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[]`)
	if _, err := newMailer(t, c, 1000).SendRaw(bg, []byte("From: a@example.org\r\n\r\nHello"), "john@example.org"); err != nil {
		t.Fatal(err)
	}
	if got := requestBody(t, api.last())["recipients"]; !reflect.DeepEqual(got, []any{"john@example.org"}) {
		t.Fatal(got)
	}
}

func TestRefusesAMIMEMessageWithoutAUsableRecipientBeforeAnyCall(t *testing.T) {
	c, api := newTestClient(t)
	mailer := newMailer(t, c, 1000)

	_, none := mailer.SendRaw(bg, []byte("x"))
	_, blank := mailer.SendRaw(bg, []byte("x"), "a@example.org", " ")
	var ie *InvalidArgumentError
	if !errors.As(none, &ie) || ie.Message != "The message has no recipient: set its To, Cc or Bcc header, or pass recipients." {
		t.Fatal(none)
	}
	if !errors.As(blank, &ie) || ie.Message != "A recipient of the message has no email address." {
		t.Fatal(blank)
	}
	if api.count() != 0 {
		t.Fatal(api.count())
	}
}

func TestRefusesAMIMEMessageThatIsNotText(t *testing.T) {
	c, api := newTestClient(t)
	_, err := newMailer(t, c, 1000).SendRaw(bg, []byte("From: a@example.org\r\n\r\n\xff\xfe"), "a@example.org")
	if !isInvalidArgument(err) || api.count() != 0 {
		t.Fatal(err)
	}
}

const rawWithBcc = "From: shop@example.org\r\n" +
	"To: John <john@example.org>,\r\n ana@example.org\r\n" +
	"Cc: Bob <bob@example.org>\r\n" +
	"Bcc: =?utf-8?q?Hidden_=C3=9Cn=C3=AF?= <audit@example.org>,\r\n\tboss@example.org\r\n" +
	"Resent-Bcc: old@example.org\r\n" +
	"Subject: Hello\r\n" +
	"\r\n" +
	"Bcc: this line is the body\r\n"

func TestSendsAMIMEMessageToTheAddressesInItsHeaders(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[]`)
	if _, err := newMailer(t, c, 1000).SendRaw(bg, []byte(rawWithBcc)); err != nil {
		t.Fatal(err)
	}
	// Plain addresses: with the {"email", "name"} form NewsMAN delivers nothing.
	body := requestBody(t, api.last())
	if !reflect.DeepEqual(body["recipients"], []any{"john@example.org", "ana@example.org", "bob@example.org", "audit@example.org", "boss@example.org"}) {
		t.Fatal(body["recipients"])
	}
}

func TestLeavesTheHiddenRecipientsOutOfTheTextAndStillSendsToThem(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[]`)
	if _, err := newMailer(t, c, 1000).SendRaw(bg, []byte(rawWithBcc)); err != nil {
		t.Fatal(err)
	}
	mime := requestBody(t, api.last())["mime_message"]
	want := "From: shop@example.org\r\n" +
		"To: John <john@example.org>,\r\n ana@example.org\r\n" +
		"Cc: Bob <bob@example.org>\r\n" +
		"Subject: Hello\r\n" +
		"\r\n" +
		"Bcc: this line is the body\r\n"
	if mime != want {
		t.Fatalf("%q", mime)
	}
}

func TestSendsToTheRecipientsGivenInPlaceOfThoseOfTheMessage(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[]`)
	if _, err := newMailer(t, c, 1000).SendRaw(bg, []byte(rawWithBcc), " only@example.org ", "other@example.org"); err != nil {
		t.Fatal(err)
	}
	body := requestBody(t, api.last())
	if !reflect.DeepEqual(body["recipients"], []any{"only@example.org", "other@example.org"}) {
		t.Fatal(body["recipients"])
	}
	// The headers stay as they were written, except the hidden recipients.
	mime := body["mime_message"].(string)
	if !strings.Contains(mime, "Cc: Bob <bob@example.org>\r\n") || strings.Contains(mime, "audit@example.org") {
		t.Fatalf("%q", mime)
	}
}

func TestNamesEachRecipientOfAMIMEMessageOnce(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[]`)
	raw := "From: shop@example.org\nTo: John <john@example.org>, ana@example.org\nCc: john@example.org\n" +
		"bcc: ana@example.org, audit@example.org\n\nThank you.\n"
	if _, err := newMailer(t, c, 1000).SendRaw(bg, []byte(raw)); err != nil {
		t.Fatal(err)
	}
	body := requestBody(t, api.last())
	if !reflect.DeepEqual(body["recipients"], []any{"john@example.org", "ana@example.org", "audit@example.org"}) {
		t.Fatal(body["recipients"])
	}
	if body["mime_message"] != "From: shop@example.org\nTo: John <john@example.org>, ana@example.org\nCc: john@example.org\n\nThank you.\n" {
		t.Fatalf("%q", body["mime_message"])
	}
}

func TestRefusesAMIMEMessageWithoutAnyRecipient(t *testing.T) {
	c, api := newTestClient(t)
	mailer := newMailer(t, c, 1000)
	want := "The message has no recipient: set its To, Cc or Bcc header, or pass recipients."
	for _, raw := range []string{
		"From: shop@example.org\r\nSubject: Hello\r\n\r\nThank you.",
		"To: undisclosed-recipients:;\r\n\r\nThank you.",
	} {
		_, err := mailer.SendRaw(bg, []byte(raw))
		var ie *InvalidArgumentError
		if !errors.As(err, &ie) || ie.Message != want {
			t.Fatalf("%q: %v", raw, err)
		}
	}
	_, err := mailer.SendRaw(bg, []byte("To: not an address\r\n\r\nHi"))
	if !isInvalidArgument(err) || !strings.HasPrefix(err.Error(), "newsman: The To header of the message cannot be read: ") {
		t.Fatal(err)
	}
	if api.count() != 0 {
		t.Fatal(api.count())
	}
}

func TestDoesNotChangeTheMIMEMessageGiven(t *testing.T) {
	c, api := newTestClient(t)
	api.reply(200, `[]`)
	given := []byte(rawWithBcc)
	if _, err := newMailer(t, c, 1000).SendRaw(bg, given); err != nil {
		t.Fatal(err)
	}
	if string(given) != rawWithBcc {
		t.Fatal("the message was changed")
	}
}

// -- an attachment from a file ----------------------------------------------------------------

func TestReadsTheFileAndNamesItAfterTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "invoice.pdf")
	if err := os.WriteFile(path, []byte("%PDF-1.4"), 0o600); err != nil {
		t.Fatal(err)
	}
	attachment, err := AttachmentFromFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(attachment, Attachment{Name: "invoice.pdf", Content: []byte("%PDF-1.4"), ContentType: "application/octet-stream"}) {
		t.Fatal(attachment)
	}
	attachment.ContentType = "application/pdf"
	built := mustBuild(t, emailWith(func(e *Email) { e.Attachments = []Attachment{attachment} }))
	if got := jsonOf(t, built.Message.Attachments); got != `[{"name":"invoice.pdf","content_type":"application/pdf","content":"JVBERi0xLjQ="}]` {
		t.Fatal(got)
	}
	empty := filepath.Join(t.TempDir(), "empty.txt")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if a, err := AttachmentFromFile(empty); err != nil || a.Content == nil {
		t.Fatal("an empty file has no content", err)
	}
}

func TestRefusesAFileThatCannotBeRead(t *testing.T) {
	_, err := AttachmentFromFile("/nonexistent/x.pdf")
	var ie *InvalidArgumentError
	if !errors.As(err, &ie) || ie.Message != "The file /nonexistent/x.pdf cannot be read." {
		t.Fatal(err)
	}
	for _, path := range []string{t.TempDir(), "a\x00b", ""} {
		if _, err := AttachmentFromFile(path); !isInvalidArgument(err) {
			t.Fatalf("%q: %v", path, err)
		}
	}
}
