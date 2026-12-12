// Package newsman is the Go SDK of the NewsMAN API V2: email, SMS and marketing automation.
//
//	client, err := newsman.New(os.Getenv("NEWSMAN_API_TOKEN")) // "<user id>-<api key>"
//	if err != nil {
//		log.Fatal(err)
//	}
//	lists, err := client.List.All(ctx)
//
//	id, err := client.Subscriber.SaveSubscribe(ctx, newsman.SubscriberSaveSubscribeParams{
//		ListID:    12345,
//		Email:     "ana@example.org",
//		Firstname: newsman.Value("Ana"),
//		IP:        "203.0.113.7",
//	})
//
// Every API namespace is a field of the client with one method per operation; Call, CallCSV and
// Paginate take the API's own names ("subscriber.saveSubscribe"). Errors are *APIError (NewsMAN
// refused the call), *TransportError (no answer), *InvalidResponseError and
// *InvalidArgumentError; errors.Is works with ErrRateLimit and the other sentinels.
package newsman

//go:generate go run ./internal/generate
