package obs

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/a2a-think-tank/backend/internal/domain"
)

func TestLoggerInjectsCorrelationAttributes(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	defer slog.SetDefault(prev)

	ctx := WithRequestID(context.Background(), "req_test_1")
	ctx = WithAttribution(ctx, Attribution{
		ConversationID: "conv_1",
		TaskRunID:      "run_1",
		AgentID:        "agent_1",
	})
	Logger(ctx).Info("hello")

	out := buf.String()
	for _, want := range []string{`"request_id":"req_test_1"`, `"conversation_id":"conv_1"`, `"task_run_id":"run_1"`, `"agent_id":"agent_1"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %s in log line: %s", want, out)
		}
	}
}

func TestLoggerFallsBackToTokenUsageAttribution(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	defer slog.SetDefault(prev)

	ctx := domain.WithTokenUsageAttribution(context.Background(), domain.TokenUsageAttribution{
		ConversationID: "conv_2",
		TaskRunID:      "run_2",
		AgentID:        "agent_2",
		Source:         "chat",
	})
	Logger(ctx).Warn("fallback")

	out := buf.String()
	for _, want := range []string{`"conversation_id":"conv_2"`, `"task_run_id":"run_2"`, `"agent_id":"agent_2"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %s in log line: %s", want, out)
		}
	}
}
