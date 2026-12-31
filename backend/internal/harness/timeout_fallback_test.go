package harness

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	einoModel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

func TestRunnerSoftTimeoutOutputsProcessedResultsAndEmitsCheckpoint(t *testing.T) {
	tmpDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmpDir, "notes.txt"), []byte("alpha=42\nbeta=99\n"), 0o644); err != nil {
		t.Fatalf("write fixture file: %v", err)
	}

	reg := NewRegistry()
	runner := NewRunner(reg, NewApprovalManager(), nil, nil, nil)

	var (
		mu         sync.Mutex
		toolSteps  int
		summaryHit bool
	)

	runner.newToolModelFn = func(ctx context.Context, cfg domain.LLMConfig, tools []*schema.ToolInfo) (einoModel.ToolCallingChatModel, string, error) {
		if len(tools) == 0 {
			// Tool-free grace-window timeout summary synthesis
			return &fakeToolModel{
				streamFn: func(ctx context.Context, input []*schema.Message) (*schema.StreamReader[*schema.Message], error) {
					mu.Lock()
					summaryHit = true
					mu.Unlock()
					return streamMessages(
						schema.AssistantMessage("已核查 notes.txt，发现 alpha=42 和 beta=99，后续步骤待恢复。", nil),
					), nil
				},
			}, "openai", nil
		}

		return &fakeToolModel{
			streamFn: func(ctx context.Context, input []*schema.Message) (*schema.StreamReader[*schema.Message], error) {
				mu.Lock()
				toolSteps++
				step := toolSteps
				mu.Unlock()
				if step == 1 {
					return streamMessages(
						schema.AssistantMessage("先读取 notes.txt 检查内容。", []schema.ToolCall{
							{
								ID:   "call_1",
								Type: "function",
								Function: schema.FunctionCall{
									Name:      "read_file",
									Arguments: `{"path":"notes.txt"}`,
								},
							},
						}),
					), nil
				}
				// Step 2 stalls until soft deadline fires
				<-ctx.Done()
				return nil, ctx.Err()
			},
		}, "openai", nil
	}

	parentCtx, parentCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer parentCancel()

	var (
		streamed   strings.Builder
		checkpoint map[string]any
	)
	reply, err := runner.Run(parentCtx, RunRequest{
		ConversationID: "conv_to_1",
		MessageID:      "msg_to_1",
		TaskRunID:      "run_to_1",
		Agent:          &domain.Agent{ID: "agent_1", Name: "研究助手"},
		HarnessConfig: domain.HarnessConfig{
			Enabled:        true,
			ApprovalPolicy: domain.HarnessApprovalAskWrites,
			WorkingDir:     tmpDir,
			MaxSteps:       5,
			ToolGroups:     []string{"filesystem"},
		},
		Messages: []domain.LLMMessage{
			{Role: "user", Parts: []domain.Part{{Kind: "text", Text: "请分析 notes.txt 并给出完整报告"}}},
		},
		SoftDeadline:   time.Now().Add(120 * time.Millisecond),
		OriginalPrompt: "请分析 notes.txt 并给出完整报告",
	}, Callbacks{
		OnTextDelta: func(delta string) error {
			streamed.WriteString(delta)
			return nil
		},
		OnDataPart: func(data map[string]any) error {
			if kind, _ := data["kind"].(string); kind == "task_checkpoint" {
				checkpoint = data
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("expected graceful timeout fallback without error, got %v", err)
	}
	if !summaryHit {
		t.Fatalf("expected grace-window LLM timeout summary to run")
	}
	if !strings.Contains(reply, "alpha=42") || !strings.Contains(reply, TimeoutFallbackMarker) || !strings.Contains(reply, "继续") {
		t.Fatalf("expected processed results and resume hint in fallback reply, got %q", reply)
	}
	if streamed.String() != reply {
		t.Fatalf("expected streamed output to match reply")
	}
	if checkpoint == nil {
		t.Fatalf("expected task_checkpoint DataPart to be emitted")
	}
	if to, _ := checkpoint["timed_out"].(bool); !to {
		t.Fatalf("expected timed_out=true in checkpoint, got %+v", checkpoint)
	}
	if orig, _ := checkpoint["original_prompt"].(string); orig != "请分析 notes.txt 并给出完整报告" {
		t.Fatalf("unexpected original_prompt in checkpoint: %q", orig)
	}
	rawTraj, _ := json.Marshal(checkpoint["trajectory"])
	var traj domain.CheckpointTrajectory
	if err := json.Unmarshal(rawTraj, &traj); err != nil {
		t.Fatalf("unmarshal trajectory: %v", err)
	}
	if traj.CompletedSteps != 1 || len(traj.ToolSteps) != 1 || traj.ToolSteps[0].ToolName != "read_file" {
		t.Fatalf("unexpected trajectory steps: %+v", traj)
	}
	if !strings.Contains(traj.ToolSteps[0].Output, "alpha=42") {
		t.Fatalf("expected tool step output in trajectory, got %+v", traj.ToolSteps[0])
	}

	// Now verify resuming from that checkpoint injects breakpoint progress into the LLM prompt.
	cp := &domain.TaskCheckpoint{
		ID:             "ckpt_1",
		OriginalPrompt: origPromptFromTraj(traj),
		PartialText:    traj.PartialText,
		TrajectoryJSON: string(rawTraj),
		CompletedSteps: traj.CompletedSteps,
		MaxSteps:       traj.MaxSteps,
		ResumeCount:    0,
	}

	var resumedSystemPrompt string
	runner.newToolModelFn = func(ctx context.Context, cfg domain.LLMConfig, tools []*schema.ToolInfo) (einoModel.ToolCallingChatModel, string, error) {
		return &fakeToolModel{
			streamFn: func(ctx context.Context, input []*schema.Message) (*schema.StreamReader[*schema.Message], error) {
				if len(input) > 0 {
					resumedSystemPrompt = input[0].Content
				}
				return streamMessages(schema.AssistantMessage("已从断点继续并完成全部报告。", nil)), nil
			},
		}, "openai", nil
	}

	resumedReply, err := runner.Run(context.Background(), RunRequest{
		ConversationID: "conv_to_1",
		MessageID:      "msg_to_2",
		TaskRunID:      "run_to_2",
		Agent:          &domain.Agent{ID: "agent_1", Name: "研究助手"},
		HarnessConfig: domain.HarnessConfig{
			Enabled:        true,
			ApprovalPolicy: domain.HarnessApprovalAskWrites,
			WorkingDir:     tmpDir,
			MaxSteps:       5,
			ToolGroups:     []string{"filesystem"},
		},
		Messages: []domain.LLMMessage{
			{Role: "user", Parts: []domain.Part{{Kind: "text", Text: "继续"}}},
		},
		ResumeCheckpoint: cp,
		ResumeExtraNote:  "顺便总结 beta 指标",
	}, Callbacks{})
	if err != nil {
		t.Fatalf("resumed Run failed: %v", err)
	}
	if !strings.Contains(resumedReply, "从断点继续") {
		t.Fatalf("unexpected resumed reply: %q", resumedReply)
	}
	for _, mustContain := range []string{"断点恢复模式", "请分析 notes.txt 并给出完整报告", "read_file", "alpha=42", "顺便总结 beta 指标"} {
		if !strings.Contains(resumedSystemPrompt, mustContain) {
			t.Fatalf("expected resumed system prompt to contain %q, got:\n%s", mustContain, resumedSystemPrompt)
		}
	}
}

func origPromptFromTraj(t domain.CheckpointTrajectory) string {
	return t.OriginalUserPrompt
}

func TestRunnerApprovalWaitTimeoutTriggersFallbackNotRejection(t *testing.T) {
	tmpDir := t.TempDir()
	reg := NewRegistry()
	runner := NewRunner(reg, NewApprovalManager(), nil, nil, nil)

	runner.newToolModelFn = func(ctx context.Context, cfg domain.LLMConfig, tools []*schema.ToolInfo) (einoModel.ToolCallingChatModel, string, error) {
		if len(tools) == 0 {
			// Force deterministic fallback path
			return nil, "openai", errors.New("skip llm summary")
		}
		return &fakeToolModel{
			streamFn: func(ctx context.Context, input []*schema.Message) (*schema.StreamReader[*schema.Message], error) {
				return streamMessages(schema.AssistantMessage("", []schema.ToolCall{
					{
						ID:   "call_write",
						Type: "function",
						Function: schema.FunctionCall{
							Name:      "write_file",
							Arguments: `{"path":"out.txt","content":"hello"}`,
						},
					},
				})), nil
			},
		}, "openai", nil
	}

	var toolStatuses []string
	var checkpoint map[string]any

	reply, err := runner.Run(context.Background(), RunRequest{
		ConversationID: "conv_appr_to",
		Agent:          &domain.Agent{ID: "agent_1", Name: "操作助手"},
		HarnessConfig: domain.HarnessConfig{
			Enabled:        true,
			ApprovalPolicy: domain.HarnessApprovalAskWrites,
			WorkingDir:     tmpDir,
			MaxSteps:       3,
			ToolGroups:     []string{"filesystem"},
		},
		Messages: []domain.LLMMessage{
			{Role: "user", Parts: []domain.Part{{Kind: "text", Text: "写入 out.txt"}}},
		},
		SoftDeadline: time.Now().Add(100 * time.Millisecond),
	}, Callbacks{
		OnToolEvent: func(ev ToolEvent) error {
			toolStatuses = append(toolStatuses, ev.Status)
			return nil
		},
		OnDataPart: func(data map[string]any) error {
			if kind, _ := data["kind"].(string); kind == "task_checkpoint" {
				checkpoint = data
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("expected timeout fallback, got error: %v", err)
	}
	if !strings.Contains(reply, "超时暂停") || !strings.Contains(reply, "继续") {
		t.Fatalf("expected deterministic timeout fallback mentioning paused step and continue hint, got %q", reply)
	}
	sawTimedOut := false
	for _, st := range toolStatuses {
		if st == "rejected" {
			t.Fatalf("approval wait timeout must not be classified as user rejection, statuses=%v", toolStatuses)
		}
		if st == "timed_out" {
			sawTimedOut = true
		}
	}
	if !sawTimedOut {
		t.Fatalf("expected timed_out tool event status, got %v", toolStatuses)
	}
	if checkpoint == nil {
		t.Fatalf("expected task_checkpoint DataPart on approval timeout")
	}
}

func TestRunnerUserCancelDoesNotEmitTimeoutFallback(t *testing.T) {
	reg := NewRegistry()
	runner := NewRunner(reg, NewApprovalManager(), nil, nil, nil)
	runner.newToolModelFn = func(ctx context.Context, cfg domain.LLMConfig, tools []*schema.ToolInfo) (einoModel.ToolCallingChatModel, string, error) {
		return &fakeToolModel{
			streamFn: func(ctx context.Context, input []*schema.Message) (*schema.StreamReader[*schema.Message], error) {
				<-ctx.Done()
				return nil, ctx.Err()
			},
		}, "openai", nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()

	var emittedCheckpoint bool
	_, err := runner.Run(ctx, RunRequest{
		ConversationID: "conv_cancel",
		Agent:          &domain.Agent{ID: "agent_1", Name: "助手"},
		HarnessConfig:  domain.DefaultHarnessConfig(),
		Messages:       []domain.LLMMessage{{Role: "user", Parts: []domain.Part{{Kind: "text", Text: "hello"}}}},
		SoftDeadline:   time.Now().Add(10 * time.Second),
	}, Callbacks{
		OnDataPart: func(data map[string]any) error {
			if kind, _ := data["kind"].(string); kind == "task_checkpoint" {
				emittedCheckpoint = true
			}
			return nil
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if emittedCheckpoint {
		t.Fatalf("user cancellation must not emit a timeout checkpoint")
	}
}
