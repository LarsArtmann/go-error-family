package errorfamily

import (
	"context"
	"errors"
	"log/slog"
)

// LogConfig shapes the one structured record that [LogErrorWithConfig] emits
// for an error. The classification attributes — family, code, retryable,
// exit_code and every error-context key (prefixed with "context.") — always
// come from the library; the config only decides what surrounds them. The
// zero value reproduces [LogErrorContext].
type LogConfig struct {
	// Message is the slog message. Empty keeps err.Error().
	Message string

	// Attrs are appended after the classification attributes. Do not reuse
	// their keys (family, code, retryable, exit_code, context.*): with a
	// duplicate key, which value survives is up to the slog handler.
	Attrs []slog.Attr
}

// LogError logs an error with structured fields derived from its classification:
// family, code, retryable, exit_code, and every error-context key (prefixed with "context.").
//
// Severity mapping follows the behavioral family:
//   - Transient (retryable) → slog.LevelWarn, since these are expected to self-heal.
//   - All other families → slog.LevelError.
//
// A nil error is a no-op. Pass a nil logger to use [slog.Default].
//
//	logger := slog.Default()
//	if err := run(); err != nil {
//	    errorfamily.LogError(err, logger)
//	}
func LogError(err error, logger *slog.Logger) {
	LogErrorContext(context.Background(), err, logger)
}

// LogErrorContext is the context-accepting variant of [LogError], for
// cancellation propagation and trace correlation in instrumented services.
func LogErrorContext(ctx context.Context, err error, logger *slog.Logger) {
	LogErrorWithConfig(ctx, err, logger, LogConfig{})
}

// LogErrorWithConfig logs an error exactly like [LogErrorContext] — the
// classification attributes, Warn for a retryable family and Error otherwise —
// while [LogConfig] supplies the message text and any extra attributes.
//
// Use it where err.Error() is the wrong message for a log reader: a classified
// error carries its "[family:code]" prefix, which the attributes already state,
// and a multi-error renders as a multi-line list.
//
//	errorfamily.LogErrorWithConfig(ctx, err, logger, errorfamily.LogConfig{
//		Message: explain.Plain(err),
//		Attrs:   []slog.Attr{slog.String("fix", fix)},
//	})
//
// A nil error is a no-op. Pass a nil logger to use [slog.Default].
func LogErrorWithConfig(ctx context.Context, err error, logger *slog.Logger, cfg LogConfig) {
	if err == nil {
		return
	}

	if logger == nil {
		logger = slog.Default()
	}

	logErrorInternal(ctx, err, logger, Classify(err), ExitCode(err), cfg)
}

// logErrorInternal is the shared emission path for [LogError],
// [LogErrorContext], [LogErrorWithConfig] and the Logger hook in
// [HandleErrorWithContext]. It accepts a pre-computed family and exit code so
// that HandleError does not re-classify when logging alongside human output.
func logErrorInternal(
	ctx context.Context,
	err error,
	logger *slog.Logger,
	family Family,
	exitCode int,
	cfg LogConfig,
) {
	attrs := []slog.Attr{
		slog.String("family", family.String()),
		slog.String("code", Code(err)),
		slog.Bool("retryable", family.IsRetryable()),
		slog.Int("exit_code", exitCode),
	}

	if contextual, ok := errors.AsType[Contextual](err); ok {
		for k, v := range contextual.ErrorContext() {
			attrs = append(attrs, slog.String("context."+k, v))
		}
	}

	attrs = append(attrs, cfg.Attrs...)

	msg := cfg.Message
	if msg == "" {
		msg = err.Error()
	}

	level := slog.LevelError
	if family.IsRetryable() {
		level = slog.LevelWarn
	}

	logger.LogAttrs(ctx, level, msg, attrs...)
}
