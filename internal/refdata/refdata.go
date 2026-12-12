// Package refdata holds the texts of the API operations, generated from the NewsMAN spec.
package refdata

import _ "embed"

// DocsJSON is the list of operations with their texts, parameters, answers and error codes.
//
//go:embed docs.json
var DocsJSON []byte
