package cli

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Newsman/newsman-sdk-go"
	"github.com/Newsman/newsman-sdk-go/reference"
)

// The commands that explore and call the API: api, describe, list-methods.

func (r *run) commandAPI(in *input) (int, error) {
	operation, ok := in.argument(0)
	if !ok {
		return 0, usage(`Give the operation to call: newsman api <namespace.method>. Run "newsman list-methods" to see them.`)
	}
	info, known := newsman.OperationInfo(operation)
	if in.argumentCount() > 1 {
		hint := ""
		if len(info.Params) > 0 {
			names := make([]string, len(info.Params))
			for i, p := range info.Params {
				names[i] = p.Name
			}
			hint = fmt.Sprintf(` %s takes --%s. Run "newsman describe %s" for what each one is.`, operation, strings.Join(names, ", --"), operation)
		}
		extra, _ := in.argument(1)
		return 0, usage(fmt.Sprintf(`Unexpected argument "%s". Parameters are given as --name=value.%s`, extra, hint))
	}
	force := in.flag("force")
	if !known && !force {
		return 0, usage(fmt.Sprintf(`Unknown operation "%s".%s Run "newsman list-methods", or add --force to call it anyway.`,
			operation, didYouMean(operation, newsman.Operations())))
	}

	s, err := r.settingsOf(in)
	if err != nil {
		return 0, err
	}
	dryRun := in.flag("dry-run")
	confirmed := in.flag("yes")
	csv := in.flag("csv")
	every := in.flag("all")
	jsonl := in.flag("jsonl")
	pageSize, err := positiveInt(in, "page-size")
	if err != nil {
		return 0, err
	}
	maxItems, err := positiveInt(in, "max-items")
	if err != nil {
		return 0, err
	}
	data, hasData := in.value("data")

	var pairs [][2]string
	for _, pair := range in.values("param") {
		name, value, equals := strings.Cut(pair, "=")
		if !equals || name == "" {
			return 0, usage(fmt.Sprintf(`-p takes name=value; "%s" is not.`, pair))
		}
		pairs = append(pairs, [2]string{name, value})
	}
	pairs = append(pairs, in.remaining()...)

	pages, paged := newsman.PagingInfo(operation)
	if every && !paged {
		return 0, usage(fmt.Sprintf("%s is not a paged operation. --all works with: %s.", operation, strings.Join(newsman.PagedOperations(), ", ")))
	}

	var base object
	if hasData {
		if base, err = readData(data, r.stdin.ReadAll); err != nil {
			return 0, err
		}
	}
	// With --all the tool sets the paging parameters itself.
	var notNeeded []string
	if every {
		notNeeded = []string{pages.PositionParam, pages.SizeParam}
	}
	params, err := buildParams(operation, pairs, base, notNeeded)
	if err != nil {
		return 0, err
	}

	if err := r.guard(operation, s.readOnly && !dryRun, confirmed || dryRun, ""); err != nil {
		return 0, err
	}
	if dryRun {
		return r.dryRun(operation, params, s, csv)
	}

	client, err := r.client(s)
	if err != nil {
		return 0, err
	}
	if csv {
		text, err := client.CallCSV(r.ctx, operation, params)
		if err != nil {
			return 0, err
		}
		r.out.write(text)
		return ExitOK, nil
	}

	if every {
		var opts []newsman.PageOption
		if pageSize > 0 {
			opts = append(opts, newsman.PageSize(pageSize))
		}
		items := []any{}
		count := 0
		for item, err := range client.Paginate(r.ctx, operation, params, opts...) {
			if err != nil {
				return 0, err
			}
			count++
			if jsonl {
				r.out.json(item, true)
			} else {
				items = append(items, toOrdered(item))
			}
			if maxItems > 0 && count >= maxItems {
				break
			}
		}
		if !jsonl {
			r.out.json(items, r.compact)
		}
		return ExitOK, nil
	}

	result, err := client.Call(r.ctx, operation, params)
	if err != nil {
		return 0, err
	}
	value := toOrdered(result)
	if list, ok := value.([]any); jsonl && ok {
		for _, item := range list {
			r.out.json(item, true)
		}
	} else {
		r.out.json(value, r.compact || jsonl)
	}
	return ExitOK, nil
}

// recorder is the transport of a dry run: it records the request and sends nothing.
type recorder struct {
	mu      sync.Mutex
	request *newsman.HTTPRequest
}

func (rec *recorder) Do(_ context.Context, req *newsman.HTTPRequest, _ time.Duration) (*newsman.HTTPResponse, error) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	rec.request = req
	return &newsman.HTTPResponse{Status: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: []byte("null")}, nil
}

func (r *run) dryRun(operation string, params newsman.Params, s settings, csv bool) (int, error) {
	rec := &recorder{}
	if !s.hasToken {
		s.token, s.hasToken = "0-dryrun", true
	}
	client, err := r.makeClient(s, newsman.New, newsman.WithMaxRetries(0), newsman.WithTransport(rec))
	if err != nil {
		return 0, err
	}
	if csv {
		_, err = client.CallCSV(r.ctx, operation, params)
	} else {
		_, err = client.Call(r.ctx, operation, params)
	}
	// An answer that is not CSV is expected here; a request that was never built is not.
	if err != nil && rec.request == nil {
		return 0, err
	}

	sent := rec.request
	method, url := "", ""
	var body any
	if sent != nil {
		method, url = sent.Method, sent.URL
		if len(sent.Body) > 0 {
			body, _ = parseJSON(sent.Body)
		}
	}
	r.out.json(obj(
		"dry_run", true,
		"operation", operation,
		"effect", string(newsman.OperationRisk(operation)),
		"http_method", method,
		"url", url,
		"body", body,
	), r.compact)
	r.out.note("Dry run: nothing was sent.")
	return ExitOK, nil
}

func (r *run) commandDescribe(in *input) (int, error) {
	operation, ok := in.argument(0)
	if err := in.rejectRemaining(); err != nil {
		return 0, err
	}
	if !ok {
		return 0, usage("Give the operation to describe: newsman describe <namespace.method>.")
	}
	info, known := reference.Describe(operation)
	if !known {
		return 0, usage(fmt.Sprintf(`Unknown operation "%s".%s Run "newsman list-methods".`, operation, didYouMean(operation, newsman.Operations())))
	}
	if r.json {
		r.out.json(info, r.compact)
		return ExitOK, nil
	}
	r.out.write(describeText(info))
	return ExitOK, nil
}

// describeText is what "newsman describe" prints for an operation.
func describeText(info reference.Operation) string {
	var b strings.Builder
	line := func(text string) { b.WriteString(text + "\n") }

	deprecated := ""
	if info.Deprecated {
		deprecated = "   DEPRECATED"
	}
	line(fmt.Sprintf("%s   %s   %s%s", info.ID, info.HTTP, info.Effect, deprecated))
	if info.Summary != "" {
		line(wrap(info.Summary, ""))
	}
	if info.Description != "" && info.Description != info.Summary {
		line("")
		line(wrap(info.Description, ""))
	}
	if len(info.Notes) > 0 {
		line("")
		line("Notes (seen in practice, not in NewsMAN's reference)")
		for _, note := range info.Notes {
			line(wrap("- "+note, "  "))
		}
	}

	line("")
	line("Parameters")
	if len(info.Params) == 0 {
		line("  none")
	}
	example := "newsman api " + info.ID
	for _, param := range info.Params {
		required := "optional"
		if param.Required {
			required = "required"
		}
		line(fmt.Sprintf("  --%s   %s   %s", param.Name, strings.ReplaceAll(param.Types, "|", " | "), required))
		if param.Description != "" {
			line(wrap(param.Description, "      "))
		}
		if param.Example != nil {
			sample := toOrdered(param.Example)
			line("      Example: " + encode(sample, true))
			if param.Required && sample != nil {
				value, isText := sample.(string)
				if !isText {
					value = encode(sample, true)
				}
				example += fmt.Sprintf(" --%s=%s", param.Name, shellQuote(value))
			}
		}
	}

	line("")
	line("Answer")
	line("  " + strings.ReplaceAll(info.Returns.Types, "|", " | "))
	if info.Returns.Description != "" {
		line(wrap(info.Returns.Description, "  "))
	}
	if info.Returns.Example != nil {
		line("  Example: " + encode(info.Returns.Example, true))
	}

	if pages := info.Paging; pages != nil {
		sizes := "up to "
		if pages.MinSize > 1 {
			sizes = fmt.Sprintf("%d to ", pages.MinSize)
		}
		line("")
		line(fmt.Sprintf("Paged: add --all to get every item (%s%d per call).", sizes, pages.MaxSize))
	}
	if info.CSV {
		line("")
		line("Also answers as CSV: add --csv.")
	}
	// The limit of the whole account holds for every operation: only an own limit is worth a
	// line.
	if limit := info.RateLimit; limit != nil && limit.Bucket != "account" {
		line("")
		line(fmt.Sprintf("Rate limit: %d calls per %d seconds (%s)", limit.Calls, limit.Seconds, limit.Bucket))
	}
	if len(info.Errors) > 0 {
		line("")
		line("Errors")
		for _, e := range info.Errors {
			line(fmt.Sprintf("  %-6s %s", strconv.Itoa(e.Code), cell(e.Message)))
		}
	}

	line("")
	line("Example")
	line("  " + example)
	return b.String()
}

func (r *run) commandListMethods(in *input) (int, error) {
	namespace, hasNamespace := in.argument(0)
	onlyRead := in.flag("read")
	onlyWrite := in.flag("write")
	names := in.flag("names")
	search, _ := in.value("search")
	if err := in.rejectRemaining(); err != nil {
		return 0, err
	}

	if hasNamespace && !containsString(newsman.Namespaces(), namespace) {
		return 0, usage(fmt.Sprintf(`Unknown namespace "%s". The namespaces: %s.`, namespace, strings.Join(newsman.Namespaces(), ", ")))
	}

	var rows []object
	for _, operation := range newsman.Operations() {
		if hasNamespace && !strings.HasPrefix(operation, namespace+".") {
			continue
		}
		effect := newsman.OperationRisk(operation)
		if (onlyRead && effect != newsman.RiskRead) || (onlyWrite && effect == newsman.RiskRead) {
			continue
		}
		summary := reference.Summary(operation)
		if search != "" && !strings.Contains(strings.ToLower(operation+" "+summary), strings.ToLower(search)) {
			continue
		}
		info, _ := newsman.OperationInfo(operation)
		rows = append(rows, obj("operation", operation, "http_method", info.HTTPMethod, "effect", string(effect), "summary", summary))
	}

	switch {
	case names:
		for _, row := range rows {
			r.out.line(row[0].Value.(string))
		}
	case r.json:
		list := make([]any, len(rows))
		for i, row := range rows {
			list[i] = row
		}
		r.out.json(list, r.compact)
	default:
		table := make([][]string, 0, len(rows))
		for _, row := range rows {
			summary := cell(row[3].Value)
			if utf8.RuneCountInString(summary) > 90 {
				summary = firstRunes(summary, 87) + "..."
			}
			table = append(table, []string{row[0].Value.(string), row[1].Value.(string), row[2].Value.(string), summary})
		}
		r.out.table([]string{"OPERATION", "HTTP", "EFFECT", "SUMMARY"}, table)
		r.out.note(fmt.Sprintf(`%d operations. "newsman describe <operation>" shows one in full.`, len(rows)))
	}
	return ExitOK, nil
}
