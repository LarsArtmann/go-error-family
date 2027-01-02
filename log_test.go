package errorfamily

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
)

func TestLogError(t *testing.T) {
	var buf bytes.Buffer

	logger := slog.New(slog.NewTextHandler(&buf, nil))

	err := NewRejection("user.not_found", "no such user").
		WithContext("user_id", "42")
	LogError(err, logger)

	out := buf.String()
	for _, want := range []string{
		"level=ERROR",
		"family=rejection",
		"code=user.not_found",
		"retryable=false",
		"exit_code=1",
		"context.user_id=42",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("log output missing %q:\n%s", want, out)
		}
	}
}

func TestLogErrorTransientLogsAtWarn(t *testing.T) {
	var buf bytes.Buffer

	logger := slog.New(slog.NewTextHandler(&buf, nil))

	LogError(NewTransient("db.timeout", "timed out"), logger)

	out := buf.String()
	if !strings.Contains(out, "level=WARN") {
		t.Errorf("transient should log at WARN:\n%s", out)
	}

	if !strings.Contains(out, "retryable=true") {
		t.Errorf("transient should be retryable=true:\n%s", out)
	}
}

func TestLogErrorNilIsNoop(t *testing.T) {
	var buf bytes.Buffer

	logger := slog.New(slog.NewTextHandler(&buf, nil))

	LogError(nil, logger)

	if buf.Len() != 0 {
		t.Errorf("nil error should produce no log output, got: %q", buf.String())
	}
}

func TestLogErrorNilLoggerUsesDefault(t *testing.T) {
	// Should not panic when logger is nil (falls back to slog.Default).
	LogError(errors.New("boom"), nil)
}

func TestLogErrorContextPropagation(t *testing.T) {
	ctx := context.WithValue(context.Background(), ctxKey{}, "trace-123")

	handler := &recordingHandler{}
	logger := slog.New(handler)

	LogErrorContext(ctx, NewRejection("c", "m"), logger)

	if handler.lastCtx == nil {
		t.Fatal("handler did not receive a context")
	}

	if got := handler.lastCtx.Value(ctxKey{}); got != "trace-123" {
		t.Errorf("context not propagated: got %v, want trace-123", got)
	}
}

type ctxKey struct{}

// recordingHandler captures the context, level, message and attributes of the
// last record it handled, so tests can assert on a log record structurally.
type recordingHandler struct {
	lastCtx context.Context
	level   slog.Level
	msg     string
	attrs   []slog.Attr
}

func (h *recordingHandler) Enabled(_ context.Context, _ slog.Level) bool { return true }

func (h *recordingHandler) Handle(ctx context.Context, r slog.Record) error {
	h.lastCtx = ctx
	h.level = r.Level
	h.msg = r.Message
	h.attrs = nil

	r.Attrs(func(a slog.Attr) bool {
		h.attrs = append(h.attrs, a)

		return true
	})

	return nil
}

func (h *recordingHandler) WithAttrs(_ []slog.Attr) slog.Handler { return h }
func (h *recordingHandler) WithGroup(_ string) slog.Handler      { return h }

func TestLogErrorExitCodeAttribute(t *testing.T) {
	var buf bytes.Buffer

	logger := slog.New(slog.NewTextHandler(&buf, nil))

	LogError(NewTransient("db.timeout", "timed out"), logger)

	out := buf.String()
	// Transient → exit code 75 (EX_TEMPFAIL)
	if !strings.Contains(out, "exit_code=75") {
		t.Errorf("transient should have exit_code=75:\n%s", out)
	}
}

func TestHandleErrorWithLoggerEmitsStructuredLog(t *testing.T) {
	var (
		logBuf bytes.Buffer
		outBuf bytes.Buffer
	)

	logger := slog.New(slog.NewTextHandler(&logBuf, nil))

	err := NewRejection("user.not_found", "no such user").
		WithContext("user_id", "42")

	exitCode := HandleErrorWithConfig(err, HandleConfig{
		Output: &outBuf,
		Logger: logger,
	})

	if exitCode != 1 {
		t.Errorf("exit code: got %d, want 1", exitCode)
	}

	// Human output went to outBuf
	if !strings.Contains(outBuf.String(), "user.not_found") {
		t.Errorf("human output missing error code:\n%s", outBuf.String())
	}

	// Structured log went to logBuf
	logOut := logBuf.String()
	for _, want := range []string{
		"level=ERROR",
		"family=rejection",
		"code=user.not_found",
		"retryable=false",
		"exit_code=1",
		"context.user_id=42",
	} {
		if !strings.Contains(logOut, want) {
			t.Errorf("structured log missing %q:\n%s", want, logOut)
		}
	}
}

func TestHandleErrorWithoutLoggerSkipsLogging(t *testing.T) {
	var outBuf bytes.Buffer

	err := NewRejection("user.not_found", "no such user")
	HandleErrorWithConfig(err, HandleConfig{
		Output: &outBuf,
	})

	// Human output present
	if !strings.Contains(outBuf.String(), "user.not_found") {
		t.Errorf("human output missing error code:\n%s", outBuf.String())
	}
}

func TestHandleErrorWithLoggerTransientLogsAtWarn(t *testing.T) {
	var logBuf bytes.Buffer

	logger := slog.New(slog.NewTextHandler(&logBuf, nil))

	HandleErrorWithConfig(NewTransient("db.timeout", "timed out"), HandleConfig{
		Logger: logger,
	})

	logOut := logBuf.String()
	if !strings.Contains(logOut, "level=WARN") {
		t.Errorf("transient via HandleError should log at WARN:\n%s", logOut)
	}

	if !strings.Contains(logOut, "exit_code=75") {
		t.Errorf("transient should have exit_code=75:\n%s", logOut)
	}
}

func TestLogErrorWithConfig(t *testing.T) {
	t.Parallel()

	t.Run("message replaces err.Error()", func(t *testing.T) {
		t.Parallel()

		logger, buf := newTextLogRecorder()
		err := NewTransient("db.timeout", "query timed out").WithContext("host", "db1")
		LogErrorWithConfig(context.Background(), err, logger, LogConfig{Message: "database timed out"})

		out := buf.String()
		for _, want := range []string{
			"level=WARN",
			`msg="database timed out"`,
			"family=transient",
			"code=db.timeout",
			"retryable=true",
			"exit_code=75",
			"context.host=db1",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("log output missing %q:\n%s", want, out)
			}
		}

		if strings.Contains(out, "[transient:db.timeout]") {
			t.Errorf("raw err.Error() leaked into the message:\n%s", out)
		}
	})

	t.Run("attrs follow the classification attrs", func(t *testing.T) {
		t.Parallel()

		handler := &recordingHandler{}
		err := NewRejection("user.not_found", "no such user").WithContext("user_id", "42")
		LogErrorWithConfig(context.Background(), err, slog.New(handler), LogConfig{
			Attrs: []slog.Attr{slog.String("fix", "create the user")},
		})

		want := []string{"family", "code", "retryable", "exit_code", "context.user_id", "fix"}
		if got := attrKeys(handler.attrs); !slices.Equal(got, want) {
			t.Errorf("attr keys = %v, want %v", got, want)
		}

		if handler.msg != "[rejection:user.not_found] no such user" {
			t.Errorf("empty Message should keep err.Error(), got %q", handler.msg)
		}

		if handler.level != slog.LevelError {
			t.Errorf("Rejection should log at ERROR, got %v", handler.level)
		}
	})

	t.Run("zero config emits the LogErrorContext record", func(t *testing.T) {
		t.Parallel()

		err := NewConflict("order.duplicate", "order exists").WithContext("order_id", "7")

		want := &recordingHandler{}
		LogErrorContext(context.Background(), err, slog.New(want))

		got := &recordingHandler{}
		LogErrorWithConfig(context.Background(), err, slog.New(got), LogConfig{})

		sameRecord := got.msg == want.msg &&
			got.level == want.level &&
			slices.EqualFunc(got.attrs, want.attrs, slog.Attr.Equal)
		if !sameRecord {
			t.Errorf("records differ:\ngot:  %v %q %v\nwant: %v %q %v",
				got.level, got.msg, got.attrs, want.level, want.msg, want.attrs)
		}
	})

	t.Run("context propagates", func(t *testing.T) {
		t.Parallel()

		ctx := context.WithValue(context.Background(), ctxKey{}, "trace-123")
		handler := &recordingHandler{}

		LogErrorWithConfig(ctx, NewRejection("c", "m"), slog.New(handler), LogConfig{Message: "m"})

		if got := handler.lastCtx.Value(ctxKey{}); got != "trace-123" {
			t.Errorf("context not propagated: got %v, want trace-123", got)
		}
	})

	t.Run("nil error is a no-op", func(t *testing.T) {
		t.Parallel()

		logger, buf := newTextLogRecorder()
		LogErrorWithConfig(context.Background(), nil, logger, LogConfig{Message: "never logged"})

		if buf.Len() != 0 {
			t.Errorf("nil error should produce no log output, got: %q", buf.String())
		}
	})

	t.Run("nil logger uses slog.Default", func(t *testing.T) {
		t.Parallel()

		// Should not panic when logger is nil (falls back to slog.Default).
		LogErrorWithConfig(context.Background(), errors.New("boom"), nil, LogConfig{Message: "boom"})
	})
}

// newTextLogRecorder builds a text-format logger writing to a buffer, for
// asserting on rendered log lines.
func newTextLogRecorder() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer

	return slog.New(slog.NewTextHandler(&buf, nil)), &buf
}

// attrKeys lists the keys of captured attrs in order.
func attrKeys(attrs []slog.Attr) []string {
	keys := make([]string, 0, len(attrs))
	for _, a := range attrs {
		keys = append(keys, a.Key)
	}

	return keys
}
