package errorfamily

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"time"
)

func ExampleNewTransient() {
	err := NewTransient("db.timeout", "query took too long").
		WithContext("host", "localhost").
		WithContext("port", "5432")
	fmt.Println(err)
	// Output: [transient:db.timeout] query took too long
}

func ExampleNewConflict() {
	err := NewConflict("game.already_finished", "move after game over").
		WithContext("game_id", "g-42")
	fmt.Println(err, Classify(err).HTTPStatus(), Classify(err).IsRetryable())
	// Output: [conflict:game.already_finished] move after game over 409 false
}

func ExampleNewCorruption() {
	err := NewCorruption("state.checksum_mismatch", "stored game state failed checksum")
	fmt.Println(err, Classify(err).HTTPStatus(), Classify(err).Severity())
	// Output: [corruption:state.checksum_mismatch] stored game state failed checksum 500 6
}

func ExampleNewInfrastructure() {
	err := NewInfrastructure("fs.readonly", "filesystem mounted read-only").
		WithContext("path", "/var/lib/app")
	fmt.Println(err, Classify(err).HTTPStatus(), Classify(err).IsRetryable())
	// Output: [infrastructure:fs.readonly] filesystem mounted read-only 503 false
}

func ExampleNewOrchestration() {
	err := NewOrchestration(
		"workflow.double_transition",
		"state machine applied the same transition twice",
	)
	fmt.Println(err, Classify(err).HTTPStatus(), Classify(err).ExitCode())
	// Output: [orchestration:workflow.double_transition] state machine applied the same transition twice 500 70
}

func ExampleClassify() {
	err := NewRejection("file.not_found", "config missing")
	family := Classify(err)
	fmt.Println(family.IsRetryable(), family.ExitCode())
	// Output: false 1
}

func ExampleHandleError() {
	err := NewRejection("file.not_found", "config missing").
		WithContext("path", "/etc/app/config.yaml")
	_ = HandleError(err)
	// Output:
}

func ExampleWrapRejection() {
	orig := errors.New("file does not exist")
	err := WrapRejection(orig, "config.invalid", "bad configuration")
	fmt.Println(err)
	// Output: [rejection:config.invalid] bad configuration: file does not exist
}

func ExampleParseFamily() {
	fmt.Println(ParseFamily("transient"))
	fmt.Println(ParseFamily("UNKNOWN"))
	// Output: transient
	// transient
}

func ExampleHandleErrorDetailed() {
	err := NewRejection("file.not_found", "config missing").
		WithContext("path", "/etc/app/config.yaml")
	result := HandleErrorDetailed(err)
	fmt.Println("exit:", result.ExitCode)
	fmt.Println("fix:", result.SuggestedFix)
	// Output:
	// exit: 1
	// fix: Check that the path and resource name are correct.
}

func ExampleRegisterClassification() {
	sentinel := errors.New("connection pool exhausted")
	RegisterClassification(sentinel, Transient)

	family := Classify(sentinel)
	fmt.Println(family)
	// Output: transient
}

func ExampleFamily_MarshalText() {
	f := Transient
	text, _ := f.MarshalText()
	fmt.Println(string(text))
	// Output: transient
}

func ExampleFamily_UnmarshalText() {
	var f Family

	_ = f.UnmarshalText([]byte("rejection"))
	fmt.Println(f)
	// Output: rejection
}

func ExampleNewRegistry() {
	// A custom Registry enables test isolation and scoped handling without
	// touching the package-level DefaultRegistry.
	reg := NewRegistry()
	reg.RegisterClassification(errors.New("sentinel"), Transient)

	fmt.Println(reg.Classify(errors.New("sentinel")))
	// Output: transient
}

func ExampleFamily_HTTPStatus() {
	// Translate a family into an HTTP status code at REST boundaries.
	err := NewConflict("order.duplicate", "order already exists")
	fmt.Println(Classify(err).HTTPStatus())
	// Output: 409
}

func ExampleError_JSON() {
	err := NewTransient("db.timeout", "query timed out").
		WithContext("host", "db1").
		WithTimestamp(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	data, _ := err.JSON()
	fmt.Println(string(data))
	// Output: {"family":"transient","code":"db.timeout","message":"query timed out","context":{"host":"db1"},"retryable":true,"timestamp":"2026-01-01T00:00:00Z"}
}

func ExampleWrapOnce() {
	// Inner layer already classified the error.
	inner := NewTransient("db.timeout", "database timed out")

	// API boundary: WrapOnce returns the existing *Error unchanged
	// instead of creating a double-wrapped chain.
	err := WrapOnce(inner, Infrastructure, "api.error", "API failed")

	fmt.Println(err == inner)
	// Output: true
}

func ExampleError_WithExitCode() {
	// Override the family-based exit code for a specific error.
	// Useful when a transient error should exit with a code that
	// differs from the BSD sysexits default (75).
	err := NewTransient("rate.limited", "too many requests").WithExitCode(88)
	fmt.Println(err.ExitCode())
	// Output: 88
}

func ExampleError_WithContextAny() {
	// Add context values of any type — they are converted to strings.
	err := NewRejection("validation.failed", "invalid input").
		WithContextAny("count", 3).
		WithContextAny("enabled", true)

	fmt.Println(err.ContextValue("count"))
	fmt.Println(err.ContextValue("enabled"))
	// Output: 3
	// true
}

func ExampleExitCode() {
	// ExitCode checks the ExitCoder interface first (per-error override),
	// then falls back to the family's canonical exit code.
	fmt.Println(ExitCode(NewTransient("db.timeout", "msg")))
	fmt.Println(ExitCode(NewRejection("bad.input", "msg")))
	fmt.Println(ExitCode(NewTransient("custom", "msg").WithExitCode(5)))
	// Output: 75
	// 1
	// 5
}

// deployError implements ExitCoder on a domain type. Its code is an override
// slot: 0 until it is set, like (*Error).ExitCode.
type deployError struct{ code int }

func (*deployError) Error() string        { return "deploy failed" }
func (*deployError) ErrorFamily() Family  { return Rejection }
func (e *deployError) ExitCode() int      { return e.code }

func ExampleExitCoder() {
	// Reading the interface directly returns the slot verbatim: a 0 that means
	// "no override", not success. os.Exit(coder.ExitCode()) would exit 0 here.
	var err error = &deployError{}

	if coder, ok := errors.AsType[ExitCoder](err); ok {
		fmt.Println("interface value:", coder.ExitCode())
	}

	// ExitCode applies the fallback the ExitCoder contract asks callers for.
	fmt.Println("ExitCode(err):", ExitCode(err))
	fmt.Println("ExitCode(override):", ExitCode(&deployError{code: 64}))
	// Output:
	// interface value: 0
	// ExitCode(err): 1
	// ExitCode(override): 64
}

func ExampleError_WithHTTPStatus() {
	// Override the family-based HTTP status for a specific error.
	// The family default for Rejection is 400 (Bad Request), but a
	// "not found" error is more precisely a 404.
	err := NewRejection("battle.not_found", "battle not found").WithHTTPStatus(404)
	fmt.Println(err.HTTPStatus())
	// Output: 404
}

func ExampleHTTPStatus() {
	// HTTPStatus checks the HTTPStatuser interface first (per-error override),
	// then falls back to the family's canonical HTTP status.
	fmt.Println(HTTPStatus(NewRejection("bad.input", "msg")))
	fmt.Println(HTTPStatus(NewConflict("order.duplicate", "msg")))
	fmt.Println(HTTPStatus(NewRejection("not.found", "msg").WithHTTPStatus(404)))
	// Output: 400
	// 409
	// 404
}

// Conditional requests (RFC 9110 §13): families are behavioral, statuses are
// wire-level — WithHTTPStatus is the seam. A 304 is a success outcome, never
// a classified error: write it and return nil.
func Example_conditionalRequests() {
	// 412 Precondition Failed: the client's If-Match ETag no longer matches
	// the current state — a version mismatch, so Conflict.
	err := NewConflict("etag.precondition_failed", "If-Match precondition failed").
		WithHTTPStatus(412)
	fmt.Println(HTTPStatus(err), Classify(err), IsRetryable(err), ExitCode(err))

	// 428 Precondition Required (RFC 6585 §3): the request omitted a required
	// precondition — incomplete input, so Rejection.
	err = NewRejection("etag.precondition_required", "conditional request required").
		WithHTTPStatus(428)
	fmt.Println(HTTPStatus(err), Classify(err), IsRetryable(err), ExitCode(err))
	// Output: 412 conflict false 1
	// 428 rejection false 1
}

func ExampleRegisterClassificationType() {
	// RegisterClassificationType maps any error of type T to a Family.
	// Useful for dynamic third-party errors where every instance is fresh.
	reg := NewRegistry()
	RegisterClassificationTypeFor[*exampleSQLError](reg, Transient)

	err := &exampleSQLError{msg: "database is locked"}
	fmt.Println(reg.Classify(err))
	// Output: transient
}

func ExampleWrap() {
	// Wrap attaches a behavioral family to an error from a lower layer
	// (stdlib, driver, another library) at the layer that knows the domain.
	_, openErr := os.Open("/etc/app/config.yaml")

	err := Wrap(openErr, Infrastructure, "config.unreadable", "cannot read config")

	fmt.Println(err)
	fmt.Println(Classify(err))
	// Output:
	// [infrastructure:config.unreadable] cannot read config: open /etc/app/config.yaml: no such file or directory
	// infrastructure
}

func ExampleHandleErrorWithContext() {
	// HandleErrorWithContext is the canonical entry point — HandleError and
	// HandleErrorWithConfig delegate to it. Prefer it whenever a
	// context.Context is available.
	err := NewRejection("file.not_found", "config missing").
		WithContext("path", "/etc/app/config.yaml")
	code := HandleErrorWithContext(context.Background(), err, HandleConfig{
		Output: io.Discard,
	})
	fmt.Println(code)
	// Output: 1
}

func ExampleIsRetryable() {
	fmt.Println(IsRetryable(NewTransient("db.timeout", "query timed out")))
	fmt.Println(IsRetryable(NewRejection("bad.input", "invalid input")))
	fmt.Println(IsRetryable(errors.New("unknown origin")))
	// Output: true
	// false
	// true
}

func ExampleFamily_RetryPolicy() {
	// RetryPolicy exposes advisory defaults — the library does not run the
	// retry loop. Only Transient gets more than a single attempt.
	fmt.Println(Transient.RetryPolicy().MaxAttempts)
	fmt.Println(Rejection.RetryPolicy().MaxAttempts)
	// Output: 3
	// 1
}

func ExampleLogError() {
	// LogError maps the behavioral family onto slog severity: Transient
	// (expected to self-heal) logs at Warn, everything else at Error.
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				return slog.Attr{}
			}

			return a
		},
	}))
	err := NewTransient("db.timeout", "query timed out").
		WithContext("host", "db1")
	LogError(err, logger)
	// Output: level=WARN msg="[transient:db.timeout] query timed out" family=transient code=db.timeout retryable=true exit_code=75 context.host=db1
}

func ExampleLogErrorWithConfig() {
	// LogErrorWithConfig emits the same classification attributes as LogError
	// but takes the message and extra attributes from the caller, so
	// err.Error()'s "[family:code]" prefix never reaches the log line.
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				return slog.Attr{}
			}

			return a
		},
	}))
	err := NewRejection("user.not_found", "no such user").
		WithContext("user_id", "42")
	LogErrorWithConfig(context.Background(), err, logger, LogConfig{
		Message: "user 42 not found",
		Attrs:   []slog.Attr{slog.String("fix", "create the user")},
	})
	// Output: level=ERROR msg="user 42 not found" family=rejection code=user.not_found retryable=false exit_code=1 context.user_id=42 fix="create the user"
}

func ExampleHTTPHandler() {
	// HTTPHandler bridges classification into net/http: any error returned
	// by the handler is classified and written as a safe JSON response.
	// The body never contains the raw error message.
	fetch := HTTPHandler(func(w http.ResponseWriter, r *http.Request) error {
		return NewRejection("battle.not_found", "battle 42 missing").WithHTTPStatus(404)
	})

	rec := httptest.NewRecorder()
	fetch.ServeHTTP(
		rec,
		httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/battles/42", nil),
	)
	fmt.Println(rec.Code)
	fmt.Println(rec.Body.String())
	// Output: 404
	// {"code":"battle.not_found","family":"rejection"}
}

type exampleSQLError struct{ msg string }

func (e *exampleSQLError) Error() string { return e.msg }
