// Package obs centralizes structured logging and correlation context for the backend.
package obs

import (
	"context"
	"log/slog"
	"os"

	"github.com/a2a-think-tank/backend/internal/domain"
)

type ctxKey int

const (
	keyRequestID ctxKey = iota
	keyAttribution
)

// Attribution carries correlation identifiers attached to a context so every log line
// emitted along a request / task execution path can be joined back to its origin.
type Attribution struct {
	ConversationID string
	TaskRunID      string
	AgentID        string
}

// Init configures the process-wide slog logger.
func Init(debug bool) {
	level := slog.LevelInfo
	if debug {
		level = slog.LevelDebug
	}
	handler := slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})
	slog.SetDefault(slog.New(handler))
}

// WithRequestID returns a derived context carrying the HTTP request correlation ID.
func WithRequestID(ctx context.Context, requestID string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, keyRequestID, requestID)
}

// RequestID extracts the HTTP request correlation ID from ctx.
func RequestID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(keyRequestID).(string)
	return id
}

// WithAttribution returns a derived context carrying conversation/task/agent identifiers.
func WithAttribution(ctx context.Context, attr Attribution) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, keyAttribution, attr)
}

// AttributionFrom extracts correlation identifiers from ctx, falling back to the
// token-usage attribution carried for LLM calls when present.
func AttributionFrom(ctx context.Context) Attribution {
	if ctx == nil {
		return Attribution{}
	}
	if attr, ok := ctx.Value(keyAttribution).(Attribution); ok {
		return attr
	}
	if tu, ok := domain.TokenUsageAttributionFromContext(ctx); ok {
		return Attribution{
			ConversationID: tu.ConversationID,
			TaskRunID:      tu.TaskRunID,
			AgentID:        tu.AgentID,
		}
	}
	return Attribution{}
}

// Logger returns the structured logger enriched with request_id, conversation_id,
// task_run_id and agent_id when those identifiers are available on ctx.
func Logger(ctx context.Context) *slog.Logger {
	logger := slog.Default()
	if ctx == nil {
		return logger
	}
	var attrs []any
	if rid := RequestID(ctx); rid != "" {
		attrs = append(attrs, slog.String("request_id", rid))
	}
	attr := AttributionFrom(ctx)
	if attr.ConversationID != "" {
		attrs = append(attrs, slog.String("conversation_id", attr.ConversationID))
	}
	if attr.TaskRunID != "" {
		attrs = append(attrs, slog.String("task_run_id", attr.TaskRunID))
	}
	if attr.AgentID != "" {
		attrs = append(attrs, slog.String("agent_id", attr.AgentID))
	}
	if len(attrs) == 0 {
		return logger
	}
	return logger.With(attrs...)
}
