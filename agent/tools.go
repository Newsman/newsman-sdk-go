package agent

import (
	"context"
	"slices"
	"strings"

	newsman "github.com/Newsman/newsman-sdk-go"
	"github.com/Newsman/newsman-sdk-go/reference"
)

// OperationList is the answer of newsman_list_operations.
type OperationList struct {
	Count      int               `json:"count"`
	Operations []ListedOperation `json:"operations"`
}

// ListedOperation is one operation in an OperationList.
type ListedOperation struct {
	Operation string       `json:"operation"`
	Effect    newsman.Risk `json:"effect"`
	Summary   string       `json:"summary"`
}

// OperationDescription is the answer of newsman_describe_operation.
type OperationDescription struct {
	Operation string       `json:"operation"`
	Effect    newsman.Risk `json:"effect"`
	// CallWith is the tool that calls the operation, or why none can.
	CallWith string `json:"call_with"`
	// NeedsConfirm is true for an operation that sends or deletes: newsman_write runs it only
	// with "confirm": true.
	NeedsConfirm bool                  `json:"needs_confirm"`
	Summary      string                `json:"summary"`
	Description  string                `json:"description"`
	Notes        []string              `json:"notes"`
	Params       reference.Params      `json:"params"`
	Returns      reference.Returns     `json:"returns"`
	Errors       []reference.ErrorCode `json:"errors"`
	RateLimit    *reference.RateLimit  `json:"rate_limit"`
	Paged        bool                  `json:"paged"`
	Deprecated   bool                  `json:"deprecated"`
}

// CutList is the answer of newsman_read for a list that was cut, and for every paged read.
type CutList struct {
	Items    []any `json:"items"`
	Returned int   `json:"returned"`
	// InAnswer is how many items NewsMAN returned in all (a call that is not paged).
	InAnswer *int `json:"in_answer,omitempty"`
	// MoreAvailable tells whether a paged read stopped before the last item.
	MoreAvailable *bool  `json:"more_available,omitempty"`
	Note          string `json:"note,omitempty"`
}

// WriteResult is the answer of newsman_write for a call that was sent.
type WriteResult struct {
	Operation string `json:"operation"`
	// Result is the answer of NewsMAN.
	Result any `json:"result"`
}

// DryRun is the answer of newsman_write for a dry run: the request that would be sent.
type DryRun struct {
	DryRun       bool           `json:"dry_run"`
	Sent         bool           `json:"sent"`
	Operation    string         `json:"operation"`
	Effect       newsman.Risk   `json:"effect"`
	NeedsConfirm bool           `json:"needs_confirm"`
	Params       newsman.Params `json:"params"`
}

const sizeNote = "The list was cut to fit about 60,000 characters in one result." +
	" Narrow the call (a filter, a date, a smaller page) or read the rest page by page with the" +
	" paging parameters of the operation."

func (t *Tools) listOperations(args map[string]any) (OperationList, error) {
	namespace := text(args["namespace"])
	search := strings.ToLower(text(args["search"]))
	effect := newsman.Risk(text(args["effect"]))
	if namespace != "" && !slices.Contains(newsman.Namespaces(), namespace) {
		return OperationList{}, refuse(`Unknown namespace "%s". The namespaces: %s.`, namespace, strings.Join(newsman.Namespaces(), ", "))
	}

	found := []ListedOperation{}
	for _, id := range newsman.Operations() {
		if !t.Offers(id) || (namespace != "" && !strings.HasPrefix(id, namespace+".")) {
			continue
		}
		risk := newsman.OperationRisk(id)
		if effect != "" && effect != risk {
			continue
		}
		summary := reference.Summary(id)
		if search != "" && !strings.Contains(strings.ToLower(id+" "+summary), search) {
			continue
		}
		found = append(found, ListedOperation{Operation: id, Effect: risk, Summary: summary})
	}
	return OperationList{Count: len(found), Operations: found}, nil
}

func (t *Tools) describeOperation(args map[string]any) (OperationDescription, error) {
	operation, err := t.operation(args)
	if err != nil {
		return OperationDescription{}, err
	}
	info, _ := reference.Describe(operation)

	callWith := "not available: this server is read-only"
	if info.Effect == newsman.RiskRead {
		callWith = ToolRead
	} else if t.allowWrites {
		callWith = ToolWrite
	}
	return OperationDescription{
		Operation:    operation,
		Effect:       info.Effect,
		CallWith:     callWith,
		NeedsConfirm: needsConfirm(info.Effect),
		Summary:      info.Summary,
		Description:  info.Description,
		Notes:        info.Notes,
		Params:       info.Params,
		Returns:      info.Returns,
		Errors:       info.Errors,
		RateLimit:    info.RateLimit,
		Paged:        info.Paging != nil,
		Deprecated:   info.Deprecated,
	}, nil
}

func (t *Tools) read(ctx context.Context, args map[string]any) (any, error) {
	operation, err := t.operation(args)
	if err != nil {
		return nil, err
	}
	if risk := newsman.OperationRisk(operation); risk != newsman.RiskRead {
		where := " This server is read-only."
		if t.allowWrites {
			where = " Use newsman_write."
		}
		return nil, refuse(`%s changes data (effect "%s"), so newsman_read does not run it.%s`, operation, risk, where)
	}
	params, err := t.params(operation, args)
	if err != nil {
		return nil, err
	}
	maxItems := maxItemsOf(args["max_items"])

	if args["all"] == true {
		paging, ok := newsman.PagingInfo(operation)
		if !ok {
			return nil, refuse(`%s is not a paged operation: call it without "all".`, operation)
		}
		// One item more than asked is requested per page, so a single call can tell whether
		// there is more.
		size := max(paging.MinSize, min(paging.MaxSize, maxItems+1))
		items := []any{}
		more := false
		for row, err := range t.client.Paginate(ctx, operation, params, newsman.PageSize(size)) {
			if err != nil {
				return nil, err
			}
			if len(items) >= maxItems {
				more = true
				break
			}
			items = append(items, decodeAnswer(row.Raw()))
		}
		if fit := fitting(items); len(fit) < len(items) {
			yes := true
			return CutList{Items: fit, Returned: len(fit), MoreAvailable: &yes, Note: sizeNote}, nil
		}
		return CutList{Items: items, Returned: len(items), MoreAvailable: &more}, nil
	}

	result, err := t.client.Call(ctx, operation, params)
	if err != nil {
		return nil, err
	}
	answer := decodeAnswer(result.Raw())
	list, isList := answer.([]any)
	if !isList || len(list) == 0 {
		return answer, nil
	}
	items := list
	if len(items) > maxItems {
		items = items[:maxItems]
	}
	inAnswer := len(list)
	if fit := fitting(items); len(fit) < len(items) {
		return CutList{Items: fit, Returned: len(fit), InAnswer: &inAnswer, Note: sizeNote}, nil
	}
	if len(items) < len(list) {
		return CutList{
			Items: items, Returned: maxItems, InAnswer: &inAnswer,
			Note: "The list was cut to max_items. Raise max_items (up to 1000) or narrow the call.",
		}, nil
	}
	return answer, nil
}

func (t *Tools) write(ctx context.Context, args map[string]any) (any, error) {
	operation, err := t.operation(args)
	if err != nil {
		return nil, err
	}
	risk := newsman.OperationRisk(operation)
	if risk == newsman.RiskRead {
		return nil, refuse("%s only reads: use newsman_read.", operation)
	}
	// A flag that is not a real boolean ("true", 1) is refused: read loosely, a dry run would be
	// sent for real or a confirmation would be assumed.
	for _, flag := range []string{"dry_run", "confirm"} {
		if value, ok := args[flag]; ok {
			if _, isBool := value.(bool); !isBool {
				return nil, refuse(`"%s" must be the JSON value true or false, not %s. Nothing was sent.`, flag, jsonType(value))
			}
		}
	}

	params, err := t.params(operation, args)
	if err != nil {
		return nil, err
	}
	confirm := needsConfirm(risk)
	if args["dry_run"] == true {
		return DryRun{DryRun: true, Sent: false, Operation: operation, Effect: risk, NeedsConfirm: confirm, Params: params}, nil
	}
	if confirm && args["confirm"] != true {
		why := "it removes data, unsubscribes or cancels"
		if risk == newsman.RiskSend {
			why = "it makes NewsMAN send messages to people"
		}
		return nil, refuse(`Not run: %s has the effect "%s" (%s). Call again with "confirm": true only if the user asked for exactly this.`, operation, risk, why)
	}

	result, err := t.client.Call(ctx, operation, params)
	if err != nil {
		return nil, err
	}
	return WriteResult{Operation: operation, Result: decodeAnswer(result.Raw())}, nil
}

// operation is the operation of a tool call, known and offered.
func (t *Tools) operation(args map[string]any) (string, error) {
	operation, _ := args["operation"].(string)
	if operation == "" {
		return "", refuse(`Give the operation, as "namespace.method".`)
	}
	if _, known := newsman.OperationInfo(operation); !known {
		near := ""
		if n, ok := closestOperation(operation); ok {
			near = ` Did you mean "` + n + `"?`
		}
		return "", refuse(`Unknown operation "%s".%s Find operations with newsman_list_operations.`, operation, near)
	}
	if !t.Offers(operation) {
		return "", refuse("%s is not among the operations this server offers.", operation)
	}
	return operation, nil
}

// params checks the parameters of a call and fills the required ones that may be null.
func (t *Tools) params(operation string, args map[string]any) (newsman.Params, error) {
	var given map[string]any
	switch p := args["params"].(type) {
	case nil:
	case map[string]any:
		given = p
	case newsman.Params:
		given = p
	default:
		return nil, refuse(`"params" must be an object: {"name": value, ...}.`)
	}
	info, _ := newsman.OperationInfo(operation)
	types := make(map[string]string, len(info.Params))
	names := make([]string, len(info.Params))
	for i, p := range info.Params {
		types[p.Name] = p.Types
		names[i] = p.Name
	}

	// The names are checked in a fixed order, so the same call always gets the same message.
	given = clean(given)
	sorted := make([]string, 0, len(given))
	for name := range given {
		sorted = append(sorted, name)
	}
	slices.Sort(sorted)
	params := make(newsman.Params, len(given))
	for _, name := range sorted {
		if _, ok := types[name]; !ok {
			list := "none"
			if len(names) > 0 {
				list = strings.Join(names, ", ")
			}
			return nil, refuse(`%s has no parameter "%s". Its parameters: %s.`, operation, name, list)
		}
		params[name] = given[name]
	}

	var missing []string
	for _, p := range info.Params {
		if !p.Required {
			continue
		}
		if _, ok := params[p.Name]; ok {
			continue
		}
		if slices.Contains(strings.Split(p.Types, "|"), "null") {
			params[p.Name] = nil
		} else {
			missing = append(missing, p.Name)
		}
	}
	if len(missing) > 0 {
		return nil, refuse("%s needs: %s. See newsman_describe_operation.", operation, strings.Join(missing, ", "))
	}
	return params, nil
}

func clean(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

func needsConfirm(risk newsman.Risk) bool {
	return risk == newsman.RiskSend || risk == newsman.RiskDelete
}

// fitting is the first items of a list that fit the size an agent's client takes in one
// result. At least one item is given, whatever its size.
func fitting(items []any) []any {
	size := 0
	for i, item := range items {
		size += len(jsonText(item)) + 1
		if size > MaxResultBytes && i > 0 {
			return items[:i]
		}
	}
	return items
}

func closestOperation(operation string) (string, bool) {
	if len([]rune(operation)) > 255 {
		return "", false
	}
	best, bestDistance := "", 4
	lower := strings.ToLower(operation)
	for _, id := range newsman.Operations() {
		if d := levenshtein(lower, strings.ToLower(id)); d < bestDistance {
			best, bestDistance = id, d
		}
	}
	return best, best != ""
}
