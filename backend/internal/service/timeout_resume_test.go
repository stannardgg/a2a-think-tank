package service

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2aproject/a2a-go/a2a"
)

type scriptedA2AClient struct {
	mu      sync.Mutex
	handler func(ctx context.Context, agent *domain.Agent, parts []domain.Part, metadata map[string]any) (<-chan domain.A2AStreamEvent, error)
}

func (c *scriptedA2AClient) DiscoverCard(ctx context.Context, baseURL string, authHeader string) (*a2a.AgentCard, string, error) {
	return &a2a.AgentCard{Name: "Remote Mock", URL: baseURL}, `{"name":"Remote Mock"}`, nil
}

func (c *scriptedA2AClient) SendStreamingMessage(
	ctx context.Context,
	agent *domain.Agent,
	authHeader string,
	contextID string,
	parts []domain.Part,
	metadata map[string]any,
) (<-chan domain.A2AStreamEvent, error) {
	c.mu.Lock()
	h := c.handler
	c.mu.Unlock()
	return h(ctx, agent, parts, metadata)
}

func (c *scriptedA2AClient) CancelTask(ctx context.Context, agent *domain.Agent, authHeader string, taskID string) error {
	return nil
}

type captureEventPub struct {
	mu     sync.Mutex
	events []domain.StreamEnvelope
}

func (p *captureEventPub) Publish(conversationID string, env domain.StreamEnvelope) {
	p.mu.Lock()
	p.events = append(p.events, env)
	p.mu.Unlock()
}

func (p *captureEventPub) snapshot() []domain.StreamEnvelope {
	p.mu.Lock()
	defer p.mu.Unlock()
	cp := make([]domain.StreamEnvelope, len(p.events))
	copy(cp, p.events)
	return cp
}

func setupTimeoutResumeTestEnv(t *testing.T, cli domain.A2AClient) (*ChatService, *AgentService, *repository.SettingRepo, *captureEventPub) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := repository.OpenSQLite(dbPath, false)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = repository.CloseSQLite(db) })

	agentRepo := repository.NewAgentRepo(db)
	convRepo := repository.NewConversationRepo(db)
	msgRepo := repository.NewMessageRepo(db)
	runRepo := repository.NewTaskRunRepo(db)
	cpRepo := repository.NewTaskCheckpointRepo(db)
	settingRepo := repository.NewSettingRepo(db)

	pub := &captureEventPub{}
	agentSvc := NewAgentService(agentRepo, func() string { return "http://127.0.0.1:18080" }, cli, nil)
	chatSvc := NewChatService(agentSvc, convRepo, msgRepo, runRepo, nil, nil, cli, pub)
	chatSvc.SetCheckpointRepo(cpRepo)
	chatSvc.SetSettingRepo(settingRepo)
	t.Cleanup(func() { chatSvc.Shutdown(context.Background()) })

	return chatSvc, agentSvc, settingRepo, pub
}

func waitForMessageTerminal(t *testing.T, chatSvc *ChatService, convID, msgID string, maxWait time.Duration) domain.Message {
	t.Helper()
	deadline := time.Now().Add(maxWait)
	for time.Now().Before(deadline) {
		msgs, err := chatSvc.ListMessages(context.Background(), convID, 50, 0)
		if err == nil {
			for _, m := range msgs {
				if m.ID == msgID && m.Status != domain.MessageStatusStreaming && m.Status != domain.MessageStatusPending {
					return m
				}
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for message %s to reach terminal status", msgID)
	return domain.Message{}
}

func TestDefaultAgentWaitTimeoutIsTwoHours(t *testing.T) {
	cli := &scriptedA2AClient{}
	chatSvc, _, settingRepo, _ := setupTimeoutResumeTestEnv(t, cli)

	if domain.DefaultAgentWaitTimeout != 2*time.Hour {
		t.Fatalf("expected DefaultAgentWaitTimeout=2h, got %v", domain.DefaultAgentWaitTimeout)
	}
	if domain.DefaultAgentWaitTimeoutSec != 7200 {
		t.Fatalf("expected DefaultAgentWaitTimeoutSec=7200, got %d", domain.DefaultAgentWaitTimeoutSec)
	}
	if got := chatSvc.EffectiveAgentWaitTimeout(context.Background()); got != 2*time.Hour {
		t.Fatalf("expected default EffectiveAgentWaitTimeout=2h, got %v", got)
	}

	// Verify settingRepo override works and clamps to valid bounds.
	if err := settingRepo.SetMany(context.Background(), map[string]string{"agent_wait_timeout_sec": "10800"}); err != nil {
		t.Fatalf("set setting: %v", err)
	}
	if got := chatSvc.EffectiveAgentWaitTimeout(context.Background()); got != 3*time.Hour {
		t.Fatalf("expected overridden timeout 3h, got %v", got)
	}

	// Below minimum clamps to 60s.
	if err := settingRepo.SetMany(context.Background(), map[string]string{"agent_wait_timeout_sec": "5"}); err != nil {
		t.Fatalf("set setting: %v", err)
	}
	if got := chatSvc.EffectiveAgentWaitTimeout(context.Background()); got != 60*time.Second {
		t.Fatalf("expected clamped minimum timeout 60s, got %v", got)
	}
}

func TestParseResumeIntent(t *testing.T) {
	cases := []struct {
		input     string
		members   []string
		wantMatch bool
		wantExtra string
	}{
		{"继续", nil, true, ""},
		{"  继续！ ", nil, true, ""},
		{"继续执行。", nil, true, ""},
		{"恢复断点", nil, true, ""},
		{"continue", nil, true, ""},
		{"Resume!", nil, true, ""},
		{"@功能与契约 Agent 继续", []string{"功能与契约 Agent"}, true, ""},
		{"继续，重点补充安全模块", nil, true, "重点补充安全模块"},
		{"continue: finish section 3", nil, true, "finish section 3"},
		{"继续教育政策有哪些？", nil, false, ""},
		{"请帮我写一个排序算法", nil, false, ""},
		{"", nil, false, ""},
	}
	for _, tc := range cases {
		gotMatch, gotExtra := parseResumeIntent(tc.input, tc.members)
		if gotMatch != tc.wantMatch || gotExtra != tc.wantExtra {
			t.Errorf("parseResumeIntent(%q) = (%v, %q), want (%v, %q)",
				tc.input, gotMatch, gotExtra, tc.wantMatch, tc.wantExtra)
		}
	}
}

func TestDirectChatTimeoutFallbackAndChainedContinueResume(t *testing.T) {
	var (
		mu             sync.Mutex
		callCount      int
		capturedPrompt []string
		capturedMeta   []map[string]any
	)

	cli := &scriptedA2AClient{
		handler: func(ctx context.Context, agent *domain.Agent, parts []domain.Part, metadata map[string]any) (<-chan domain.A2AStreamEvent, error) {
			mu.Lock()
			callCount++
			call := callCount
			var txt string
			for _, p := range parts {
				txt += p.Text
			}
			capturedPrompt = append(capturedPrompt, txt)
			metaCopy := make(map[string]any, len(metadata))
			for k, v := range metadata {
				metaCopy[k] = v
			}
			capturedMeta = append(capturedMeta, metaCopy)
			mu.Unlock()

			ch := make(chan domain.A2AStreamEvent, 8)
			go func() {
				defer close(ch)
				switch call {
				case 1:
					// First call: emit completed tool + partial text, then stall until hard timeout.
					ch <- domain.A2AStreamEvent{
						TaskID: "task_1",
						DataParts: []map[string]any{
							{
								"kind":        "harness_event",
								"event_type":  "tool_result",
								"execution_id": "exec_1",
								"step_index":  1,
								"tool_name":   "read_file",
								"summary":     "读取 report.md",
								"status":      "completed",
								"output":      "part1_metric=99.5%",
							},
						},
					}
					ch <- domain.A2AStreamEvent{TaskID: "task_1", Delta: "已完成第一部分分析（指标 99.5%）。"}
					<-ctx.Done()
					ch <- domain.A2AStreamEvent{TaskID: "task_1", Err: ctx.Err(), Final: true}
				case 2:
					// Second call ("继续"): emits second stage progress, then times out AGAIN (chained checkpoint!).
					ch <- domain.A2AStreamEvent{TaskID: "task_2", Delta: "已续接完成第二部分分析。"}
					<-ctx.Done()
					ch <- domain.A2AStreamEvent{TaskID: "task_2", Err: ctx.Err(), Final: true}
				default:
					// Third call ("继续"): completes cleanly!
					ch <- domain.A2AStreamEvent{TaskID: "task_3", Delta: "已续接完成第三部分并输出最终完整结论。"}
					ch <- domain.A2AStreamEvent{TaskID: "task_3", State: a2a.TaskStateCompleted, Final: true}
				}
			}()
			return ch, nil
		},
	}

	chatSvc, agentSvc, _, pub := setupTimeoutResumeTestEnv(t, cli)
	chatSvc.SetAgentTimeoutPolicy(120*time.Millisecond, 50*time.Millisecond)

	// Create a remote agent so Layer-2 hard timeout fallback & A2A prompt enrichment are exercised end-to-end.
	agent, err := agentSvc.Create(context.Background(), CreateAgentInput{
		Type:        domain.AgentTypeRemote,
		Name:        "深度分析专家",
		EndpointURL: "http://127.0.0.1:19999",
	})
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}
	conv, err := chatSvc.GetOrCreateDirectConversation(context.Background(), agent.ID)
	if err != nil {
		t.Fatalf("create conv: %v", err)
	}

	// Turn 1: Original complex prompt -> times out with fallback output & checkpoint.
	res1, err := chatSvc.SendMessage(context.Background(), conv.ID, "请分三部分深度审计订单系统", nil, nil)
	if err != nil {
		t.Fatalf("SendMessage turn 1: %v", err)
	}
	msg1 := waitForMessageTerminal(t, chatSvc, conv.ID, res1.AgentMessages[0].Message.ID, 3*time.Second)
	if msg1.Status != domain.MessageStatusTimedOut {
		t.Fatalf("expected status=timed_out, got %s (err=%q)", msg1.Status, msg1.ErrorMessage)
	}
	text1 := extractPartsText(msg1.PartsJSON)
	for _, want := range []string{"已完成第一部分分析", "part1_metric=99.5%", "进度断点已自动保存", "继续"} {
		if !strings.Contains(text1, want) {
			t.Fatalf("expected turn 1 fallback output to contain %q, got:\n%s", want, text1)
		}
	}

	cps1, err := chatSvc.ListActiveCheckpoints(context.Background(), conv.ID)
	if err != nil || len(cps1) != 1 {
		t.Fatalf("expected 1 active checkpoint after turn 1, got len=%d err=%v", len(cps1), err)
	}
	if cps1[0].OriginalPrompt != "请分三部分深度审计订单系统" || cps1[0].ResumeCount != 0 {
		t.Fatalf("unexpected checkpoint 1: %+v", cps1[0])
	}

	// Verify WS published message.done with resumable=true (not message.error).
	sawDoneResumable := false
	for _, ev := range pub.snapshot() {
		if ev.Event == "message.done" && ev.MessageID == msg1.ID {
			if m, ok := ev.Data.(map[string]any); ok {
				if m["status"] == domain.MessageStatusTimedOut && m["resumable"] == true {
					sawDoneResumable = true
				}
			}
		}
	}
	if !sawDoneResumable {
		t.Fatalf("expected message.done event with status=timed_out and resumable=true")
	}

	// Turn 2: User inputs "继续" -> resumes checkpoint 1, times out again -> chained checkpoint 2.
	res2, err := chatSvc.SendMessage(context.Background(), conv.ID, "继续", nil, nil)
	if err != nil {
		t.Fatalf("SendMessage turn 2: %v", err)
	}
	msg2 := waitForMessageTerminal(t, chatSvc, conv.ID, res2.AgentMessages[0].Message.ID, 3*time.Second)
	if msg2.Status != domain.MessageStatusTimedOut {
		t.Fatalf("expected turn 2 status=timed_out, got %s", msg2.Status)
	}
	mu.Lock()
	prompt2 := capturedPrompt[1]
	mu.Unlock()
	for _, want := range []string{"断点恢复模式", "请分三部分深度审计订单系统", "已完成第一部分分析", "part1_metric=99.5%"} {
		if !strings.Contains(prompt2, want) {
			t.Fatalf("expected turn 2 prompt to contain %q, got:\n%s", want, prompt2)
		}
	}

	cps2, err := chatSvc.ListActiveCheckpoints(context.Background(), conv.ID)
	if err != nil || len(cps2) != 1 {
		t.Fatalf("expected 1 active chained checkpoint after turn 2, got len=%d err=%v", len(cps2), err)
	}
	if cps2[0].OriginalPrompt != "请分三部分深度审计订单系统" {
		t.Fatalf("chained checkpoint lost original prompt: got %q", cps2[0].OriginalPrompt)
	}
	if cps2[0].ResumeCount != 1 {
		t.Fatalf("expected ResumeCount=1 on chained checkpoint, got %d", cps2[0].ResumeCount)
	}

	// Turn 3: User inputs "继续，补齐第三部分" -> resumes chained checkpoint 2 and completes!
	res3, err := chatSvc.SendMessage(context.Background(), conv.ID, "继续，补齐第三部分", nil, nil)
	if err != nil {
		t.Fatalf("SendMessage turn 3: %v", err)
	}
	msg3 := waitForMessageTerminal(t, chatSvc, conv.ID, res3.AgentMessages[0].Message.ID, 3*time.Second)
	if msg3.Status != domain.MessageStatusCompleted {
		t.Fatalf("expected turn 3 status=completed, got %s", msg3.Status)
	}
	mu.Lock()
	prompt3 := capturedPrompt[2]
	mu.Unlock()
	for _, want := range []string{"第 2 次继续执行", "请分三部分深度审计订单系统", "已续接完成第二部分分析", "补齐第三部分"} {
		if !strings.Contains(prompt3, want) {
			t.Fatalf("expected turn 3 prompt to contain %q, got:\n%s", want, prompt3)
		}
	}

	cps3, err := chatSvc.ListActiveCheckpoints(context.Background(), conv.ID)
	if err != nil || len(cps3) != 0 {
		t.Fatalf("expected 0 active checkpoints after completion, got %d", len(cps3))
	}
}

func TestGroupMentionAndRoundRobinTimeoutResume(t *testing.T) {
	var (
		mu             sync.Mutex
		speakerCalls   = map[string]int{}
		speakerPrompts = map[string][]string{}
	)

	cli := &scriptedA2AClient{
		handler: func(ctx context.Context, agent *domain.Agent, parts []domain.Part, metadata map[string]any) (<-chan domain.A2AStreamEvent, error) {
			mu.Lock()
			speakerCalls[agent.Name]++
			n := speakerCalls[agent.Name]
			var txt string
			for _, p := range parts {
				txt += p.Text
			}
			speakerPrompts[agent.Name] = append(speakerPrompts[agent.Name], txt)
			mu.Unlock()

			ch := make(chan domain.A2AStreamEvent, 4)
			go func() {
				defer close(ch)
				if agent.Name == "专家B" && n == 1 {
					// Speaker B stalls on first attempt and times out after streaming partial output.
					ch <- domain.A2AStreamEvent{TaskID: "t_b1", Delta: "专家B前半段分析已完成。"}
					<-ctx.Done()
					ch <- domain.A2AStreamEvent{TaskID: "t_b1", Err: ctx.Err(), Final: true}
					return
				}
				ch <- domain.A2AStreamEvent{TaskID: "t_ok", Delta: agent.Name + " 已输出完整观点。"}
				ch <- domain.A2AStreamEvent{TaskID: "t_ok", State: a2a.TaskStateCompleted, Final: true}
			}()
			return ch, nil
		},
	}

	chatSvc, agentSvc, _, _ := setupTimeoutResumeTestEnv(t, cli)
	chatSvc.SetAgentTimeoutPolicy(120*time.Millisecond, 50*time.Millisecond)

	agA, _ := agentSvc.Create(context.Background(), CreateAgentInput{Type: domain.AgentTypeRemote, Name: "专家A", EndpointURL: "http://127.0.0.1:19991"})
	agB, _ := agentSvc.Create(context.Background(), CreateAgentInput{Type: domain.AgentTypeRemote, Name: "专家B", EndpointURL: "http://127.0.0.1:19992"})
	agC, _ := agentSvc.Create(context.Background(), CreateAgentInput{Type: domain.AgentTypeRemote, Name: "专家C", EndpointURL: "http://127.0.0.1:19993"})

	// 1. Round-Robin group: A completes, B times out -> C pauses; user sends "继续" -> B resumes & C runs!
	rrConv, err := chatSvc.CreateGroupConversation(context.Background(), CreateGroupInput{
		Title:     "轮流断点测试群",
		GroupMode: domain.GroupModeRoundRobin,
		MaxRounds: 1,
		MemberIDs: []string{agA.ID, agB.ID, agC.ID},
	})
	if err != nil {
		t.Fatalf("create rr group: %v", err)
	}

	rrRes1, err := chatSvc.SendMessage(context.Background(), rrConv.ID, "请评估新架构方案", nil, nil)
	if err != nil {
		t.Fatalf("send rr turn 1: %v", err)
	}
	msgA := waitForMessageTerminal(t, chatSvc, rrConv.ID, rrRes1.AgentMessages[0].Message.ID, 3*time.Second)
	msgB := waitForMessageTerminal(t, chatSvc, rrConv.ID, rrRes1.AgentMessages[1].Message.ID, 3*time.Second)
	msgC := waitForMessageTerminal(t, chatSvc, rrConv.ID, rrRes1.AgentMessages[2].Message.ID, 3*time.Second)

	if msgA.Status != domain.MessageStatusCompleted {
		t.Fatalf("expected A completed, got %s", msgA.Status)
	}
	if msgB.Status != domain.MessageStatusTimedOut {
		t.Fatalf("expected B timed_out, got %s", msgB.Status)
	}
	if msgC.Status != domain.MessageStatusCanceled {
		t.Fatalf("expected C paused/canceled while waiting on B timeout, got %s", msgC.Status)
	}

	// Send "继续": should resume B from checkpoint and then automatically run C (not re-run A!).
	rrRes2, err := chatSvc.SendMessage(context.Background(), rrConv.ID, "继续", nil, nil)
	if err != nil {
		t.Fatalf("send rr continue: %v", err)
	}
	if len(rrRes2.AgentMessages) != 2 {
		t.Fatalf("expected 2 resumed round-robin messages [B, C], got %d", len(rrRes2.AgentMessages))
	}
	msgB2 := waitForMessageTerminal(t, chatSvc, rrConv.ID, rrRes2.AgentMessages[0].Message.ID, 3*time.Second)
	msgC2 := waitForMessageTerminal(t, chatSvc, rrConv.ID, rrRes2.AgentMessages[1].Message.ID, 3*time.Second)
	if msgB2.Status != domain.MessageStatusCompleted || msgC2.Status != domain.MessageStatusCompleted {
		t.Fatalf("expected resumed B and C completed, got B=%s C=%s", msgB2.Status, msgC2.Status)
	}

	mu.Lock()
	callsA, callsB, callsC := speakerCalls["专家A"], speakerCalls["专家B"], speakerCalls["专家C"]
	bSecondPrompt := speakerPrompts["专家B"][1]
	mu.Unlock()
	if callsA != 1 || callsB != 2 || callsC != 1 {
		t.Fatalf("expected calls A=1 B=2 C=1, got A=%d B=%d C=%d", callsA, callsB, callsC)
	}
	if !strings.Contains(bSecondPrompt, "专家B前半段分析已完成") || !strings.Contains(bSecondPrompt, "请评估新架构方案") {
		t.Fatalf("expected B resume prompt to include original task and partial progress, got:\n%s", bSecondPrompt)
	}

	// 2. Mention group: "@专家B ..." times out -> user sends bare "继续" without @mention -> resumes B!
	mu.Lock()
	speakerCalls["专家B"] = 0
	mu.Unlock()

	mentionConv, err := chatSvc.CreateGroupConversation(context.Background(), CreateGroupInput{
		Title:     "点名断点测试群",
		GroupMode: domain.GroupModeMention,
		MemberIDs: []string{agA.ID, agB.ID},
	})
	if err != nil {
		t.Fatalf("create mention group: %v", err)
	}
	mRes1, err := chatSvc.SendMessage(context.Background(), mentionConv.ID, "@专家B 请审查支付接口", nil, []string{agB.ID})
	if err != nil {
		t.Fatalf("send mention turn 1: %v", err)
	}
	mMsg1 := waitForMessageTerminal(t, chatSvc, mentionConv.ID, mRes1.AgentMessages[0].Message.ID, 3*time.Second)
	if mMsg1.Status != domain.MessageStatusTimedOut {
		t.Fatalf("expected mention B timed_out, got %s", mMsg1.Status)
	}

	// Bare "继续" without @mention must resume B cleanly instead of failing mention validation!
	mRes2, err := chatSvc.SendMessage(context.Background(), mentionConv.ID, "继续", nil, nil)
	if err != nil {
		t.Fatalf("expected bare '继续' in mention group with active checkpoint to succeed, got %v", err)
	}
	if len(mRes2.AgentMessages) != 1 || *mRes2.AgentMessages[0].Message.SenderAgentID != agB.ID {
		t.Fatalf("expected bare '继续' to resume only 专家B, got %+v", mRes2.AgentMessages)
	}
	mMsg2 := waitForMessageTerminal(t, chatSvc, mentionConv.ID, mRes2.AgentMessages[0].Message.ID, 3*time.Second)
	if mMsg2.Status != domain.MessageStatusCompleted {
		t.Fatalf("expected resumed mention B completed, got %s", mMsg2.Status)
	}
}
