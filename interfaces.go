package errorfamily

// Consumer interfaces — small, focused, composable.
//
// Each interface embeds error so it can be used as a type parameter with
// Go 1.26's errors.AsType[T](), which requires T to satisfy the error interface.
//
// Each error type implements the combination that makes sense for it.
// Consumers ask for exactly what they need via errors.AsType[T]().
//
// This is the Go way: accept interfaces, return structs,
// share protocols, not implementations.

// Coded provides machine-readable identity.
// Required for: metric labels, log fields, message templates, exit code mapping.
type Coded interface {
	error
	ErrorCode() string
}

// Classified provides behavioral classification.
// Required for: retry decisions, exit codes, circuit breakers, tone selection.
type Classified interface {
	error
	ErrorFamily() Family
}

// Contextual provides factual details about the error.
// Required for: structured logging, specific error messages, debug context,
// and triggering diagnostic rules.
type Contextual interface {
	error
	ErrorContext() map[string]string
}

// Retryable errors explicitly declare whether they should be retried.
// Overrides Family-based retry decisions when present.
type Retryable interface {
	error
	IsRetryable() bool
}

// ExitCoder errors carry a custom process exit code that overrides the
// family-based default from [Family.ExitCode].
//
// The contract has two sides, and both are about the sentinel 0:
//
//   - Implementations return 0 when no explicit exit code was set. The
//     reference [Error] does: its ExitCode method is 0 unless
//     [Error.WithExitCode] was called.
//   - Callers must treat 0 as "no override" and fall back to the family
//     classification — never as success. Reading this interface directly
//     and returning the value verbatim turns real failures into exit 0.
//
// Use [ExitCode] instead of the interface: it applies the fallback in one
// call, and [HandleError] resolves exit codes the same way.
//
// This allows individual errors to deviate from their family's canonical
// exit code without changing the family classification itself.
type ExitCoder interface {
	error
	ExitCode() int
}

// HTTPStatuser errors carry a custom HTTP response status code that overrides
// the family-based default from [Family.HTTPStatus].
//
// The contract mirrors [ExitCoder]: implementations return 0 when no explicit
// status was set, and callers must treat 0 as "no override" and fall back to
// the family classification. A 0 read verbatim is not a status code —
// net/http panics on WriteHeader(0). Use [HTTPStatus] instead of the
// interface: it applies the fallback in one call, and [HTTPHandler] resolves
// statuses the same way.
//
// This allows individual errors to deviate from their family's canonical
// HTTP status (e.g. a Rejection error that should be 404 Not Found instead
// of the family default 400 Bad Request) without changing the classification.
type HTTPStatuser interface {
	error
	HTTPStatus() int
}
