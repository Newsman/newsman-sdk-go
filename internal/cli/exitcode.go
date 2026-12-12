package cli

// The exit codes of the command line tool. They are part of its contract: scripts and agents may
// rely on them. The same as the codes of the PHP, Node.js, Python and Ruby tools.
const (
	ExitOK = 0
	// ExitFailure: an error the tool did not expect.
	ExitFailure = 1
	// ExitUsage: the command line is wrong: unknown command, operation or option, a missing or
	// malformed value.
	ExitUsage = 2
	// ExitAuth: no token is configured, NewsMAN refused the token, or the key may not call the
	// method.
	ExitAuth = 3
	// ExitAPI: NewsMAN answered with an error (see the code and the message).
	ExitAPI = 4
	// ExitRateLimit: a rate limit was reached.
	ExitRateLimit = 5
	// ExitNetwork: NewsMAN could not be reached, or its answer could not be read.
	ExitNetwork = 6
	// ExitRefused: the tool refused to run the operation: read-only mode, or a confirmation that
	// was not given.
	ExitRefused = 7
	// ExitInterrupted: the person pressed Ctrl+C (128 and the number of the signal).
	ExitInterrupted = 130
)

// UsageError means the command line is wrong.
type UsageError struct{ Message string }

func (e *UsageError) Error() string { return e.Message }

// RefusedError means the tool refused to run the operation.
type RefusedError struct{ Message string }

func (e *RefusedError) Error() string { return e.Message }

// ConfigurationError means there is no token, or settings that cannot be used.
type ConfigurationError struct{ Message string }

func (e *ConfigurationError) Error() string { return e.Message }

func usage(message string) error { return &UsageError{Message: message} }
