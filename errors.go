package newsman

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// API error codes that mean the same on every operation.
const (
	CodeRateLimit                  = 15
	CodeInvalidAuthorizationHeader = 21
	CodeForbidden                  = 403
	CodeNotFound                   = 404
	CodeMissingParam               = 407
	CodeInternalError              = 500
	CodeNoSuchUser                 = 501
)

// Sentinel errors, for errors.Is. An *APIError matches the one of its kind:
//
//	if errors.Is(err, newsman.ErrRateLimit) { ... }
var (
	// ErrRateLimit: code 15, the account-wide limit or the limit of the operation was hit.
	ErrRateLimit = errors.New("newsman: rate limit exceeded")
	// ErrAuthentication: the token is wrong, unknown, or not "<user_id>-<api_key>".
	ErrAuthentication = errors.New("newsman: authentication failed")
	// ErrAccessDenied: the API key is a limited one and may not call this operation.
	ErrAccessDenied = errors.New("newsman: operation not allowed for this API key")
	// ErrMissingParameter: code 407, a required parameter was not sent.
	ErrMissingParameter = errors.New("newsman: missing required parameter")
	// ErrUnknownOperation: NewsMAN does not know the namespace or the method.
	ErrUnknownOperation = errors.New("newsman: unknown operation")
	// ErrServer: code 500, NewsMAN reported an internal error.
	ErrServer = errors.New("newsman: server error")
)

// ErrorKind tells the kinds of *APIError apart.
type ErrorKind int

// The kinds of *APIError.
const (
	KindAPI ErrorKind = iota
	KindRateLimit
	KindAuthentication
	KindAccessDenied
	KindMissingParameter
	KindUnknownOperation
	KindServer
)

// APIError means NewsMAN refused the call and returned its error envelope
// {"err": true, "message": ..., "code": ...}.
//
// The code is an API code, not an HTTP status: NewsMAN answers HTTP 400 for every error. The
// same number can mean different things on different operations, so read the code together
// with the operation.
type APIError struct {
	// Message is the message of the envelope.
	Message string
	// Code is the API error code of the envelope.
	Code int
	// Operation is the operation that failed, for example "subscriber.saveSubscribe".
	Operation string
	// Status is the HTTP status of the answer (400 for almost every error); 0 when the SDK's
	// own rate limiter refused the call before it was sent.
	Status int
	// Kind is the kind of error, worked out from the code and the message.
	Kind ErrorKind
}

func (e *APIError) Error() string {
	return fmt.Sprintf("newsman: %s failed with code %d: %s", e.Operation, e.Code, e.Message)
}

// Is makes errors.Is(err, ErrRateLimit) and the other sentinels work.
func (e *APIError) Is(target error) bool {
	switch target {
	case ErrRateLimit:
		return e.Kind == KindRateLimit
	case ErrAuthentication:
		return e.Kind == KindAuthentication
	case ErrAccessDenied:
		return e.Kind == KindAccessDenied
	case ErrMissingParameter:
		return e.Kind == KindMissingParameter
	case ErrUnknownOperation:
		return e.Kind == KindUnknownOperation
	case ErrServer:
		return e.Kind == KindServer
	}
	return false
}

// IsMethodLimit is true when the limit of the called operation was hit, false for the account
// limit. Meaningful for KindRateLimit only.
func (e *APIError) IsMethodLimit() bool {
	return e.Kind == KindRateLimit && strings.Contains(strings.ToLower(e.Message), "for method")
}

// IsClientSide is true when the SDK's own rate limiter refused the call before it was sent.
func (e *APIError) IsClientSide() bool { return e.Kind == KindRateLimit && e.Status == 0 }

var missingParamName = regexp.MustCompile(`(?i)^Missing required param\s+(\S+)`)

// Parameter is the name of the missing parameter of a KindMissingParameter error, or "" when the
// message does not name it.
func (e *APIError) Parameter() string {
	if e.Kind != KindMissingParameter {
		return ""
	}
	if m := missingParamName.FindStringSubmatch(e.Message); m != nil {
		return m[1]
	}
	return ""
}

var (
	invalidKey   = regexp.MustCompile(`(?i)^Invalid API Key`)
	methodDenied = regexp.MustCompile(`(?i)^API method .+ not allowed for this key`)
	unknownOp    = regexp.MustCompile(`(?i)^Unknown (namespace|method)\b`)
	missingParam = regexp.MustCompile(`(?i)^Missing required param`)
	noSuchUser   = regexp.MustCompile(`(?i)^No such user found`)
)

// NewAPIError builds the most specific error for an error envelope. The account-level errors are
// told apart by code and message, because operations reuse some of their codes (403, 404, 501)
// with other meanings.
func NewAPIError(message string, code int, operation string, status int) *APIError {
	kind := KindAPI
	switch code {
	case CodeRateLimit:
		kind = KindRateLimit
	case CodeInvalidAuthorizationHeader:
		kind = KindAuthentication
	case CodeForbidden:
		if invalidKey.MatchString(message) {
			kind = KindAuthentication
		} else if methodDenied.MatchString(message) {
			kind = KindAccessDenied
		}
	case CodeNotFound:
		if unknownOp.MatchString(message) {
			kind = KindUnknownOperation
		}
	case CodeMissingParam:
		if missingParam.MatchString(message) {
			kind = KindMissingParameter
		}
	case CodeInternalError:
		kind = KindServer
	case CodeNoSuchUser:
		if noSuchUser.MatchString(message) {
			kind = KindAuthentication
		}
	}
	return &APIError{Message: message, Code: code, Operation: operation, Status: status, Kind: kind}
}

// TransportError means no HTTP answer was received: the host was not found, the connection
// failed, the call took longer than the timeout, the context was cancelled, or the connection
// broke while the answer was read.
type TransportError struct {
	Message string
	// Code is a short name of the reason: "DNS", "CONNECT", "TLS", "TIMEOUT" (the timeout of
	// the SDK), "CANCELED" (the context), or "" when there is none.
	Code string
	// ConnectionFailed is true when the connection could not be made at all, so nothing was
	// sent.
	ConnectionFailed bool
	// TimedOut is true when the call was stopped by the timeout of the SDK.
	TimedOut bool
	// Err is the underlying error (errors.Is(err, context.Canceled) works through it).
	Err error
}

func (e *TransportError) Error() string { return "newsman: " + e.Message }
func (e *TransportError) Unwrap() error { return e.Err }

// InvalidResponseError means NewsMAN (or something between it and us) answered with a response
// the API does not document: a body that is not JSON, or a status other than 200 without the
// error envelope.
type InvalidResponseError struct {
	Message   string
	Operation string
	Status    int
	// BodyExcerpt is the first 500 bytes of the response body.
	BodyExcerpt string
}

func (e *InvalidResponseError) Error() string { return "newsman: " + e.Message }

// InvalidArgumentError means the SDK was given something it cannot use: a bad token, a bad
// operation id, bad parameters. Nothing was sent.
type InvalidArgumentError struct {
	Message string
}

func (e *InvalidArgumentError) Error() string { return "newsman: " + e.Message }

func invalidArgument(format string, args ...any) error {
	return &InvalidArgumentError{Message: fmt.Sprintf(format, args...)}
}

func missingField(operation, field, name string) error {
	return invalidArgument("%s: the field %s (%s) is required.", operation, field, name)
}

func excerpt(body []byte) string {
	if len(body) > 500 {
		body = body[:500]
	}
	return strings.ToValidUTF8(string(body), "�")
}
