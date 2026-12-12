package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Newsman/newsman-sdk-go"
	"github.com/Newsman/newsman-sdk-go/agent"
	"github.com/Newsman/newsman-sdk-go/internal/js"
	"github.com/Newsman/newsman-sdk-go/mcp"
)

// The commands for common jobs, the account commands, doctor and mcp.

func (r *run) commandLists(in *input) (int, error) {
	s, err := r.settingsOf(in)
	if err != nil {
		return 0, err
	}
	if err := in.rejectRemaining(); err != nil {
		return 0, err
	}
	client, err := r.client(s)
	if err != nil {
		return 0, err
	}
	result, err := client.Call(r.ctx, "list.all", nil)
	if err != nil {
		return 0, err
	}
	lists := toOrdered(result)
	if r.json {
		r.out.json(lists, r.compact)
		return ExitOK, nil
	}
	var rows [][]string
	items, _ := lists.([]any)
	for _, item := range items {
		row, ok := item.(object)
		if !ok {
			continue
		}
		id, _ := row.get("list_id")
		kind, _ := row.get("list_type")
		name, _ := row.get("list_name")
		rows = append(rows, []string{cell(id), cell(kind), cell(name)})
	}
	r.out.table([]string{"ID", "TYPE", "NAME"}, rows)
	return ExitOK, nil
}

func (r *run) commandSubscriber(in *input) (int, error) {
	listID, email, err := listAndEmail(in, "subscriber")
	if err != nil {
		return 0, err
	}
	s, err := r.settingsOf(in)
	if err != nil {
		return 0, err
	}
	if err := in.rejectRemaining(); err != nil {
		return 0, err
	}
	client, err := r.client(s)
	if err != nil {
		return 0, err
	}
	result, err := client.Call(r.ctx, "subscriber.getByEmail", newsman.Params{"list_id": listID, "email": email})
	if err != nil {
		return 0, err
	}
	subscriber := toOrdered(result)
	var rows [][]string
	switch v := subscriber.(type) {
	case object:
		for _, m := range v {
			rows = append(rows, []string{m.Key, cell(m.Value)})
		}
	case []any:
		for i, item := range v {
			rows = append(rows, []string{strconv.Itoa(i), cell(item)})
		}
	default:
		r.out.json(subscriber, r.compact)
		return ExitOK, nil
	}
	if r.json {
		r.out.json(subscriber, r.compact)
		return ExitOK, nil
	}
	r.out.table([]string{"FIELD", "VALUE"}, rows)
	return ExitOK, nil
}

func (r *run) commandSubscribe(in *input) (int, error) {
	listID, email, err := listAndEmail(in, "subscribe")
	if err != nil {
		return 0, err
	}
	s, err := r.settingsOf(in)
	if err != nil {
		return 0, err
	}
	doubleOptIn := in.flag("double-opt-in")
	confirmed := in.flag("yes")
	formID, hasFormID := in.value("form-id")

	var props object
	for _, pair := range in.values("prop") {
		name, value, equals := strings.Cut(pair, "=")
		if !equals || name == "" {
			return 0, usage(fmt.Sprintf(`--prop takes name=value; "%s" is not.`, pair))
		}
		replaced := false
		for i := range props {
			if props[i].Key == name {
				props[i].Value, replaced = value, true
			}
		}
		if !replaced {
			props = append(props, member{name, value})
		}
	}

	optional := func(name string) any {
		if v, ok := in.value(name); ok {
			return v
		}
		return nil
	}
	ip, ok := in.value("ip")
	if !ok {
		ip = unknownIP
	}
	params := newsman.Params{
		"list_id":   listID,
		"email":     email,
		"firstname": optional("firstname"),
		"lastname":  optional("lastname"),
		"ip":        ip,
		"props":     nil,
	}
	if len(props) > 0 {
		params["props"] = sdkValue(props)
	}
	if err := in.rejectRemaining(); err != nil {
		return 0, err
	}
	if hasFormID && !doubleOptIn {
		return 0, usage("--form-id is used with --double-opt-in.")
	}

	operation := "subscriber.saveSubscribe"
	if doubleOptIn {
		operation = "subscriber.initSubscribe"
		params["options"] = nil
		if formID != "" {
			params["options"] = sdkValue(obj("form_id", formID))
		}
	}

	if err := r.guard(operation, s.readOnly, confirmed, ""); err != nil {
		return 0, err
	}
	client, err := r.client(s)
	if err != nil {
		return 0, err
	}
	result, err := client.Call(r.ctx, operation, params)
	if err != nil {
		return 0, err
	}

	switch {
	case r.json:
		r.out.json(obj("operation", operation, "result", result), r.compact)
	case doubleOptIn:
		r.out.line(fmt.Sprintf("A confirmation email is on its way to %s. The address is subscribed after the click.", email))
	default:
		r.out.line(fmt.Sprintf("%s is subscribed to list %v (subscriber id %s).", email, listID, cell(toOrdered(result))))
	}
	return ExitOK, nil
}

func (r *run) commandUnsubscribe(in *input) (int, error) {
	listID, email, err := listAndEmail(in, "unsubscribe")
	if err != nil {
		return 0, err
	}
	s, err := r.settingsOf(in)
	if err != nil {
		return 0, err
	}
	confirmed := in.flag("yes")
	ip, ok := in.value("ip")
	if !ok {
		ip = unknownIP
	}
	if err := in.rejectRemaining(); err != nil {
		return 0, err
	}

	operation := "subscriber.saveUnsubscribe"
	if err := r.guard(operation, s.readOnly, confirmed, fmt.Sprintf("Unsubscribe %s from list %v?", email, listID)); err != nil {
		return 0, err
	}
	client, err := r.client(s)
	if err != nil {
		return 0, err
	}
	result, err := client.Call(r.ctx, operation, newsman.Params{"list_id": listID, "email": email, "ip": ip})
	if err != nil {
		return 0, err
	}
	if r.json {
		r.out.json(obj("operation", operation, "result", result), r.compact)
	} else {
		r.out.line(fmt.Sprintf("%s is unsubscribed from list %v.", email, listID))
	}
	return ExitOK, nil
}

// importWaitInterval is the wait between two rounds of status calls of "import --wait".
const importWaitInterval = 5 * time.Second

func (r *run) commandImport(in *input) (int, error) {
	listArgument, ok1 := in.argument(0)
	path, ok2 := in.argument(1)
	if !ok1 || !ok2 || in.argumentCount() > 2 {
		return 0, usage(`Usage: newsman import <list_id> <file>. Run "newsman help import".`)
	}
	listID := idOf(listArgument)
	s, err := r.settingsOf(in)
	if err != nil {
		return 0, err
	}
	var segments []any
	for _, segment := range in.values("segment") {
		segments = append(segments, idOf(segment))
	}
	delay, err := positiveInt(in, "delay")
	if err != nil {
		return 0, err
	}
	wait := in.flag("wait")
	waitTimeout, err := positiveInt(in, "wait-timeout")
	if err != nil {
		return 0, err
	}
	if waitTimeout == 0 {
		waitTimeout = 600
	}
	if err := in.rejectRemaining(); err != nil {
		return 0, err
	}

	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return 0, usage(fmt.Sprintf("The file %s cannot be read.", path))
	}
	if file, err := os.Open(path); err != nil {
		return 0, usage(fmt.Sprintf("The file %s cannot be read.", path))
	} else {
		file.Close()
	}

	if err := r.guard("import.jsonl", s.readOnly, true, ""); err != nil {
		return 0, err
	}
	client, err := r.client(s)
	if err != nil {
		return 0, err
	}
	importer, err := newsman.NewSubscriberImporter(client)
	if err != nil {
		return 0, err
	}
	var opts []newsman.ImportOption
	if len(segments) > 0 {
		opts = append(opts, newsman.ImportSegments(segments...))
	}
	if delay > 0 {
		opts = append(opts, newsman.ImportDelay(time.Duration(delay)*time.Second))
	}
	counters := &fileCounters{}
	importIDs, err := importer.ImportSeq(r.ctx, listID, subscribersFromFile(path, counters), opts...)
	var interrupted *newsman.ImportInterruptedError
	if errors.As(err, &interrupted) {
		// Part of the file is already with NewsMAN: say which imports, then fail as the cause
		// would.
		r.out.error(fmt.Sprintf("The import stopped part-way. The first %d subscribers were sent; NewsMAN is importing them as: %s. Do not send them again.",
			interrupted.SubscribersSent, strings.Join(interrupted.ImportIDs, ", ")))
		if interrupted.Err != nil {
			return 0, interrupted.Err
		}
		return 0, err
	}
	if err != nil {
		return 0, err
	}

	read, skipped := counters.read, counters.skipped
	withoutEmail := ""
	if skipped > 0 {
		withoutEmail = fmt.Sprintf(", %d line(s) without an email skipped", skipped)
	}
	r.out.note(fmt.Sprintf("%d subscribers sent in %d call(s)%s.", read, len(importIDs), withoutEmail))

	ids := make([]any, len(importIDs))
	for i, id := range importIDs {
		ids[i] = id
	}
	if !wait {
		if r.json {
			r.out.json(obj("import_ids", ids, "subscribers", read, "skipped", skipped), r.compact)
		} else {
			for _, id := range importIDs {
				r.out.line(id)
			}
			r.out.note("NewsMAN imports in the background. Follow one with: newsman api import.status --import_id=ID")
		}
		return ExitOK, nil
	}

	statuses, err := r.waitForImports(client, importIDs, time.Duration(waitTimeout)*time.Second)
	if err != nil {
		return 0, err
	}
	failed := false
	var rows [][]string
	answers := object{}
	for _, id := range importIDs {
		answer, ok := statuses[id]
		if !ok {
			continue
		}
		var status newsman.ImportStatus
		_ = status.UnmarshalJSON(answer.Raw())
		state := string(status.Status)
		counts, _ := toOrdered(status.Data).(object)
		count := func(key string) string {
			v, _ := counts.get(key)
			if v == nil {
				return "0"
			}
			return cell(v)
		}
		failed = failed || state != string(newsman.ImportStateFinished)
		if state == "" {
			state = "unknown"
		}
		rows = append(rows, []string{id, state, count("new"), count("updated"), count("invalid")})
		answers = append(answers, member{id, answer})
	}

	if r.json {
		r.out.json(obj("import_ids", ids, "subscribers", read, "skipped", skipped, "statuses", answers), r.compact)
	} else {
		r.out.table([]string{"IMPORT", "STATUS", "NEW", "UPDATED", "INVALID"}, rows)
	}
	if failed {
		r.out.error("Not every import finished: see the status above.")
		return ExitAPI, nil
	}
	return ExitOK, nil
}

// waitForImports asks for the status of the imports until all are finished or failed, or the
// time is up, and returns import id => the last answer of import.status. The same rounds as
// SubscriberImporter.Wait, on the clock and the sleep of the tool.
func (r *run) waitForImports(client *newsman.Client, importIDs []string, timeout time.Duration) (map[string]newsman.Result, error) {
	statuses := map[string]newsman.Result{}
	var pending []string
	for _, id := range importIDs {
		if !containsString(pending, id) {
			pending = append(pending, id)
		}
	}
	deadline := r.clock().Add(timeout)
	for {
		var still []string
		for _, id := range pending {
			result, err := client.Call(r.ctx, "import.status", newsman.Params{"import_id": id})
			if err != nil {
				return nil, err
			}
			statuses[id] = result
			var status newsman.ImportStatus
			_ = status.UnmarshalJSON(result.Raw())
			if status.Status != newsman.ImportStateFinished && status.Status != newsman.ImportStateError {
				still = append(still, id)
			}
		}
		pending = still
		if len(pending) == 0 || r.clock().Add(importWaitInterval).After(deadline) {
			return statuses, nil
		}
		if err := r.sleep(r.ctx, importWaitInterval); err != nil {
			return nil, err
		}
	}
}

func (r *run) commandSendStatus(in *input) (int, error) {
	listID, ok1 := in.argument(0)
	sendID, ok2 := in.argument(1)
	email, ok3 := in.argument(2)
	if !ok1 || !ok2 || !ok3 || in.argumentCount() > 3 {
		return 0, usage(`Usage: newsman send-status <list_id> <send_id> <email>. Run "newsman help send-status".`)
	}
	if !strings.Contains(email, "@") {
		return 0, usage(fmt.Sprintf(`"%s" is not an email address. The order is: newsman send-status <list_id> <send_id> <email>.`, email))
	}
	accountID, _ := in.value("account-id")
	s, err := r.settingsOf(in)
	if err != nil {
		return 0, err
	}
	if err := in.rejectRemaining(); err != nil {
		return 0, err
	}

	client, err := r.client(s)
	if err != nil {
		return 0, err
	}
	var opts []newsman.MailerOption
	if accountID != "" {
		opts = append(opts, newsman.WithSMTPAccount(accountID))
	}
	mailer, err := newsman.NewTransactionalMailer(client, idOf(listID), opts...)
	if err != nil {
		return 0, err
	}
	status, err := mailer.Status(r.ctx, sendID, email)
	if err != nil {
		return 0, err
	}
	events := make([]any, len(status.Events))
	for i, e := range status.Events {
		events[i] = eventOf(toOrdered(e))
	}

	if r.json {
		r.out.json(obj("send_id", status.SendID, "email", status.Email, "state", string(status.State()), "reason", status.Reason(), "events", events), r.compact)
		return ExitOK, nil
	}
	r.out.line(fmt.Sprintf("%s to %s: %s", status.SendID, status.Email, status.State()))
	if reason := status.Reason(); reason != "" {
		r.out.line("Reason: " + cell(reason))
	}
	if len(events) == 0 {
		r.out.line("The history has nothing about this message yet.")
		return ExitOK, nil
	}
	r.out.line("")
	rows := make([][]string, len(events))
	for i, e := range events {
		event := e.(object)
		rows[i] = []string{event[2].Value.(string), cell(event[0].Value), cell(event[3].Value)}
	}
	r.out.table([]string{"TIME", "EVENT", "REASON"}, rows)
	return ExitOK, nil
}

// eventOf is one history entry as "newsman send-status" shows it: action, timestamp, time,
// reason, subject.
func eventOf(entry any) object {
	o, _ := entry.(object)
	data, _ := o.get("data")
	dataObject, _ := data.(object)
	meta, _ := dataObject.get("meta")
	metaObject, _ := meta.(object)
	field := func(key string) string {
		v, _ := metaObject.get(key)
		return textOf(v)
	}
	action, _ := o.get("action")
	timestamp, _ := o.get("timestamp")
	reason := field("reason")
	if reason == "" {
		reason = field("bounce_error_message")
	}
	return obj("action", action, "timestamp", timestamp, "time", utcText(timestamp), "reason", reason, "subject", field("subject"))
}

func textOf(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	if n, ok := js.NumberText(v); ok {
		return n
	}
	return ""
}

// utcText writes seconds since 1970 as "2025-12-07 09:35:00 UTC"; empty for what is not a
// moment.
func utcText(timestamp any) string {
	var seconds float64
	switch v := timestamp.(type) {
	case string:
		f, ok := js.FromText(v)
		if !ok {
			return ""
		}
		seconds = f
	case json.Number:
		f, err := v.Float64()
		if err != nil {
			return ""
		}
		seconds = f
	default:
		return ""
	}
	// The years 1 to 9999.
	if math.IsNaN(seconds) || seconds < -62135596800 || seconds >= 253402300800 {
		return ""
	}
	whole := math.Floor(seconds)
	moment := time.Unix(int64(whole), int64((seconds-whole)*1e9)).UTC()
	return moment.Format("2006-01-02 15:04:05") + " UTC"
}

func (r *run) commandLogin(in *input) (int, error) {
	name, ok := in.value("profile")
	if !ok {
		if fromEnv, set := r.env["NEWSMAN_PROFILE"]; set {
			name = fromEnv
		} else {
			name = defaultProfile
		}
	}
	given, hasToken := in.value("token")
	endpoint, _ := in.value("endpoint")
	readOnly := in.flag("read-only")
	makeDefault := in.flag("make-default")
	timeout, err := positiveInt(in, "timeout")
	if err != nil {
		return 0, err
	}
	if err := in.rejectRemaining(); err != nil {
		return 0, err
	}

	if !IsValidProfileName(name) {
		return 0, usage("A profile name has letters, digits, dots, dashes and underscores, and starts with a letter or a digit.")
	}
	store, err := r.store()
	if err != nil {
		return 0, err
	}

	if !hasToken {
		if given, err = r.askSecret("NewsMAN token (user id, a dash, the API key): "); err != nil {
			return 0, err
		}
	}
	token := strings.TrimSpace(given)
	if token == "" {
		return 0, usage("No token was given. Pass --token, or pipe the token on the standard input.")
	}

	client, err := r.client(settings{token: token, hasToken: true, source: "the token given", endpoint: endpoint, readOnly: readOnly, timeout: timeout})
	if err != nil {
		return 0, err
	}
	result, err := client.Call(r.ctx, "list.all", nil)
	if err != nil {
		return 0, err
	}
	if err := store.Set(name, token, endpoint, readOnly, makeDefault); err != nil {
		return 0, err
	}

	count := len(result.List())
	if r.json {
		r.out.json(obj("profile", name, "path", store.Path, "lists", count, "read_only", readOnly), r.compact)
	} else {
		r.out.line(fmt.Sprintf(`NewsMAN accepted the token (%d lists). Profile "%s" saved in %s.`, count, name, store.Path))
	}
	return ExitOK, nil
}

func (r *run) commandLogout(in *input) (int, error) {
	store, err := r.store()
	if err != nil {
		return 0, err
	}
	name, ok := in.value("profile")
	if !ok {
		name, ok = r.env["NEWSMAN_PROFILE"]
	}
	if !ok {
		if name, err = store.DefaultName(); err != nil {
			return 0, err
		}
	}
	if err := in.rejectRemaining(); err != nil {
		return 0, err
	}

	removed, err := store.Remove(name)
	if err != nil {
		return 0, err
	}
	if !removed {
		return 0, usage(fmt.Sprintf(`There is no profile "%s". Run "newsman profiles".`, name))
	}
	if r.json {
		r.out.json(obj("removed", name), r.compact)
	} else {
		r.out.line(fmt.Sprintf(`Profile "%s" removed from this computer. The API key is still valid: `+
			"delete it in the NewsMAN account (Account > API) to revoke it.", name))
	}
	return ExitOK, nil
}

func (r *run) commandProfiles(in *input) (int, error) {
	if err := in.rejectRemaining(); err != nil {
		return 0, err
	}
	store, err := r.store()
	if err != nil {
		return 0, err
	}
	defaultName, err := store.DefaultName()
	if err != nil {
		return 0, err
	}
	profiles, err := store.All()
	if err != nil {
		return 0, err
	}

	var rows [][]string
	listed := []any{}
	for _, p := range profiles {
		userID, _, dash := strings.Cut(p.Token, "-")
		if !dash {
			userID = ""
		}
		endpoint := p.Endpoint
		if endpoint == "" {
			endpoint = newsman.DefaultEndpoint
		}
		mark, mode := "", "read and write"
		if p.Name == defaultName {
			mark = "*"
		}
		if p.ReadOnly {
			mode = "read-only"
		}
		rows = append(rows, []string{mark, p.Name, userID, mode, endpoint})
		listed = append(listed, obj("name", p.Name, "default", p.Name == defaultName, "user_id", userID, "read_only", p.ReadOnly, "endpoint", endpoint))
	}

	switch {
	case r.json:
		r.out.json(obj("path", store.Path, "profiles", listed), r.compact)
	case len(rows) == 0:
		r.out.line(fmt.Sprintf(`No profile is saved in %s. Run "newsman login".`, store.Path))
	default:
		r.out.table([]string{"", "NAME", "USER ID", "MODE", "ENDPOINT"}, rows)
		r.out.note(fmt.Sprintf("Saved in %s. * is the default profile.", store.Path))
	}
	return ExitOK, nil
}

func (r *run) commandDoctor(in *input) (int, error) {
	code := ExitOK
	checks := []object{
		obj("name", "Go", "ok", true, "detail", strings.TrimPrefix(runtime.Version(), "go")+" (1.23 or above is needed)"),
		obj("name", "SDK", "ok", true, "detail", fmt.Sprintf("%s %s, %d API operations", sdkName, newsman.Version, len(newsman.Operations()))),
	}

	var client *newsman.Client
	s, err := r.settingsOf(in)
	if err == nil {
		if err := in.rejectRemaining(); err != nil {
			return 0, err
		}
		client, err = r.client(s)
	}
	var config *ConfigurationError
	switch {
	case errors.As(err, &config):
		code = ExitAuth
		checks = append(checks, obj("name", "Token", "ok", false, "detail", config.Message))
	case err != nil:
		return 0, err
	default:
		mode := "read and write"
		if s.readOnly {
			mode = "read-only"
		}
		checks = append(checks,
			obj("name", "Token", "ok", true, "detail", fmt.Sprintf("from %s, user id %s", s.source, client.UserID())),
			obj("name", "Endpoint", "ok", true, "detail", client.Endpoint()),
			obj("name", "Mode", "ok", true, "detail", mode),
		)
	}

	if client != nil {
		started := r.clock()
		result, err := client.Call(r.ctx, "list.all", nil)
		took := math.Round(float64(r.clock().Sub(started)) / float64(time.Millisecond))
		var api *newsman.APIError
		switch {
		case err == nil:
			checks = append(checks, obj("name", "NewsMAN", "ok", true, "detail",
				fmt.Sprintf("accepted the token: %d lists, answer in %d ms", len(result.List()), int64(took))))
		case errors.As(err, &api) && (api.Kind == newsman.KindAuthentication || api.Kind == newsman.KindAccessDenied):
			code = ExitAuth
			checks = append(checks, obj("name", "NewsMAN", "ok", false, "detail", "refused the token: "+api.Message))
		default:
			if errors.As(err, &api) && api.Status < 500 {
				code = ExitAPI
			} else {
				code = ExitNetwork
			}
			checks = append(checks, obj("name", "NewsMAN", "ok", false, "detail", messageOf(err)))
		}
	}

	if code == ExitOK {
		for _, check := range checks {
			if check[1].Value != true {
				code = ExitFailure
			}
		}
	}
	if r.json {
		list := make([]any, len(checks))
		for i, c := range checks {
			list[i] = c
		}
		r.out.json(obj("ok", code == ExitOK, "checks", list), r.compact)
	} else {
		for _, check := range checks {
			mark := "ok"
			if check[1].Value != true {
				mark = "FAIL"
			}
			r.out.line(fmt.Sprintf("%-5s %-20s %s", mark, check[0].Value, check[2].Value))
		}
	}
	return code, nil
}

func (r *run) commandMCP(in *input) (int, error) {
	s, err := r.settingsOf(in)
	if err != nil {
		return 0, err
	}
	allowWrites := in.flag("allow-writes")
	allow := in.values("allow")
	if err := in.rejectRemaining(); err != nil {
		return 0, err
	}

	// A pattern that covers nothing is a typing mistake; started anyway, the agent would
	// silently miss the operations the pattern was meant to offer.
	for _, given := range allow {
		pattern := strings.TrimSpace(given)
		matches := false
		for _, operation := range newsman.Operations() {
			if agent.PatternMatches(pattern, operation) {
				matches = true
				break
			}
		}
		if matches {
			continue
		}
		hint := ""
		if near, ok := closest(pattern, newsman.Operations()); ok {
			hint = fmt.Sprintf(" Did you mean %s?", near)
		}
		return 0, usage(fmt.Sprintf(`--allow=%s matches no operation.%s A pattern is an operation (list.all) or a namespace with a star (subscriber.*). Run "newsman list-methods" to see the operations.`, pattern, hint))
	}

	client, err := r.client(s)
	if err != nil {
		return 0, err
	}
	opts := []agent.Option{agent.Allow(allow...)}
	if allowWrites && !s.readOnly {
		opts = append(opts, agent.AllowWrites())
	}
	tools, err := agent.New(client, opts...)
	if err != nil {
		return 0, err
	}
	// One message per line, read as the agent sends them.
	if err := mcp.Serve(r.ctx, tools, &lineReader{src: r.stdin}, r.out.stdout); err != nil {
		return 0, err
	}
	return ExitOK, nil
}
