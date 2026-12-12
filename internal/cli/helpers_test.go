package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Newsman/newsman-sdk-go"
	"github.com/Newsman/newsman-sdk-go/newsmantest"
)

// What the tests of the command line tool share.

const testToken = "12345-abcdef0123456789abcdef0123456789"

// tokenEnv is the environment of most tests: a token and nothing else.
func tokenEnv() map[string]string { return map[string]string{"NEWSMAN_API_TOKEN": testToken} }

type cliRun struct {
	code int
	out  string
	err  string
	api  *newsmantest.MockAPI
}

type runSetup struct {
	env         map[string]string
	api         *newsmantest.MockAPI
	stdin       string
	interactive bool
	secret      *string
	clock       func() time.Time
	home        string
}

type runOption func(*runSetup)

// withEnv is the environment of the run in place of a token and nothing else.
func withEnv(env map[string]string) runOption { return func(s *runSetup) { s.env = env } }

func withAPI(api *newsmantest.MockAPI) runOption { return func(s *runSetup) { s.api = api } }

// withStdin is what is typed or piped to the tool.
func withStdin(text string) runOption { return func(s *runSetup) { s.stdin = text } }

// interactive: a person is at the keyboard.
func interactive() runOption { return func(s *runSetup) { s.interactive = true } }

// withSecret is what the person types where the terminal hides the typing.
func withSecret(secret string) runOption { return func(s *runSetup) { s.secret = &secret } }

func withClock(clock func() time.Time) runOption { return func(s *runSetup) { s.clock = clock } }

func withHome(home string) runOption { return func(s *runSetup) { s.home = home } }

// keyboard is what a person types, with a line the terminal hides while it is typed.
type keyboard struct {
	Source
	secret string
}

func (k *keyboard) ReadSecret() (string, error) { return k.secret, nil }

// runCLI runs the tool on a mock of the API, with everything it prints collected. Nothing waits
// for real and nothing leaves the machine.
func runCLI(t *testing.T, argv []string, opts ...runOption) cliRun {
	t.Helper()
	s := runSetup{env: tokenEnv()}
	for _, o := range opts {
		o(&s)
	}
	if s.api == nil {
		s.api = newsmantest.New()
	}
	var out, errOut bytes.Buffer
	stdin := TextSource(s.stdin, s.interactive)
	if s.secret != nil {
		stdin = &keyboard{Source: stdin, secret: *s.secret}
	}
	app := &App{
		Env:    s.env,
		Stdout: &out,
		Stderr: &errOut,
		Stdin:  stdin,
		NewClient: func(token string, opts ...newsman.Option) (*newsman.Client, error) {
			return newsman.New(token, append(opts, newsman.WithTransport(s.api),
				newsman.WithSleep(func(ctx context.Context, _ time.Duration) error { return ctx.Err() }))...)
		},
		Clock: s.clock,
		Sleep: func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
		Home:  s.home,
	}
	code := app.Run(context.Background(), argv)
	return cliRun{code: code, out: out.String(), err: errOut.String(), api: s.api}
}

// decoded is the JSON a run printed; it fails the test when it is not JSON.
func decoded(t *testing.T, text string) any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, text)
	}
	if _, err := dec.Token(); err != io.EOF {
		t.Fatalf("more than one JSON value:\n%s", text)
	}
	return v
}

// canonical is a value as JSON with sorted keys, for comparing values whatever their Go types.
func canonical(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("cannot encode %#v: %v", v, err)
	}
	var back any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&back); err != nil {
		t.Fatal(err)
	}
	data, _ = json.Marshal(back)
	return string(data)
}

// sameJSON fails the test when two values are not the same JSON.
func sameJSON(t *testing.T, got, want any) {
	t.Helper()
	if g, w := canonical(t, got), canonical(t, want); g != w {
		t.Fatalf("got  %s\nwant %s", g, w)
	}
}

// field is a value of a decoded JSON object, by a path of keys and list positions.
func field(t *testing.T, v any, path ...any) any {
	t.Helper()
	for _, step := range path {
		switch key := step.(type) {
		case string:
			m, ok := v.(map[string]any)
			if !ok {
				t.Fatalf("not an object at %v: %#v", key, v)
			}
			v = m[key]
		case int:
			l, ok := v.([]any)
			if !ok || key >= len(l) {
				t.Fatalf("no item %d in %#v", key, v)
			}
			v = l[key]
		}
	}
	return v
}

// last is the last request the mock received; it fails the test when nothing was sent.
func last(t *testing.T, api *newsmantest.MockAPI) newsmantest.RecordedRequest {
	t.Helper()
	r, ok := api.LastRequest()
	if !ok {
		t.Fatal("No request was sent.")
	}
	return r
}

func contains(t *testing.T, text, part string) {
	t.Helper()
	if !strings.Contains(text, part) {
		t.Fatalf("%q is not in:\n%s", part, text)
	}
}

func notContains(t *testing.T, text, part string) {
	t.Helper()
	if strings.Contains(text, part) {
		t.Fatalf("%q should not be in:\n%s", part, text)
	}
}

func equal[T comparable](t *testing.T, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("got  %#v\nwant %#v", got, want)
	}
}

func nothingSent(t *testing.T, api *newsmantest.MockAPI) {
	t.Helper()
	if n := len(api.Requests()); n != 0 {
		t.Fatalf("%d request(s) were sent", n)
	}
}

type jsonNumber = json.Number

func itoa(n int) string { return strconv.Itoa(n) }
