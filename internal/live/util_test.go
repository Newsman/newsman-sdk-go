//go:build live

package live

import (
	"errors"
	"fmt"

	newsman "github.com/Newsman/newsman-sdk-go"
)

func toString(v any) string { return fmt.Sprint(v) }

func asAPIError(err error, target **newsman.APIError) bool { return errors.As(err, target) }
