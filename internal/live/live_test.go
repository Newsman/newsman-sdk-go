//go:build live

// Package live runs the SDK against the real API. It needs .env.local at the repository root
// (untracked): go test -tags live ./internal/live/
// Reads only on the account; writes only on the test list, with ...@newsman.dev addresses.
package live

import (
	"bufio"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	newsman "github.com/Newsman/newsman-sdk-go"
)

func env(t *testing.T) map[string]string {
	t.Helper()
	f, err := os.Open("../../.env.local")
	if err != nil {
		t.Skip("no .env.local")
	}
	defer f.Close()
	out := map[string]string{}
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, _ := strings.Cut(line, "=")
		out[k] = strings.Trim(v, `"'`)
	}
	return out
}

func client(t *testing.T) (*newsman.Client, map[string]string) {
	t.Helper()
	e := env(t)
	c, err := newsman.New(e["NEWSMAN_API_TOKEN"], newsman.WithUserAgentSuffix("newsman-sdk-go-live-tests"))
	if err != nil {
		t.Fatal(err)
	}
	return c, e
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	return c
}

func TestListAllReadsTheLists(t *testing.T) {
	c, e := client(t)
	lists, err := c.List.All(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, l := range lists.List() {
		if m, ok := l.(map[string]any); ok && m["list_id"] != nil && strings.TrimSpace(toString(m["list_id"])) == e["NEWSMAN_TEST_LIST_ID"] {
			found = true
		}
	}
	if !found {
		t.Fatalf("the test list is not among the %d lists", len(lists.List()))
	}
}

func TestAnUnknownSubscriberIsAnAPIError(t *testing.T) {
	c, e := client(t)
	_, err := c.Subscriber.GetByEmail(ctx(t), newsman.SubscriberGetByEmailParams{ListID: e["NEWSMAN_TEST_LIST_ID"], Email: "nobody-sdk-go@newsman.dev"})
	var ae *newsman.APIError
	if err == nil || !asAPIError(err, &ae) {
		t.Fatalf("want an *APIError, got %v", err)
	}
	t.Logf("code %d: %s", ae.Code, ae.Message)
}
