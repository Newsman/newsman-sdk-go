package newsman_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"slices"
	"strings"
	"time"

	newsman "github.com/Newsman/newsman-sdk-go"
	"github.com/Newsman/newsman-sdk-go/newsmantest"
)

// The examples answer from newsmantest.MockAPI: they run without the network. In a program,
// make the client with newsman.New and the token of the account.

func Example() {
	ctx := context.Background()
	api := newsmantest.New()
	api.Reply([]map[string]any{{"list_id": "12345", "list_name": "Main", "list_type": "newsletter"}})
	client := api.Client() // in a program: newsman.New(os.Getenv("NEWSMAN_API_TOKEN"))

	lists, err := client.List.All(ctx)
	if err != nil {
		log.Fatal(err)
	}
	for _, item := range lists.List() {
		list := item.(map[string]any)
		fmt.Println(list["list_id"], list["list_name"], list["list_type"])
	}
	// Output: 12345 Main newsletter
}

func ExampleNew() {
	client, err := newsman.New("12345-0123456789abcdef", newsman.WithTimeout(10*time.Second))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(client.UserID())
	fmt.Println(client) // the API key is never printed
	// Output:
	// 12345
	// newsman.Client{token: 12345-***, endpoint: https://api.newsman.app/v2/}
}

func ExampleSubscriberAPI_SaveSubscribe() {
	ctx := context.Background()
	api := newsmantest.New()
	api.Reply("98765")
	client := api.Client()

	id, err := client.Subscriber.SaveSubscribe(ctx, newsman.SubscriberSaveSubscribeParams{
		ListID:    12345,
		Email:     "ana@example.org",
		Firstname: newsman.Value("Ana"),
		IP:        "203.0.113.7",
		// Lastname and Props are left unset: NewsMAN wants them, so they are sent as null.
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("subscriber", id.String())

	sent, _ := api.LastRequest()
	fmt.Println(sent.Method, sent.Operation)
	fmt.Println(string(sent.Body))
	// Output:
	// subscriber 98765
	// POST subscriber.saveSubscribe
	// {"list_id":12345,"email":"ana@example.org","firstname":"Ana","lastname":null,"ip":"203.0.113.7","props":null}
}

func ExampleClient_Call() {
	ctx := context.Background()
	api := newsmantest.New()
	api.Reply(3)
	client := api.Client()

	count, err := client.Call(ctx, "list.count", newsman.Params{"list_id": 12345})
	if err != nil {
		log.Fatal(err)
	}
	n, _ := count.Int()
	fmt.Println(n)

	sent, _ := api.LastRequest()
	fmt.Println(sent.URL)
	// Output:
	// 3
	// https://api.newsman.app/v2/list/count?list_id=12345
}

func ExampleClient_Paginate() {
	ctx := context.Background()
	api := newsmantest.New()
	api.Reply([]map[string]any{{"email": "a@example.org"}, {"email": "b@example.org"}}) // a full page
	api.Reply([]map[string]any{{"email": "c@example.org"}})                             // a shorter one: the last
	client := api.Client()

	for row, err := range client.Paginate(ctx, "subscriber.search", newsman.Params{
		"list_id": 12345, "keywords": "", "status": "subscribed",
	}, newsman.PageSize(2)) {
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(row.Map()["email"])
	}
	fmt.Println(len(api.Requests()), "calls")
	// Output:
	// a@example.org
	// b@example.org
	// c@example.org
	// 2 calls
}

func ExampleResult_Decode() {
	result := newsman.NewResult([]byte(`[{"list_id": "12345", "list_name": "Main", "list_type": "newsletter"}]`))

	var lists []struct {
		ID   string `json:"list_id"`
		Name string `json:"list_name"`
		Type string `json:"list_type"`
	}
	if err := result.Decode(&lists); err != nil {
		log.Fatal(err)
	}
	fmt.Println(lists[0].ID, lists[0].Name)
	// Output: 12345 Main
}

func ExampleAPIError() {
	ctx := context.Background()
	api := newsmantest.New()
	api.ReplyError(121, "No such subscriber")
	client := api.Client()

	_, err := client.Subscriber.GetByEmail(ctx, newsman.SubscriberGetByEmailParams{
		ListID: 12345, Email: "nobody@example.org",
	})
	var apiErr *newsman.APIError
	switch {
	case errors.Is(err, newsman.ErrRateLimit):
		fmt.Println("too many calls: try again in a minute")
	case errors.As(err, &apiErr) && apiErr.Code == 121:
		fmt.Println("not on the list:", apiErr.Message)
	case err != nil:
		log.Fatal(err)
	}
	// Output: not on the list: No such subscriber
}

func ExampleNull() {
	ctx := context.Background()
	api := newsmantest.New()
	api.Reply(true)
	client := api.Client()

	_, err := client.Subscriber.Update(ctx, newsman.SubscriberUpdateParams{
		SubscriberID: 98765,
		Email:        newsman.Value("ana@example.org"),
		Firstname:    newsman.Value("Ana"),
		Lastname:     newsman.Null[string](), // sent as null: the last name is cleared
	})
	if err != nil {
		log.Fatal(err)
	}
	sent, _ := api.LastRequest()
	fmt.Println(string(sent.Body))
	// Output: {"subscriber_id":98765,"email":"ana@example.org","firstname":"Ana","lastname":null}
}

func ExampleValue() {
	ctx := context.Background()
	api := newsmantest.New()
	api.Reply([]any{})
	client := api.Client()

	_, err := client.Newsletter.All(ctx, newsman.NewsletterAllParams{
		ListID: 12345,
		Status: newsman.Any(5), // an Opt[any]: newsman.Any(v) is newsman.Value(v) for it
		Limit:  newsman.Any(10),
		// StartDate, StopDate, Start and Days are left unset: not sent.
	})
	if err != nil {
		log.Fatal(err)
	}
	sent, _ := api.LastRequest()
	fmt.Println(sent.URL)
	// Output: https://api.newsman.app/v2/newsletter/all?list_id=12345&status=5&limit=10
}

func ExampleEmail_Build() {
	email := newsman.Email{
		From:    newsman.Address{Email: "shop@example.org", Name: "My Shop"},
		To:      []newsman.Recipient{{Email: "john@example.org", Name: "John", Params: map[string]any{"order": "1042"}}},
		Subject: "Your order {{order}}",
		HTML:    "<p>Thank you for order {{order}}.</p>",
	}
	built, err := email.Build() // checks the email as Send does, and sends nothing
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(built.Operation)
	fmt.Println(built.Message.Subject)
	fmt.Println(built.Recipients[0].Email, built.Recipients[0].Params["order"])
	// Output:
	// transactional.messageSend
	// Your order {{order}}
	// john@example.org 1042
}

func ExampleTransactionalMailer_Send() {
	ctx := context.Background()
	api := newsmantest.New()
	api.Reply([]map[string]any{{"email": "john@example.org", "status": "queued", "send_id": "d28a6e4a-f0e7-11f1-b74a-f779be742060"}})
	client := api.Client()

	mailer, err := newsman.NewTransactionalMailer(client, 12345)
	if err != nil {
		log.Fatal(err)
	}
	results, err := mailer.Send(ctx, newsman.Email{
		From:    newsman.Address{Email: "shop@example.org", Name: "My Shop"},
		To:      []newsman.Recipient{{Email: "john@example.org"}},
		Subject: "Your order",
		HTML:    "<p>Thank you for your order.</p>",
	})
	if err != nil {
		log.Fatal(err)
	}
	for _, result := range results {
		fmt.Println(result.Email, result.Status, result.SendID)
	}
	// Output: john@example.org queued d28a6e4a-f0e7-11f1-b74a-f779be742060
}

func ExampleCreateOrder() {
	order, err := newsman.CreateOrder(newsman.OrderData{
		OrderNo:  1042,
		Email:    "john@example.org",
		Products: []newsman.OrderProduct{{ID: "S-003", Quantity: 3, Price: json.Number("24.99")}},
		Total:    json.Number("74.97"),
		Currency: "EUR",
	})
	if err != nil {
		log.Fatal(err)
	}
	text, _ := json.Marshal(order)
	fmt.Println(string(text))
	// Output: {"order_no":1042,"email":"john@example.org","firstname":"","lastname":"","phone":"","shipping":0,"fees":0,"total":"74.97","currency":"EUR","products":[{"id":"S-003","quantity":3,"price":"24.99","variation_code":""}]}
}

func ExampleOrderSync_SaveOrders() {
	ctx := context.Background()
	api := newsmantest.New()
	api.Reply(map[string]any{"1042": map[string]any{"saved": true, "errors": []string{}}})
	client := api.Client()

	order, err := newsman.CreateOrder(newsman.OrderData{
		OrderNo:  1042,
		Email:    "john@example.org",
		Products: []newsman.OrderProduct{{ID: "S-003", Quantity: 3, Price: json.Number("24.99")}},
		Total:    json.Number("74.97"),
		Currency: "EUR",
	})
	if err != nil {
		log.Fatal(err)
	}
	sync, err := newsman.NewOrderSync(client)
	if err != nil {
		log.Fatal(err)
	}
	results, err := sync.SaveOrders(ctx, 12345, slices.Values([]newsman.Order{order}))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(results["1042"].Saved)
	// Output: true
}

func ExampleSubscriberImporter() {
	ctx := context.Background()
	api := newsmantest.New()
	api.Reply("imp-1")                                                 // the answer of import.jsonl
	api.Reply(map[string]any{"status": "finished", "total_rows": "2"}) // the answer of import.status
	client := api.Client()

	importer, err := newsman.NewSubscriberImporter(client)
	if err != nil {
		log.Fatal(err)
	}
	ids, err := importer.Import(ctx, 12345, []map[string]any{
		{"email": "ana@example.org", "firstname": "Ana", "city": "Cluj"}, // city: a property
		{"email": "ion@example.org"},
	})
	if err != nil {
		log.Fatal(err)
	}
	statuses, err := importer.Wait(ctx, ids)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(ids, statuses["imp-1"].Status, statuses["imp-1"].TotalRows, newsman.ImportsFinished(statuses))
	// Output: [imp-1] finished 2 true
}

// csvLink answers a download link with a small CSV file, in place of the network.
type csvLink string

func (c csvLink) Open(ctx context.Context, url string, timeout time.Duration) (int, io.ReadCloser, error) {
	return 200, io.NopCloser(strings.NewReader(string(c))), nil
}

func ExampleReadCSVRows() {
	ctx := context.Background()
	api := newsmantest.New()
	api.Reply("https://download.newsman.dev/export/abc.csv")
	client := api.Client()

	link, err := client.Download.Subscribed(ctx, newsman.DownloadSubscribedParams{ListID: 12345})
	if err != nil {
		log.Fatal(err)
	}
	file := csvLink("email,firstname\nana@example.org,Ana\nion@example.org,Ion\n")
	for row, err := range newsman.ReadCSVRows(ctx, link.String(), newsman.WithDownloadTransport(file)) {
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(row["email"], row["firstname"])
	}
	// Output:
	// ana@example.org Ana
	// ion@example.org Ion
}

func ExampleClient_With() {
	client, err := newsman.New(os.Getenv("NEWSMAN_API_TOKEN"))
	if err != nil {
		return // no token in this environment
	}
	// A copy for a part of the program that must not wait long; client is not changed.
	quick, err := client.With(newsman.WithTimeout(5*time.Second), newsman.WithMaxRetries(0))
	if err != nil {
		log.Fatal(err)
	}
	_, _ = quick.List.All(context.Background())
}

func ExampleNewMemoryRateLimiter() {
	// This process may use 80% of every limit, and waits at most two minutes before a call.
	limiter, err := newsman.NewMemoryRateLimiter(0.8, 2*time.Minute)
	if err != nil {
		log.Fatal(err)
	}
	client, err := newsman.New("12345-0123456789abcdef", newsman.WithRateLimiter(limiter))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(client.UserID())
	// Output: 12345
}
