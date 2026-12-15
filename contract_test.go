package newsman

// The same requests as the PHP, Node.js, Python and Ruby SDKs, for the same input.
// testdata/contract/php-sdk.json is written by tools/export-contract.php of the PHP SDK.

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
)

func TestTheContractIsAboutTheOperationsThisSDKKnows(t *testing.T) {
	c := loadContract(t)
	var ids []string
	for id := range c.Operations {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	if !reflect.DeepEqual(ids, Operations()) || len(ids) != 218 {
		t.Fatalf("operations differ: %d in the contract, %d here", len(ids), len(Operations()))
	}
	if c.MaxQueryStringLength != maxQueryStringLength {
		t.Fatalf("max query string length %d, want %d", maxQueryStringLength, c.MaxQueryStringLength)
	}
}

func TestWhatIsKnownOfAnOperation(t *testing.T) {
	for id, known := range loadContract(t).Operations {
		op, ok := OperationInfo(id)
		if !ok {
			t.Errorf("%s: unknown", id)
			continue
		}
		if op.HTTPMethod != known.HTTP {
			t.Errorf("%s: http %s, want %s", id, op.HTTPMethod, known.HTTP)
		}
		if string(op.Risk) != known.Risk {
			t.Errorf("%s: risk %s, want %s", id, op.Risk, known.Risk)
		}
		var required, names []string
		types := map[string]string{}
		for _, p := range op.Params {
			if p.Required {
				required = append(required, p.Name)
			}
			names = append(names, p.Name)
			types[p.Name] = p.Types
		}
		if len(required) == 0 {
			required = []string{}
		}
		if !reflect.DeepEqual(required, known.Required) {
			t.Errorf("%s: required %v, want %v", id, required, known.Required)
		}
		if !reflect.DeepEqual(names, known.Types.keys) && !(len(names) == 0 && len(known.Types.keys) == 0) {
			t.Errorf("%s: params %v, want %v", id, names, known.Types.keys)
		}
		for _, name := range known.Types.keys {
			if types[name] != known.Types.values[name] {
				t.Errorf("%s: type of %s %q, want %q", id, name, types[name], known.Types.values[name])
			}
		}
		if !reflect.DeepEqual(op.RateLimit, known.RateLimit) {
			t.Errorf("%s: rate limit %+v, want %+v", id, op.RateLimit, known.RateLimit)
		}
		if op.CSV != known.CSV {
			t.Errorf("%s: csv %v, want %v", id, op.CSV, known.CSV)
		}
	}
}

func checkRequest(t *testing.T, name string, c contractRequest) {
	t.Helper()
	opts := []Option{}
	if !c.TextProtection {
		opts = append(opts, WithoutTextProtection())
	}
	client, api := newTestClient(t, opts...)
	if c.CSV {
		api.replyCSV("a\n")
		_, err := client.CallCSV(context.Background(), c.Operation, decodeParams(t, c.Params))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	} else if _, err := client.Call(context.Background(), c.Operation, decodeParams(t, c.Params)); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	compareRequest(t, name, api.last(), c)
}

func compareRequest(t *testing.T, name string, got *HTTPRequest, c contractRequest) {
	t.Helper()
	if got.Method != c.Method {
		t.Errorf("%s: method %s, want %s", name, got.Method, c.Method)
	}
	if got.URL != c.URL {
		t.Errorf("%s: url\n got %s\nwant %s", name, got.URL, c.URL)
	}
	switch {
	case c.Body == nil && got.Body != nil:
		t.Errorf("%s: body %s, want none", name, got.Body)
	case c.Body != nil && string(got.Body) != *c.Body:
		t.Errorf("%s: body\n got %s\nwant %s", name, got.Body, *c.Body)
	}
	if got.Header.Get("Accept") != c.Accept {
		t.Errorf("%s: accept %q, want %q", name, got.Header.Get("Accept"), c.Accept)
	}
	ct := got.Header.Get("Content-Type")
	if (c.ContentType == nil && ct != "") || (c.ContentType != nil && ct != *c.ContentType) {
		t.Errorf("%s: content type %q, want %v", name, ct, c.ContentType)
	}
	if got.Header.Get("Authorization") != "Bearer "+testToken {
		t.Errorf("%s: authorization header missing", name)
	}
}

func TestTheRequestOfTheDocumentedExample(t *testing.T) {
	for id, known := range loadContract(t).Operations {
		checkRequest(t, id, known.Request)
	}
}

func TestARequestBuiltFromChosenInput(t *testing.T) {
	for i, c := range loadContract(t).Requests {
		checkRequest(t, fmt.Sprintf("requests[%d] %s", i, c.Operation), c)
	}
}

func TestTheErrorKindOfAnErrorEnvelope(t *testing.T) {
	kinds := map[string]ErrorKind{
		"ApiException": KindAPI, "RateLimitException": KindRateLimit,
		"AuthenticationException": KindAuthentication, "AccessDeniedException": KindAccessDenied,
		"MissingParameterException": KindMissingParameter, "UnknownOperationException": KindUnknownOperation,
		"ServerException": KindServer,
	}
	for _, c := range loadContract(t).Errors {
		want, ok := kinds[c.Class]
		if !ok {
			t.Fatalf("unknown class %s", c.Class)
		}
		e := NewAPIError(c.Message, c.Code, "list.all", 400)
		if e.Kind != want || e.Code != c.Code || e.Message != c.Message || e.Operation != "list.all" || e.Status != 400 {
			t.Errorf("%d %q: %+v, want kind %v", c.Code, c.Message, e, want)
		}
	}
}

// setField puts a value of a contract case into a field of a params struct.
func setField(t *testing.T, field reflect.Value, value any) {
	t.Helper()
	if setter, ok := field.Addr().Interface().(interface{ setForTest(any) error }); ok {
		if err := setter.setForTest(value); err != nil {
			t.Fatal(err)
		}
		return
	}
	v, err := convertForTest(field.Type(), value)
	if err != nil {
		t.Fatal(err)
	}
	field.Set(v)
}

func (o *Opt[T]) setForTest(value any) error {
	if value == nil {
		*o = Null[T]()
		return nil
	}
	v, err := convertForTest(reflect.TypeOf((*T)(nil)).Elem(), value)
	if err != nil {
		return err
	}
	*o = Value(v.Interface().(T))
	return nil
}

func convertForTest(typ reflect.Type, value any) (reflect.Value, error) {
	if typ.Kind() == reflect.Interface {
		if value == nil {
			return reflect.Zero(typ), nil
		}
		return reflect.ValueOf(value), nil
	}
	switch typ.Kind() {
	case reflect.Int:
		n, ok := value.(json.Number)
		if !ok {
			return reflect.Value{}, fmt.Errorf("want a number, got %T", value)
		}
		i, err := strconv.Atoi(n.String())
		return reflect.ValueOf(i), err
	case reflect.Float64:
		n, ok := value.(json.Number)
		if !ok {
			return reflect.Value{}, fmt.Errorf("want a number, got %T", value)
		}
		f, err := n.Float64()
		return reflect.ValueOf(f), err
	}
	v := reflect.ValueOf(value)
	if !v.Type().AssignableTo(typ) {
		return reflect.Value{}, fmt.Errorf("cannot put %T into %s", value, typ)
	}
	return v, nil
}

// callGenerated calls the generated method of an operation with the params of a case.
func callGenerated(t *testing.T, client *Client, id string, params Params, csv bool) {
	t.Helper()
	op, _ := OperationInfo(id)
	nsName, methodName, _ := strings.Cut(op.GoName, ".")
	if csv {
		methodName += "CSV"
	}
	ns := reflect.ValueOf(client).Elem().FieldByName(nsName)
	method := ns.MethodByName(methodName)
	if !method.IsValid() {
		t.Fatalf("%s: no method %s.%s", id, nsName, methodName)
	}
	args := []reflect.Value{reflect.ValueOf(context.Background())}
	if method.Type().NumIn() == 2 {
		p := reflect.New(method.Type().In(1)).Elem()
		byTag := map[string]reflect.Value{}
		for i := 0; i < p.NumField(); i++ {
			byTag[p.Type().Field(i).Tag.Get("newsman")] = p.Field(i)
		}
		for name, value := range params {
			field, ok := byTag[name]
			if !ok {
				t.Fatalf("%s: no field for %s", id, name)
			}
			setField(t, field, value)
		}
		args = append(args, p)
	}
	out := method.Call(args)
	if err, _ := out[1].Interface().(error); err != nil {
		t.Fatalf("%s: %v", id, err)
	}
}

func TestTheGeneratedMethodSendsTheSameRequest(t *testing.T) {
	for id, known := range loadContract(t).Operations {
		t.Run(id, func(t *testing.T) {
			if id == "whatsapp.sendMpmTemplate" {
				// The example of the PHP SDK gives the text "value-11" to abonat_id, which the
				// spec types as an integer: an Opt[int] cannot hold it. Sent through Call, it is
				// checked by TestTheRequestOfTheDocumentedExample.
				t.Skip("example value does not fit the Go type")
			}
			client, api := newTestClient(t)
			callGenerated(t, client, id, decodeParams(t, known.Request.Params), false)
			compareRequest(t, id, api.last(), known.Request)
		})
	}
}

func TestTheGeneratedCSVMethod(t *testing.T) {
	n := 0
	for id, known := range loadContract(t).Operations {
		if !known.CSV {
			continue
		}
		n++
		client, api := newTestClient(t)
		api.replyCSV("a,b\n1,2\n")
		callGenerated(t, client, id, decodeParams(t, known.Request.Params), true)
		got := api.last()
		u, _, _ := strings.Cut(got.URL, "?")
		if !strings.HasSuffix(u, ".csv") || got.Header.Get("Accept") != "text/csv, application/json" {
			t.Errorf("%s: %s %s", id, got.URL, got.Header.Get("Accept"))
		}
	}
	if n != 3 {
		t.Fatalf("%d CSV operations, want 3", n)
	}
}

func TestThePagingOfEveryOperation(t *testing.T) {
	for id, known := range loadContract(t).Operations {
		got, ok := PagingInfo(id)
		if known.Paging == nil {
			if ok {
				t.Errorf("%s: pages here, not in the contract", id)
			}
			continue
		}
		items := ""
		if known.Paging.ItemsKey != nil {
			items = *known.Paging.ItemsKey
		}
		want := Paging{PagingStyle(known.Paging.Style), known.Paging.PositionParam, known.Paging.SizeParam, known.Paging.First,
			known.Paging.DefaultSize, known.Paging.MinSize, known.Paging.MaxSize, items}
		if !ok || got != want {
			t.Errorf("%s: %+v, want %+v", id, got, want)
		}
	}
}
