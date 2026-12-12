// Package cli is the "newsman" command line tool: cmd/newsman runs Main. The same commands,
// options, output, exit codes and profile file as the PHP, Node.js, Python and Ruby tools.
//
// A program that wants to run the tool itself (a test, a framework console) uses App:
//
//	app := &cli.App{Env: map[string]string{"NEWSMAN_API_TOKEN": token}, Stdout: &out}
//	code := app.Run(ctx, []string{"lists", "--json"})
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Newsman/newsman-sdk-go"
)

// TokenSource is the variable of the environment where a program that runs the tool for its own
// account names the place its token comes from ("newsman doctor" shows it). Not a setting for
// people.
const TokenSource = "NEWSMAN_TOKEN_SOURCE"

// unknownIP is sent when the IP address of the person is not known: NewsMAN refuses an empty
// value and 127.0.0.1.
const unknownIP = "0.0.0.0"

const sdkName = "newsman-sdk-go"

var effects = map[newsman.Risk]string{
	newsman.RiskSend:    "makes NewsMAN send messages to people",
	newsman.RiskDelete:  "removes data, unsubscribes or cancels, and may not be undoable",
	newsman.RiskUnknown: "is not an operation this version knows, so what it does is not known",
}

// App is the "newsman" command line tool. Results go to Stdout, messages to Stderr, and the exit
// code says how the command ended (ExitOK, ExitUsage, ...). Nothing is asked when the input is
// not a terminal. The zero value runs on the real streams and environment.
type App struct {
	// Env is the environment; nil: the one of the process.
	Env map[string]string
	// Stdout is where the results go; nil: os.Stdout.
	Stdout io.Writer
	// Stderr is where the notes and the errors go; nil: os.Stderr.
	Stderr io.Writer
	// Stdin is where answers and piped data are read from; nil: os.Stdin.
	Stdin Source
	// NewClient makes the API client from the token and the options the tool worked out; nil:
	// newsman.New. For tests and for embedding.
	NewClient func(token string, opts ...newsman.Option) (*newsman.Client, error)
	// Interactive says whether questions may be asked; nil: only when Stdin is a terminal.
	Interactive *bool
	// Home is the home folder of the user, in place of the one the environment names (HOME).
	// The profile file is looked for under it.
	Home string
	// Clock gives the time, for what the tool measures and waits for; nil: time.Now.
	Clock func() time.Time
	// Sleep waits between two rounds of "import --wait"; nil: a real wait that ends with ctx.
	Sleep func(ctx context.Context, d time.Duration) error
}

// run is one run of the tool: the settings of the App with the defaults filled in.
type run struct {
	ctx         context.Context
	env         map[string]string
	out         *output
	stdin       Source
	newClient   func(token string, opts ...newsman.Option) (*newsman.Client, error)
	interactive bool
	clock       func() time.Time
	sleep       func(ctx context.Context, d time.Duration) error
	json        bool
	compact     bool
}

type settings struct {
	token    string
	hasToken bool
	// source is where the token comes from, in words.
	source   string
	endpoint string
	readOnly bool
	timeout  int // seconds, 0 when not given
	noRetry  bool
}

// Run runs one command. args is the command line without the program name. It returns the exit
// code: one of the Exit... values.
func (a *App) Run(ctx context.Context, args []string) int {
	r := a.newRun(ctx)
	r.json = slices.Contains(args, "--json")
	r.compact = slices.Contains(args, "--compact")

	in, err := parseInput(args)
	if err == nil {
		r.out.quiet = in.flag("quiet")
		r.json = in.flag("json")
		r.compact = in.flag("compact")
		var code int
		code, err = r.dispatch(in)
		if err == nil {
			return code
		}
	}
	return r.failFor(err)
}

func (a *App) newRun(ctx context.Context) *run {
	r := &run{ctx: ctx, env: a.Env, stdin: a.Stdin, newClient: a.NewClient, clock: a.Clock, sleep: a.Sleep}
	if r.env == nil {
		r.env = map[string]string{}
		for _, kv := range os.Environ() {
			if k, v, ok := strings.Cut(kv, "="); ok {
				r.env[k] = v
			}
		}
	}
	if a.Home != "" {
		env := make(map[string]string, len(r.env)+1)
		for k, v := range r.env {
			env[k] = v
		}
		env["HOME"] = a.Home
		r.env = env
	}
	stdout, stderr := a.Stdout, a.Stderr
	if stdout == nil {
		stdout = os.Stdout
	}
	if stderr == nil {
		stderr = os.Stderr
	}
	r.out = &output{stdout: stdout, stderr: stderr}
	if r.stdin == nil {
		r.stdin = NewStreamSource(os.Stdin)
	}
	if r.newClient == nil {
		r.newClient = newsman.New
	}
	r.interactive = r.stdin.IsTerminal()
	if a.Interactive != nil {
		r.interactive = *a.Interactive
	}
	if r.clock == nil {
		r.clock = time.Now
	}
	if r.sleep == nil {
		r.sleep = sleepContext
	}
	return r
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// messageOf is the message of an error of the SDK, without the "newsman: " prefix.
func messageOf(err error) string {
	var (
		api       *newsman.APIError
		transport *newsman.TransportError
		response  *newsman.InvalidResponseError
		argument  *newsman.InvalidArgumentError
	)
	switch {
	case errors.As(err, &api):
		return api.Message
	case errors.As(err, &transport):
		return transport.Message
	case errors.As(err, &response):
		return response.Message
	case errors.As(err, &argument):
		return argument.Message
	}
	return strings.TrimPrefix(err.Error(), "newsman: ")
}

func (r *run) failFor(err error) int {
	var (
		usageErr   *UsageError
		refused    *RefusedError
		config     *ConfigurationError
		api        *newsman.APIError
		argument   *newsman.InvalidArgumentError
		transport  *newsman.TransportError
		response   *newsman.InvalidResponseError
		interrupts *newsman.ImportInterruptedError
	)
	switch {
	case errors.As(err, &usageErr):
		return r.fail(ExitUsage, "usage", usageErr.Message, nil)
	case errors.As(err, &refused):
		return r.fail(ExitRefused, "refused", refused.Message, nil)
	case errors.As(err, &config):
		return r.fail(ExitAuth, "configuration", config.Message, nil)
	case errors.As(err, &api):
		switch {
		case api.Kind == newsman.KindRateLimit:
			return r.fail(ExitRateLimit, "rate_limit", api.Message, api)
		case api.Kind == newsman.KindAuthentication || api.Kind == newsman.KindAccessDenied:
			return r.fail(ExitAuth, "auth", api.Message, api)
		case api.Status >= 500:
			// A server error (HTTP 5xx) is NewsMAN being unwell, not the call being wrong.
			return r.fail(ExitNetwork, "server", api.Message, api)
		}
		return r.fail(ExitAPI, "api", api.Message, api)
	case errors.As(err, &argument):
		return r.fail(ExitUsage, "usage", argument.Message, nil)
	case errors.As(err, &transport), errors.As(err, &response), errors.As(err, &interrupts):
		return r.fail(ExitNetwork, "network", messageOf(err), nil)
	}
	return r.fail(ExitFailure, "failure", typeName(err)+": "+err.Error(), nil)
}

// typeName is the name of the type of an error, without the package and the pointer.
func typeName(err error) string {
	t := reflect.TypeOf(err)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Name() == "" {
		return t.String()
	}
	return t.Name()
}

func (r *run) fail(code int, kind, message string, api *newsman.APIError) int {
	if r.json {
		details := obj("type", kind, "message", message, "exit_code", code)
		if api != nil {
			details = append(details, member{"code", api.Code}, member{"operation", api.Operation})
		}
		r.out.error(encode(obj("error", details), true))
	} else {
		where := ""
		if api != nil {
			where = fmt.Sprintf(" (%s, code %d)", api.Operation, api.Code)
		}
		r.out.error("Error: " + message + where)
	}
	return code
}

func (r *run) dispatch(in *input) (int, error) {
	command := in.command()
	if command == "version" || (command == "" && in.flag("version")) {
		r.out.line(sdkName + " " + newsman.Version)
		return ExitOK, nil
	}
	if command == "" || command == "help" || in.flag("help") {
		topic, hasTopic := command, command != ""
		if command == "help" {
			topic, hasTopic = in.argument(0)
		}
		return r.help(topic, hasTopic)
	}

	commands := map[string]func(*input) (int, error){
		"api":          r.commandAPI,
		"describe":     r.commandDescribe,
		"list-methods": r.commandListMethods,
		"methods":      r.commandListMethods,
		"lists":        r.commandLists,
		"subscriber":   r.commandSubscriber,
		"subscribe":    r.commandSubscribe,
		"unsubscribe":  r.commandUnsubscribe,
		"import":       r.commandImport,
		"send-status":  r.commandSendStatus,
		"login":        r.commandLogin,
		"logout":       r.commandLogout,
		"profiles":     r.commandProfiles,
		"doctor":       r.commandDoctor,
		"mcp":          r.commandMCP,
	}
	if run, ok := commands[command]; ok {
		return run(in)
	}
	if _, ok := newsman.OperationInfo(command); ok {
		return 0, usage(fmt.Sprintf(`"%s" is an API operation: run "newsman api %s".`, command, command))
	}
	return 0, usage(fmt.Sprintf(`Unknown command "%s".%s Run "newsman help".`, command, didYouMean(command, helpTopics)))
}

func (r *run) help(topic string, hasTopic bool) (int, error) {
	if text, ok := helpTexts[topic]; hasTopic && ok {
		r.out.line(text)
		r.out.line("")
		r.out.line(`Run "newsman help" for the options every command takes.`)
		return ExitOK, nil
	}
	if hasTopic && topic != "help" {
		return 0, usage(fmt.Sprintf(`There is no command "%s". Run "newsman help".`, topic))
	}
	r.out.line(fmt.Sprintf(mainHelp, sdkName+" "+newsman.Version, len(newsman.Operations()), newsman.DefaultEndpoint))
	return ExitOK, nil
}

// settingsOf works out where the token and the other connection settings come from. See the main
// help for the order.
func (r *run) settingsOf(in *input) (settings, error) {
	env := r.env
	token, hasToken := in.value("token")
	profileName, hasProfile := in.value("profile")
	endpoint, ok := in.value("endpoint")
	if !ok {
		endpoint = env["NEWSMAN_API_ENDPOINT"]
	}
	readOnly := in.flag("read-only") || isYes(env["NEWSMAN_READ_ONLY"])
	timeout, err := positiveInt(in, "timeout")
	if err != nil {
		return settings{}, err
	}
	noRetry := in.flag("no-retry")
	source := "--token"

	if !hasToken && !hasProfile {
		if env["NEWSMAN_API_TOKEN"] != "" {
			token, hasToken = env["NEWSMAN_API_TOKEN"], true
			// A program that runs the tool for its own account names the place the token really
			// comes from.
			source = env[TokenSource]
			if source == "" {
				source = "the environment (NEWSMAN_API_TOKEN)"
			}
		} else if env["NEWSMAN_USER_ID"] != "" && env["NEWSMAN_API_KEY"] != "" {
			token, hasToken = env["NEWSMAN_USER_ID"]+"-"+env["NEWSMAN_API_KEY"], true
			source = "the environment (NEWSMAN_USER_ID, NEWSMAN_API_KEY)"
		}
	}

	if !hasToken {
		path, known := DefaultProfilePath(env)
		store := &ProfileStore{Path: path}
		fromEnv := env["NEWSMAN_PROFILE"]
		name := profileName
		if !hasProfile {
			name = fromEnv
		}
		if name == "" && !hasProfile {
			name = defaultProfile
			if known {
				if name, err = store.DefaultName(); err != nil {
					return settings{}, err
				}
			}
		}
		var profile Profile
		found := false
		if known {
			if profile, found, err = store.Get(name); err != nil {
				return settings{}, err
			}
		}
		if !found && (hasProfile || fromEnv != "") {
			return settings{}, &ConfigurationError{Message: fmt.Sprintf(
				`There is no profile "%s". Run "newsman profiles", or "newsman login --profile=%s".`, name, name)}
		}
		if found {
			token, hasToken = profile.Token, true
			source = fmt.Sprintf(`the profile "%s" (%s)`, name, store.Path)
			readOnly = readOnly || profile.ReadOnly
			if endpoint == "" {
				endpoint = profile.Endpoint
			}
		}
	}
	return settings{token: token, hasToken: hasToken, source: source, endpoint: endpoint, readOnly: readOnly, timeout: timeout, noRetry: noRetry}, nil
}

func (r *run) client(s settings) (*newsman.Client, error) {
	return r.makeClient(s, r.newClient)
}

func (r *run) makeClient(s settings, create func(string, ...newsman.Option) (*newsman.Client, error), extra ...newsman.Option) (*newsman.Client, error) {
	if !s.hasToken || s.token == "" {
		return nil, &ConfigurationError{Message: "No NewsMAN token is configured. Set NEWSMAN_API_TOKEN (user id, a dash, the API " +
			`key), run "newsman login", or pass --token.`}
	}
	opts := []newsman.Option{newsman.WithUserAgentSuffix("cli")}
	if s.endpoint != "" {
		opts = append(opts, newsman.WithEndpoint(s.endpoint))
	}
	if s.timeout > 0 {
		opts = append(opts, newsman.WithTimeout(time.Duration(s.timeout)*time.Second))
	}
	if s.noRetry {
		opts = append(opts, newsman.WithMaxRetries(0))
	}
	client, err := create(s.token, append(opts, extra...)...)
	var argument *newsman.InvalidArgumentError
	if errors.As(err, &argument) {
		return nil, &ConfigurationError{Message: fmt.Sprintf("The settings from %s cannot be used: %s", s.source, argument.Message)}
	}
	return client, err
}

func (r *run) store() (*ProfileStore, error) {
	path, ok := DefaultProfilePath(r.env)
	if !ok {
		return nil, &ConfigurationError{Message: "No home directory is known for the profile file. Set NEWSMAN_CONFIG to the path of the file."}
	}
	return &ProfileStore{Path: path}, nil
}

// guard stops an operation that must not run: any change in read-only mode, and a send or a
// delete that nobody confirmed.
func (r *run) guard(operation string, readOnly, confirmed bool, question string) error {
	risk := newsman.OperationRisk(operation)
	if risk == newsman.RiskRead {
		return nil
	}
	if readOnly {
		return &RefusedError{Message: fmt.Sprintf("Read-only mode: %s changes data, so it was not run.", operation)}
	}
	if confirmed || risk == newsman.RiskWrite {
		return nil
	}

	effect := effects[risk]
	if !r.interactive {
		return &RefusedError{Message: fmt.Sprintf("%s %s. Nothing was done. Add --yes to run it, or --dry-run to see the request.", operation, effect)}
	}
	if question == "" {
		question = "Run it?"
	}
	r.out.error(fmt.Sprintf("%s %s.", operation, effect))
	r.out.error(question + ` Type "yes" to go on:`)
	answer, err := r.stdin.ReadLine()
	if a := strings.ToLower(strings.TrimSpace(answer)); err != nil || (a != "yes" && a != "y") {
		return &RefusedError{Message: "Not confirmed. Nothing was done."}
	}
	return nil
}

// listAndEmail are the two arguments of subscriber, subscribe and unsubscribe.
func listAndEmail(in *input, command string) (any, string, error) {
	listID, ok1 := in.argument(0)
	email, ok2 := in.argument(1)
	if !ok1 || !ok2 || in.argumentCount() > 2 {
		return nil, "", usage(fmt.Sprintf(`Usage: newsman %s <list_id> <email>. Run "newsman help %s".`, command, command))
	}
	if !strings.Contains(email, "@") {
		return nil, "", usage(fmt.Sprintf(`"%s" is not an email address. The list id comes first: newsman %s <list_id> <email>.`, email, command))
	}
	return idOf(listID), email, nil
}

// positiveInt is the value of an option that takes a whole number above 0; 0 when it was not
// given.
func positiveInt(in *input, name string) (int, error) {
	value, ok := in.value(name)
	if !ok {
		return 0, nil
	}
	if !isWhole(value, 9) {
		return 0, usage(fmt.Sprintf("--%s takes a whole number above 0.", name))
	}
	var n int
	fmt.Sscan(value, &n)
	return n, nil
}

// askSecret asks for a value that must not stay on the screen; read as a plain line when piped.
func (r *run) askSecret(prompt string) (string, error) {
	if !r.interactive {
		return r.readLineOrEmpty()
	}
	r.out.error(prompt)
	// The Enter key was not shown either.
	defer r.out.error("")
	secret, ok := r.stdin.(SecretReader)
	if !ok {
		return r.readLineOrEmpty()
	}
	text, err := secret.ReadSecret()
	if err == io.EOF {
		return "", nil
	}
	return text, err
}

func (r *run) readLineOrEmpty() (string, error) {
	line, err := r.stdin.ReadLine()
	if err == io.EOF {
		return "", nil
	}
	return line, err
}

func isYes(value string) bool {
	return slices.Contains([]string{"1", "true", "yes", "on"}, strings.ToLower(value))
}

func didYouMean(word string, candidates []string) string {
	if near, ok := closest(word, candidates); ok {
		return fmt.Sprintf(` Did you mean "%s"?`, near)
	}
	return ""
}

// isWhole is true for a whole number above zero written with plain digits, of at most so many.
func isWhole(value string, digits int) bool {
	if value == "" || len(value) > digits || value[0] == '0' {
		return false
	}
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}
	return true
}

// idOf is a whole number as a number, anything else as it is.
func idOf(value string) any {
	if isWhole(value, 18) {
		var n int64
		fmt.Sscan(value, &n)
		if n <= maxSafeInteger {
			return n
		}
	}
	return value
}
