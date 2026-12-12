package newsman

import (
	"regexp"
	"sort"
	"strings"
)

// RateLimit is the rate limit a call counts against. Operations that share a limit have the same
// Bucket ("account" for the limit of all operations together).
type RateLimit struct {
	Bucket  string
	Calls   int
	Seconds int
}

// Risk is what kind of effect an operation has.
type Risk string

// The values of Risk.
const (
	RiskRead    Risk = "read"    // it only reads data
	RiskWrite   Risk = "write"   // it creates or changes data
	RiskSend    Risk = "send"    // it makes NewsMAN send messages to people
	RiskDelete  Risk = "delete"  // it removes data, unsubscribes or anonymises people, cancels a send
	RiskUnknown Risk = "unknown" // it is not in the registry
)

// OperationParam is one parameter of an operation.
type OperationParam struct {
	// Name is the API name, for example "list_id".
	Name string
	// Types are the JSON types the API accepts, joined by "|", for example "integer|string".
	Types string
	// Required is true when NewsMAN requires the parameter (it may still accept null: see
	// Types).
	Required bool
}

// Operation describes one API operation.
type Operation struct {
	// ID is the API name, "namespace.method".
	ID string
	// HTTPMethod is the documented HTTP verb, "GET" or "POST".
	HTTPMethod string
	// GoName is the method on the client, for example "Subscriber.SaveSubscribe".
	GoName string
	// Params are the parameters, required ones first.
	Params []OperationParam
	// CSV is true when the operation can answer with CSV text (CallCSV, the ...CSV method).
	CSV bool
	// Risk is what kind of effect the operation has.
	Risk Risk
	// RateLimit is the limit a call counts against, nil when it counts against none.
	RateLimit *RateLimit
}

type paramEntry struct{ name, types string }

type opEntry struct {
	http, goName string
	csv          bool
	params       []paramEntry
	required     int
	rate         *RateLimit
	rateExempt   bool
}

// Operations whose name does not tell what they do.
var riskByHand = map[string]Risk{
	// Picking the winner sends it to the rest of the audience.
	"abtest.setWinner": RiskSend,
	// Switching a workflow on makes it send.
	"automation.setWorkflowStatus": RiskSend,
	// Replaces the webhook the list has.
	"webhook.setListWebhook": RiskDelete,
}

var (
	deleteStart  = regexp.MustCompile(`^(delete|remove|clear|cancel|replace|mass|anonymi[sz]e)`)
	deleteInside = regexp.MustCompile(`(Delete|Remove|Unsubscribe|Anonymi[sz]e)`)
	sendStart    = regexp.MustCompile(`^(send|messageSend|confirm|schedule|resume|restart|initSubscribe)`)
)

// Operations lists every operation id, sorted.
func Operations() []string {
	ids := make([]string, 0, len(registry))
	for id := range registry {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Namespaces lists every API namespace, sorted.
func Namespaces() []string {
	seen := map[string]bool{}
	var out []string
	for _, id := range Operations() {
		ns, _, _ := strings.Cut(id, ".")
		if !seen[ns] {
			seen[ns] = true
			out = append(out, ns)
		}
	}
	return out
}

// OperationInfo describes an operation; false when the registry does not know it.
func OperationInfo(id string) (Operation, bool) {
	e := registry[id]
	if e == nil {
		return Operation{}, false
	}
	op := Operation{ID: id, HTTPMethod: e.http, GoName: e.goName, CSV: e.csv, Risk: OperationRisk(id), RateLimit: OperationRateLimit(id)}
	for i, p := range e.params {
		op.Params = append(op.Params, OperationParam{Name: p.name, Types: p.types, Required: i < e.required})
	}
	return op, true
}

// IsRead is true when the operation only reads data (it is documented as GET).
func IsRead(id string) bool {
	e := registry[id]
	return e != nil && e.http == "GET"
}

// OperationRisk is what kind of effect the operation has. It is worked out from the documented
// HTTP verb and from the name of the method, so treat it as a guide, not as a guarantee. The
// command line tool and the MCP server use it to refuse writes in read-only mode and to ask
// before an operation that sends or deletes.
func OperationRisk(id string) Risk {
	e := registry[id]
	if e == nil {
		return RiskUnknown
	}
	if r, ok := riskByHand[id]; ok {
		return r
	}
	ns, method, _ := strings.Cut(id, ".")
	switch {
	case e.http == "GET" || strings.HasPrefix(method, "get"):
		return RiskRead
	case deleteStart.MatchString(method) || deleteInside.MatchString(method):
		return RiskDelete
	case ns != "import" && sendStart.MatchString(method):
		return RiskSend
	}
	return RiskWrite
}

// OperationRateLimit is the rate limit a call counts against, or nil when it counts against
// none. An operation without its own limit, known or not, counts against the account limit.
func OperationRateLimit(id string) *RateLimit {
	e := registry[id]
	if e != nil && e.rateExempt {
		return nil
	}
	if e != nil && e.rate != nil {
		r := *e.rate
		return &r
	}
	r := accountRateLimit
	return &r
}
