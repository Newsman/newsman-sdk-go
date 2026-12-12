package oauth_test

import (
	"errors"
	"fmt"
	"log"

	"github.com/Newsman/newsman-sdk-go/oauth"
)

func ExampleClient_AuthorizationURL() {
	client, err := oauth.New("my-app", "https://my-app.example.org/newsman/callback",
		oauth.WithClientSecret("the client secret")) // in a program: os.Getenv("NEWSMAN_OAUTH_SECRET")
	if err != nil {
		log.Fatal(err)
	}
	state := "7c1e" // in a program: oauth.GenerateState(), kept in the session
	authorize, err := client.AuthorizationURL(state, nil)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(authorize)
	// Output: https://newsman.app/admin/oauth/authorize?response_type=code&client_id=my-app&scope=api&redirect_uri=https%3A%2F%2Fmy-app.example.org%2Fnewsman%2Fcallback&state=7c1e
}

func ExampleClient_CodeFromCallback() {
	client, err := oauth.New("my-app", "https://my-app.example.org/newsman/callback")
	if err != nil {
		log.Fatal(err)
	}

	code, err := client.CodeFromCallback("https://my-app.example.org/newsman/callback?code=4f9a&state=7c1e", "7c1e")
	fmt.Println(code, err)

	_, err = client.CodeFromCallback("https://my-app.example.org/newsman/callback?error=access_denied"+
		"&error_description=end-user+denied+authorization&state=7c1e", "7c1e")
	var oauthErr *oauth.Error
	if errors.As(err, &oauthErr) && oauthErr.IsDeclinedByUser() {
		fmt.Println("the customer declined")
	}
	// Output:
	// 4f9a <nil>
	// the customer declined
}
