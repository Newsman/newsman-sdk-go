package newsman

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// maxQueryStringLength: a GET operation whose query string would be longer is sent as POST with
// a JSON body, which NewsMAN accepts for every GET operation.
const maxQueryStringLength = 4096

var operationPattern = regexp.MustCompile(`^([a-z][a-z0-9]*)\.([A-Za-z][A-Za-z0-9_]*)$`)

// buildRequest is what a call sends, without the network.
func (c *Client) buildRequest(operation string, given Params, csv bool) (*HTTPRequest, error) {
	m := operationPattern.FindStringSubmatch(operation)
	if m == nil {
		return nil, invalidArgument(`The operation must be "namespace.method", for example "subscriber.saveSubscribe".`)
	}
	for name := range given {
		if name == "" {
			return nil, invalidArgument("The parameters of %s must be a map of parameter name => value.", operation)
		}
	}
	params := make(Params, len(given)+2)
	for k, v := range given {
		params[k] = v
	}

	// NewsMAN requires some parameters even when they are null.
	types := map[string]string{}
	entry := registry[operation]
	if entry != nil {
		for i, p := range entry.params {
			types[p.name] = p.types
			if i < entry.required {
				if _, ok := params[p.name]; !ok && hasType(p.types, "null") {
					params[p.name] = nil
				}
			}
		}
	}

	ordered := orderParams(operation, params)
	if c.cfg.textProtection {
		var err error
		if ordered, err = protectText(ordered, types); err != nil {
			return nil, err
		}
	}

	u := c.cfg.endpoint + m[1] + "/" + m[2]
	accept := "application/json"
	if csv {
		u += ".csv"
		accept = "text/csv, application/json"
	}
	header := http.Header{
		"Authorization": {"Bearer " + string(c.cfg.token)},
		"Accept":        {accept},
		"User-Agent":    {c.UserAgent()},
	}

	if entry != nil && entry.http == "GET" {
		query, err := toQueryString(ordered)
		if err != nil {
			return nil, err
		}
		if len(query) <= maxQueryStringLength {
			if query != "" {
				u += "?" + query
			}
			return &HTTPRequest{Method: "GET", URL: u, Header: header}, nil
		}
	}

	body, err := toJSONObject(ordered)
	if err != nil {
		return nil, err
	}
	header.Set("Content-Type", "application/json")
	return &HTTPRequest{Method: "POST", URL: u, Header: header, Body: body}, nil
}

func hasType(types, name string) bool {
	for _, t := range strings.Split(types, "|") {
		if t == name {
			return true
		}
	}
	return false
}

// decodeResponse checks a JSON answer and returns its bytes.
func decodeResponse(operation string, resp *HTTPResponse) ([]byte, error) {
	data, ok := decodeJSON(resp.Body)
	if !ok {
		return nil, &InvalidResponseError{
			Message:   fmt.Sprintf("NewsMAN answered %s with HTTP %d and a body that is not JSON.", operation, resp.Status),
			Operation: operation, Status: resp.Status, BodyExcerpt: excerpt(resp.Body),
		}
	}
	if err := errorFromEnvelope(operation, resp.Status, data); err != nil {
		return nil, err
	}
	if resp.Status != 200 {
		return nil, &InvalidResponseError{
			Message:   fmt.Sprintf("NewsMAN answered %s with HTTP %d and no error envelope.", operation, resp.Status),
			Operation: operation, Status: resp.Status, BodyExcerpt: excerpt(resp.Body),
		}
	}
	return bytes.TrimSpace(resp.Body), nil
}

// readCSVResponse: a CSV call answers HTTP 200 with the file; errors still come as the JSON
// envelope.
func readCSVResponse(operation string, resp *HTTPResponse) ([]byte, error) {
	if resp.Status == 200 && !strings.Contains(strings.ToLower(resp.ContentType()), "json") {
		return resp.Body, nil
	}
	if data, ok := decodeJSON(resp.Body); ok {
		if err := errorFromEnvelope(operation, resp.Status, data); err != nil {
			return nil, err
		}
	}
	return nil, &InvalidResponseError{
		Message:   fmt.Sprintf("NewsMAN answered %s with HTTP %d and no CSV.", operation, resp.Status),
		Operation: operation, Status: resp.Status, BodyExcerpt: excerpt(resp.Body),
	}
}

func decodeJSON(body []byte) (any, bool) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	// Nothing but white space may follow the value.
	if _, err := dec.Token(); err == nil || dec.More() {
		return nil, false
	}
	return v, true
}

var leadingInt = regexp.MustCompile(`^\s*([+-]?[0-9]+)`)

func errorFromEnvelope(operation string, status int, data any) error {
	m, ok := data.(map[string]any)
	if !ok || m["err"] != true {
		return nil
	}
	code, okCode := scalarText(m["code"])
	message, okMessage := scalarText(m["message"])
	if !okCode || !okMessage {
		return nil
	}
	n := 0
	if found := leadingInt.FindStringSubmatch(code); found != nil {
		if v, err := strconv.Atoi(found[1]); err == nil {
			n = v
		}
	}
	return NewAPIError(message, n, operation, status)
}

// isRetryable: a failure is tried again only when repeating the call cannot do a thing twice.
func isRetryable(operation string, err error) bool {
	read := IsRead(operation)
	var te *TransportError
	var ae *APIError
	var ie *InvalidResponseError
	switch {
	case errors.As(err, &te):
		return te.Code != "CANCELED" && (read || te.ConnectionFailed)
	case errors.As(err, &ae):
		return read && ae.Kind == KindServer
	case errors.As(err, &ie):
		return read && ie.Status >= 500
	}
	return false
}

// execute is one API call, with the rate limiter and the retries around it.
func (c *Client) execute(ctx context.Context, operation string, params Params, csv bool) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := c.buildRequest(operation, params, csv)
	if err != nil {
		return nil, err
	}
	retries := 0
	waitedOnRateLimit := false
	for {
		if c.cfg.rateLimiter != nil {
			if err := c.cfg.rateLimiter.Acquire(ctx, operation); err != nil {
				return nil, err
			}
		}
		body, err := c.attempt(ctx, operation, req, csv)
		if err == nil {
			return body, nil
		}
		if ctx.Err() != nil {
			return nil, err
		}

		var delay time.Duration
		var ae *APIError
		if errors.As(err, &ae) && ae.Kind == KindRateLimit {
			if waitedOnRateLimit || !c.cfg.waitOnRateLimit || ae.IsMethodLimit() || ae.IsClientSide() {
				return nil, err
			}
			waitedOnRateLimit = true
			delay = rateLimitWait
		} else if retries < c.cfg.maxRetries && isRetryable(operation, err) {
			base := c.cfg.retryDelay << retries
			random := rand.Float64
			if c.cfg.random != nil {
				random = c.cfg.random
			}
			// Spreads the retries of many clients apart.
			delay = base + time.Duration(float64(base)*random()*0.25)
			retries++
		} else {
			return nil, err
		}

		c.cfg.logger.LogAttrs(ctx, slog.LevelInfo,
			fmt.Sprintf("NewsMAN API call %s is tried again in %d ms", operation, delay.Milliseconds()),
			slog.String("operation", operation), slog.Int64("delay_ms", delay.Milliseconds()), slog.Int("retry", retries))
		if err := c.cfg.sleep(ctx, delay); err != nil {
			return nil, err
		}
	}
}

// attempt is one try. The log never holds the token, the parameters or the response body.
func (c *Client) attempt(ctx context.Context, operation string, req *HTTPRequest, csv bool) ([]byte, error) {
	started := time.Now()
	attrs := []slog.Attr{slog.String("operation", operation), slog.String("http_method", req.Method)}
	log := func(level slog.Level, message string, more ...slog.Attr) {
		all := append(append([]slog.Attr{}, attrs...), more...)
		all = append(all, slog.Int64("duration_ms", time.Since(started).Milliseconds()))
		c.cfg.logger.LogAttrs(ctx, level, message, all...)
	}

	resp, err := c.cfg.transport.Do(ctx, req, c.cfg.timeout)
	if err != nil {
		var te *TransportError
		if !errors.As(err, &te) {
			err = &TransportError{Message: err.Error(), Err: err}
			te = err.(*TransportError)
		}
		log(slog.LevelError, fmt.Sprintf("NewsMAN API call %s got no response: %s", operation, te.Message), slog.String("error", te.Message))
		return nil, err
	}
	if resp.Header == nil {
		resp.Header = http.Header{}
	}
	attrs = append(attrs, slog.Int("http_status", resp.Status))

	var body []byte
	if csv {
		body, err = readCSVResponse(operation, resp)
	} else {
		body, err = decodeResponse(operation, resp)
	}
	if err != nil {
		var ae *APIError
		if errors.As(err, &ae) {
			log(slog.LevelWarn, fmt.Sprintf("NewsMAN API call %s failed with code %d: %s", operation, ae.Code, ae.Message),
				slog.Int("error_code", ae.Code), slog.String("error", ae.Message))
		} else {
			log(slog.LevelError, fmt.Sprintf("NewsMAN API call %s returned an unexpected response: %s", operation, err),
				slog.String("error", err.Error()))
		}
		return nil, err
	}
	log(slog.LevelDebug, fmt.Sprintf("NewsMAN API call %s succeeded", operation))
	return body, nil
}
