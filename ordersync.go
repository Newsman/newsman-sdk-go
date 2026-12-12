package newsman

import (
	"bytes"
	"context"
	"encoding/json"
	"iter"
	"strconv"
)

// The number of orders OrderSync sends in one call.
const (
	// MaxOrdersPerCall is the most orders NewsMAN accepts in one call.
	MaxOrdersPerCall = 5000
	// DefaultOrdersPerCall is what OrderSync sends in one call unless told otherwise.
	DefaultOrdersPerCall = 1000
)

// OrderSaveResult is what NewsMAN answered for one order of remarketing.saveOrders.
type OrderSaveResult struct {
	// Saved is true when the order was saved.
	Saved bool `json:"saved"`
	// Errors say why the order was not saved; empty when it was.
	Errors []string `json:"errors"`
}

// OrderSync sends any number of orders to NewsMAN remarketing, in calls of a bounded size.
//
//	sync, err := newsman.NewOrderSync(client)
//	id, saved, err := sync.SaveOrder(ctx, 1000, order)            // one order, now
//	results, err := sync.SaveOrders(ctx, 1000, slices.Values(orders)) // any number
//
// NewsMAN accepts up to 5000 orders per call and saves them in the background. An OrderSync is
// safe for use by many goroutines at once.
type OrderSync struct {
	client        *Client
	ordersPerCall int
}

// OrderSyncOption changes a setting of NewOrderSync.
type OrderSyncOption func(*OrderSync)

// WithOrdersPerCall sets the most orders sent in one API call: between 1 and MaxOrdersPerCall
// (default DefaultOrdersPerCall).
func WithOrdersPerCall(n int) OrderSyncOption {
	return func(s *OrderSync) { s.ordersPerCall = n }
}

// NewOrderSync makes an OrderSync that sends with the client. It returns an
// *InvalidArgumentError when the client is nil or the number of orders per call is outside what
// NewsMAN accepts.
func NewOrderSync(client *Client, opts ...OrderSyncOption) (*OrderSync, error) {
	if client == nil {
		return nil, invalidArgument("OrderSync needs a client.")
	}
	s := &OrderSync{client: client, ordersPerCall: DefaultOrdersPerCall}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	if s.ordersPerCall < 1 || s.ordersPerCall > MaxOrdersPerCall {
		return nil, invalidArgument("Orders per call must be between 1 and %d.", MaxOrdersPerCall)
	}
	return s, nil
}

// OrdersPerCall is the most orders sent in one API call.
func (s *OrderSync) OrdersPerCall() int { return s.ordersPerCall }

// SaveOrder saves one order right away (remarketing.saveOrder), its products sent apart from
// its details.
//
//	id, saved, err := sync.SaveOrder(ctx, 1000, order)
//
// listID is the list linked to the website. It returns the NewsMAN id of the saved purchase
// ("already_saved" when the same order was received in the last hour) and true when the order
// was queued; "" and false when it could not be. It returns an *InvalidArgumentError when the
// order cannot be written (nothing is sent), and the errors of the client when the call fails.
func (s *OrderSync) SaveOrder(ctx context.Context, listID any, order Order) (string, bool, error) {
	details, err := orderJSON(order, false)
	if err != nil {
		return "", false, err
	}
	products, err := orderProducts(order.Products)
	if err != nil {
		return "", false, err
	}
	answer, err := s.client.call(ctx, "remarketing.saveOrder", Params{
		"list_id": listID, "order_details": details, "order_products": products,
	})
	if err != nil {
		return "", false, err
	}
	if text, ok := answer.Value().(string); ok {
		return text, text != "", nil
	}
	return "", truthy(answer.Value()), nil
}

// SaveOrders saves any number of orders, in the background on NewsMAN's side
// (remarketing.saveOrders). The orders are read one at a time and sent in several calls when
// they are more than fit in one, so an iterator over a database cursor of any length can be
// given; for a slice use slices.Values(orders).
//
//	results, err := sync.SaveOrders(ctx, 1000, slices.Values(orders))
//	for orderNo, result := range results {
//		if !result.Saved { ... }
//	}
//
// listID is the list linked to the website. It returns order_no => result; NewsMAN leaves out
// an order whose order_no it does not accept. When an order cannot be written
// (*InvalidArgumentError) or a call fails, it stops and returns the error with the results of
// the calls made before: those orders are already queued.
func (s *OrderSync) SaveOrders(ctx context.Context, listID any, orders iter.Seq[Order]) (map[string]OrderSaveResult, error) {
	results := map[string]OrderSaveResult{}
	if orders == nil {
		return results, nil
	}
	var batch []json.RawMessage
	var failure error
	for order := range orders {
		raw, err := orderJSON(order, true)
		if err != nil {
			failure = err
			break
		}
		batch = append(batch, raw)
		if len(batch) >= s.ordersPerCall {
			if failure = s.send(ctx, listID, batch, results); failure != nil {
				break
			}
			batch = nil
		}
	}
	if failure == nil && len(batch) > 0 {
		failure = s.send(ctx, listID, batch, results)
	}
	return results, failure
}

// send is one call; what NewsMAN answers for each order is added to results.
func (s *OrderSync) send(ctx context.Context, listID any, batch []json.RawMessage, results map[string]OrderSaveResult) error {
	answer, err := s.client.call(ctx, "remarketing.saveOrders", Params{"list_id": listID, "orders": batch})
	if err != nil {
		return err
	}
	raw := bytes.TrimSpace(answer.raw)
	if len(raw) == 0 {
		return nil
	}
	switch raw[0] {
	case '{':
		var entries map[string]json.RawMessage
		if json.Unmarshal(raw, &entries) == nil {
			for orderNo, entry := range entries {
				results[orderNo] = orderSaveResult(entry)
			}
		}
	case '[':
		// Orders numbered 0, 1, 2, ... come back as a list: the position is the order number.
		var entries []json.RawMessage
		if json.Unmarshal(raw, &entries) == nil {
			for i, entry := range entries {
				results[strconv.Itoa(i)] = orderSaveResult(entry)
			}
		}
	}
	return nil
}

func orderSaveResult(entry json.RawMessage) OrderSaveResult {
	value := Result{raw: entry}.Value()
	m, ok := value.(map[string]any)
	if !ok {
		return OrderSaveResult{Saved: truthy(value), Errors: []string{}}
	}
	r := OrderSaveResult{Saved: truthy(m["saved"]), Errors: []string{}}
	if list, ok := m["errors"].([]any); ok {
		for _, e := range list {
			if text, ok := scalarText(e); ok {
				r.Errors = append(r.Errors, text)
			}
		}
	}
	return r
}

// truthy reads a value of an answer as yes or no: true, a number other than 0, the text "true"
// or "1", a list or an object that is not empty.
func truthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case json.Number:
		f, err := x.Float64()
		return err == nil && f != 0
	case string:
		return x == "true" || x == "1"
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	return false
}
