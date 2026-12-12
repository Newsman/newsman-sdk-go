package oauth

// The values of Error.Code.
const (
	// CodeAccessDenied: the customer did not approve, or cannot approve yet.
	CodeAccessDenied = "access_denied"
	// CodeMissingLists: there is no list the customer can grant access to.
	CodeMissingLists = "missing_lists"
	// CodeServerError: NewsMAN could not complete the step; nothing was stored and the step can
	// be tried again.
	CodeServerError = "server_error"
	// CodeInvalidGrant: the code is unknown, older than five hours, or its grant is gone: run
	// the flow again.
	CodeInvalidGrant = "invalid_grant"
	// CodeInvalidClient: the client secret is missing or wrong, or the code belongs to another
	// client.
	CodeInvalidClient        = "invalid_client"
	CodeInvalidRequest       = "invalid_request"
	CodeUnsupportedGrantType = "unsupported_grant_type"
	CodeRedirectURIMismatch  = "redirect_uri_mismatch"
	// CodeInvalidToken: the key is already revoked or unknown.
	CodeInvalidToken = "invalid_token"
	// CodeUnsupportedTokenType: the key belongs to the NewsMAN mobile app and cannot be revoked
	// through OAuth.
	CodeUnsupportedTokenType = "unsupported_token_type"
	// CodeStateMismatch is set by the SDK: the "state" of the callback is not the one the flow
	// started with.
	CodeStateMismatch = "state_mismatch"
	// CodeInvalidResponse is set by the SDK: the answer of NewsMAN could not be read.
	CodeInvalidResponse = "invalid_response"
)

// Error means the OAuth flow failed: the customer did not approve, the callback does not
// belong to the request, or NewsMAN refused the code or the key.
//
//	var oauthErr *oauth.Error
//	if errors.As(err, &oauthErr) && oauthErr.IsDeclinedByUser() { ... }
type Error struct {
	// Code is the OAuth error value, for example "access_denied" (see the Code constants).
	Code string
	// Description is the error_description NewsMAN gave, or the SDK's own; may be empty.
	Description string
}

// Message is the code, and the description after a colon when there is one.
func (e *Error) Message() string {
	if e.Description == "" {
		return e.Code
	}
	return e.Code + ": " + e.Description
}

func (e *Error) Error() string { return "newsman: OAuth: " + e.Message() }

// IsDeclinedByUser is true when the customer pressed the decline button: a normal outcome,
// not a failure.
func (e *Error) IsDeclinedByUser() bool {
	return e.Code == CodeAccessDenied && e.Description == "end-user denied authorization"
}
