package newsmantest_test

import (
	"context"
	"errors"
	"fmt"
	"log"

	newsman "github.com/Newsman/newsman-sdk-go"
	"github.com/Newsman/newsman-sdk-go/newsmantest"
)

// signUp is code of your own: it takes the client, so a test can give it one on the mock.
func signUp(ctx context.Context, client *newsman.Client, email string) (string, error) {
	id, err := client.Subscriber.SaveSubscribe(ctx, newsman.SubscriberSaveSubscribeParams{
		ListID: 12345, Email: email, IP: "0.0.0.0",
	})
	return id.String(), err
}

func Example() {
	ctx := context.Background()
	api := newsmantest.New()
	client := api.Client() // a real client, on the mock: nothing leaves the machine

	api.Reply("98765") // what the next call returns
	id, err := signUp(ctx, client, "john@example.org")
	if err != nil {
		log.Fatal(err)
	}
	sent, _ := api.LastRequest()
	fmt.Println(id, sent.Method, sent.Operation, sent.Params["email"], api.Queued())
	// Output: 98765 POST subscriber.saveSubscribe john@example.org 0
}

func ExampleMockAPI_ReplyError() {
	ctx := context.Background()
	api := newsmantest.New()
	client := api.Client(newsman.WithMaxRetries(0))

	api.ReplyError(15, "Too many requests")
	_, err := client.List.All(ctx)
	fmt.Println(errors.Is(err, newsman.ErrRateLimit))

	api.Fail()
	_, err = client.List.All(ctx)
	var transportErr *newsman.TransportError
	fmt.Println(errors.As(err, &transportErr))
	// Output:
	// true
	// true
}

func ExampleMockAPI_Always() {
	ctx := context.Background()
	api := newsmantest.New()
	api.Always(func(request newsmantest.RecordedRequest) any {
		if request.Operation == "list.count" {
			return 42
		}
		return []any{}
	})
	client := api.Client()

	count, _ := client.List.Count(ctx, newsman.ListCountParams{ListID: 12345})
	lists, _ := client.List.All(ctx)
	fmt.Println(count.String(), len(lists.List()))
	// Output: 42 0
}
