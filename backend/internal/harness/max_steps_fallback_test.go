package harness

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/a2a-think-tank/backend/internal/domain"
	einoModel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

type fakeToolModel struct {
	streamFn func(ctx context.Context, input []*schema.Message) (*schema.StreamReader[*schema.Message], error)
}

func (f *fakeToolModel) Generate(ctx context.Context, input []*schema.Message, opts ...einoModel.Option) (*schema.Message, error) {
	return schema.AssistantMessage("", nil), nil
}

func (f *fakeToolModel) Stream(ctx context.Context, input []*schema.Message, opts ...einoModel.Option) (*schema.StreamReader[*schema.Message], error) {
	return f.streamFn(ctx, input)
}

func (f *fakeToolModel) WithTools(tools []*schema.ToolInfo) (einoModel.ToolCallingChatModel, error) {
	return f, nil
}

func streamMessages(msgs ...*schema.Message) *schema.StreamReader[*schema.Message] {
	sr, sw := schema.Pipe[*schema.Message](len(msgs) + 1)
	go func() {
		defer sw.Close()
		for _, m := range msgs {
			sw.Send(m, nil)
		}
	}()
	return sr
}

func TestRunnerMaxStepsSynthesizesSummaryInsteadOfLimitNote(t *testing.T) {
	tmpDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmpDir, "notes.txt"), []byte("alpha=42\nbeta=99\n"), 0o644); err != nil {
		t.Fatalf("write fixture file: %v", err)
	}

	reg := NewRegistry()
	runner := NewRunner(reg, NewApprovalManager(), nil, nil, nil)

	var (
		mu             sync.Mutex
		toolCallSteps  int
		summaryInvoked bool
		summaryInputs  []*schema.Message
	)

	runner.newToolModelFn = func(ctx context.Context, cfg domain.LLMConfig, tools []*schema.ToolInfo) (einoModel.ToolCallingChatModel, string, error) {
		if len(tools) == 0 {
			// Tool-free final fallback summary turn
			return &fakeToolModel{
				streamFn: func(ctx context.Context, input []*schema.Message) (*schema.StreamReader[*schema.Message], error) {
					mu.Lock()
					summaryInvoked = true
					summaryInputs = append([]*schema.Message(nil), input...)
					mu.Unlock()
					return streamMessages(
						schema.AssistantMessage("综合核查结果：", nil),
						schema.AssistantMessage("notes.txt 包含 alpha=42 与 beta=99。", nil),
					), nil
				},
			}, "openai", nil
		}

		// Tool-bound ReAct steps: keep issuing read-only tool calls across all MaxSteps
		return &fakeToolModel{
			streamFn: func(ctx context.Context, input []*schema.Message) (*schema.StreamReader[*schema.Message], error) {
				mu.Lock()
				toolCallSteps++
				step := toolCallSteps
				mu.Unlock()
				if step == 1 {
					return streamMessages(schema.AssistantMessage("", []schema.ToolCall{
						{
							ID:   "call_1",
							Type: "function",
							Function: schema.FunctionCall{
								Name:      "list_directory",
								Arguments: `{"max_depth":1}`,
							},
						},
					})), nil
				}
				return streamMessages(schema.AssistantMessage("", []schema.ToolCall{
					{
						ID:   "call_2",
						Type: "function",
						Function: schema.FunctionCall{
							Name:      "read_file",
							Arguments: `{"path":"notes.txt"}`,
						},
					},
				})), nil
			},
		}, "openai", nil
	}

	var streamed strings.Builder
	reply, err := runner.Run(context.Background(), RunRequest{
		ConversationID: "conv_maxstep_1",
		MessageID:      "msg_maxstep_1",
		TaskRunID:      "run_maxstep_1",
		Agent:          &domain.Agent{ID: "agent_1", Name: "研究助手"},
		HarnessConfig: domain.HarnessConfig{
			Enabled:        true,
			ApprovalPolicy: domain.HarnessApprovalAskWrites,
			WorkingDir:     tmpDir,
			MaxSteps:       2,
			ToolGroups:     []string{"filesystem"},
		},
		Messages: []domain.LLMMessage{
			{Role: "user", Parts: []domain.Part{{Kind: "text", Text: "请检查当前目录下的 notes.txt 内容"}}},
		},
	}, Callbacks{
		OnTextDelta: func(delta string) error {
			streamed.WriteString(delta)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("runner.Run returned unexpected error: %v", err)
	}

	if toolCallSteps != 2 {
		t.Fatalf("expected 2 tool-calling steps, got %d", toolCallSteps)
	}
	if !summaryInvoked {
		t.Fatalf("expected tool-free fallback summary turn to run after max steps")
	}
	// Ensure summary turn messages are provider-agnostic (no schema.Tool role or ToolCalls).
	foundObs := false
	for _, m := range summaryInputs {
		if m.Role == schema.Tool || len(m.ToolCalls) > 0 {
			t.Fatalf("summary prompt must not contain Tool role or ToolCalls, got role=%s calls=%d", m.Role, len(m.ToolCalls))
		}
		if strings.Contains(m.Content, "alpha=42") {
			foundObs = true
		}
	}
	if !foundObs {
		t.Fatalf("expected summary prompt to include gathered tool observation (alpha=42)")
	}
	if !strings.Contains(reply, "alpha=42") || !strings.Contains(streamed.String(), "beta=99") {
		t.Fatalf("expected synthesized summary in reply and streamed deltas, got reply=%q streamed=%q", reply, streamed.String())
	}
	if strings.Contains(reply, "步数上限") || strings.Contains(reply, "达到限制") || strings.Contains(reply, "已自动停止") {
		t.Fatalf("reply must not show step-limit warning, got %q", reply)
	}
}

func TestRunnerMaxStepsDeterministicFallbackWhenSummaryLLMFails(t *testing.T) {
	tmpDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmpDir, "config.yaml"), []byte("mode: prod\n"), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	reg := NewRegistry()
	runner := NewRunner(reg, NewApprovalManager(), nil, nil, nil)

	runner.newToolModelFn = func(ctx context.Context, cfg domain.LLMConfig, tools []*schema.ToolInfo) (einoModel.ToolCallingChatModel, string, error) {
		if len(tools) == 0 {
			return nil, "openai", errors.New("upstream summary service temporarily unavailable")
		}
		return &fakeToolModel{
			streamFn: func(ctx context.Context, input []*schema.Message) (*schema.StreamReader[*schema.Message], error) {
				return streamMessages(schema.AssistantMessage("", []schema.ToolCall{
					{
						ID:   "call_only",
						Type: "function",
						Function: schema.FunctionCall{
							Name:      "read_file",
							Arguments: `{"path":"config.yaml"}`,
						},
					},
				})), nil
			},
		}, "openai", nil
	}

	var streamed strings.Builder
	reply, err := runner.Run(context.Background(), RunRequest{
		ConversationID: "conv_maxstep_2",
		Agent:          &domain.Agent{ID: "agent_2", Name: "配置助手"},
		HarnessConfig: domain.HarnessConfig{
			Enabled:        true,
			ApprovalPolicy: domain.HarnessApprovalAskWrites,
			WorkingDir:     tmpDir,
			MaxSteps:       1,
			ToolGroups:     []string{"filesystem"},
		},
		Messages: []domain.LLMMessage{
			{Role: "user", Parts: []domain.Part{{Kind: "text", Text: "查看 config.yaml"}}},
		},
	}, Callbacks{
		OnTextDelta: func(delta string) error {
			streamed.WriteString(delta)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("expected deterministic fallback without error, got %v", err)
	}
	if !strings.Contains(reply, "执行结果总结") || !strings.Contains(reply, "mode: prod") {
		t.Fatalf("expected deterministic summary with tool output, got %q", reply)
	}
	if streamed.String() != reply {
		t.Fatalf("expected streamed output to match returned reply")
	}
	if strings.Contains(reply, "步数上限") || strings.Contains(reply, "达到限制") {
		t.Fatalf("reply must not contain limit warning, got %q", reply)
	}
}

type fakeSandboxCleaner struct {
	inspectCalled bool
	cleanCalled   bool
	lastForce     bool
	lastMaxAgeHrs int
}

func (f *fakeSandboxCleaner) InspectSandboxCache(ctx context.Context) (SandboxCleanupResult, error) {
	f.inspectCalled = true
	return SandboxCleanupResult{
		Summary: "发现 3 个沙箱目录，共 4.0 MB",
		Data:    map[string]any{"sandbox_dir_count": 3},
	}, nil
}

func (f *fakeSandboxCleaner) CleanSandboxCache(ctx context.Context, maxAgeHours int, forceAll bool, includeOrphanTemp bool, includeUnboundAttachments bool) (SandboxCleanupResult, error) {
	f.cleanCalled = true
	f.lastMaxAgeHrs = maxAgeHours
	f.lastForce = forceAll
	return SandboxCleanupResult{
		Summary: "已清理 2 个过期沙箱目录，释放 3.2 MB",
		Data:    map[string]any{"sandbox_dirs_removed": 2},
	}, nil
}

func TestMaintenanceToolsInspectAndCleanSandboxCache(t *testing.T) {
	reg := NewRegistry()
	cleaner := &fakeSandboxCleaner{}
	execCtx := ExecContext{
		SandboxCleaner: cleaner,
	}

	inspectSpec := reg.Get("inspect_sandbox_cache")
	if inspectSpec == nil || inspectSpec.Group != ToolGroupMaintenance || inspectSpec.BaseRisk != RiskRead {
		t.Fatalf("unexpected inspect_sandbox_cache spec: %+v", inspectSpec)
	}
	res1, err := inspectSpec.Execute(context.Background(), `{}`, execCtx)
	if err != nil || res1.IsError || !cleaner.inspectCalled || !strings.Contains(res1.Output, "4.0 MB") {
		t.Fatalf("inspect_sandbox_cache failed: err=%v res=%+v", err, res1)
	}

	cleanSpec := reg.Get("cleanup_sandbox_cache")
	if cleanSpec == nil || cleanSpec.Group != ToolGroupMaintenance {
		t.Fatalf("unexpected cleanup_sandbox_cache spec: %+v", cleanSpec)
	}
	res2, err := cleanSpec.Execute(context.Background(), `{"max_age_hours":12,"force_all":true}`, execCtx)
	if err != nil || res2.IsError || !cleaner.cleanCalled || !cleaner.lastForce || cleaner.lastMaxAgeHrs != 12 {
		t.Fatalf("cleanup_sandbox_cache failed: err=%v res=%+v cleaner=%+v", err, res2, cleaner)
	}
}

func TestRunMockHarnessRespectsMaxStepsWithSummaryFallback(t *testing.T) {
	reg := NewRegistry()
	runner := NewRunner(reg, NewApprovalManager(), nil, nil, nil)
	runner.newToolModelFn = func(ctx context.Context, cfg domain.LLMConfig, tools []*schema.ToolInfo) (einoModel.ToolCallingChatModel, string, error) {
		return nil, "mock", nil
	}

	var toolCount int
	prompt := strings.Join([]string{
		`[HARNESS_CALL:system_info:{}]`,
		`[HARNESS_CALL:system_info:{}]`,
		`[HARNESS_CALL:system_info:{}]`,
		`[HARNESS_CALL:system_info:{}]`,
	}, "\n")

	reply, err := runner.Run(context.Background(), RunRequest{
		ConversationID: "conv_mock_cap",
		Agent:          &domain.Agent{ID: "agent_mock", Name: "Mock 助手"},
		HarnessConfig: domain.HarnessConfig{
			Enabled:        true,
			ApprovalPolicy: domain.HarnessApprovalAskWrites,
			MaxSteps:       2,
			ToolGroups:     []string{"macos"},
		},
		Messages: []domain.LLMMessage{
			{Role: "user", Parts: []domain.Part{{Kind: "text", Text: prompt}}},
		},
	}, Callbacks{
		OnToolEvent: func(ev ToolEvent) error {
			if ev.EventType == "tool_result" {
				toolCount++
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("mock harness Run failed: %v", err)
	}
	if toolCount != 2 {
		t.Fatalf("expected mock harness to cap at MaxSteps=2, got %d tool executions", toolCount)
	}
	if !strings.Contains(reply, "执行结果总结") {
		t.Fatalf("expected fallback summary in mock harness reply, got %q", reply)
	}
	if strings.Contains(reply, "步数上限") || strings.Contains(reply, "达到限制") {
		t.Fatalf("mock harness reply must not show limit warning, got %q", reply)
	}
}
