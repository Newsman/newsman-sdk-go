package webhook_test

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"

	"github.com/Newsman/newsman-sdk-go/webhook"
)

func ExampleParse() {
	events, err := webhook.Parse([]byte(`[
		{"type": "unsub", "data": {"email": "mary@example.org"}},
		{"type": "subscribe", "data": {"email": "john@example.org"}}
	]`))
	if err != nil {
		log.Fatal(err)
	}
	for _, event := range events {
		fmt.Println(event.Type(), event.Email(), event.ShouldStopSending())
	}
	// Output:
	// unsub mary@example.org true
	// subscribe john@example.org false
}

func ExampleHandler() {
	handler := &webhook.Handler{
		Secret: "a-long-random-secret", // in a program: os.Getenv("NEWSMAN_WEBHOOK_SECRET")
		Handle: func(ctx context.Context, event webhook.Event) error {
			if event.ShouldStopSending() {
				fmt.Println("stop writing to", event.Email())
			}
			return nil
		},
	}
	// In a program: http.Handle("/newsman/webhook", handler)

	// What NewsMAN posts: a form with the field newsman_events.
	form := url.Values{webhook.Field: {`[{"type": "unsub", "data": {"email": "mary@example.org"}}]`}}
	request := httptest.NewRequest(http.MethodPost, "/newsman/webhook?secret=a-long-random-secret",
		strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	answer := httptest.NewRecorder()
	handler.ServeHTTP(answer, request)
	fmt.Println(answer.Code)
	// Output:
	// stop writing to mary@example.org
	// 200
}

func ExampleIsSecretValid() {
	fmt.Println(webhook.IsSecretValid("a-long-random-secret", "a-long-random-secret"))
	fmt.Println(webhook.IsSecretValid("a-long-random-secret", "guess"))
	// Output:
	// true
	// false
}
