package http_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	a2acli "github.com/a2a-think-tank/backend/internal/a2a/client"
	"github.com/a2a-think-tank/backend/internal/a2a/hosted"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/harness"
	"github.com/a2a-think-tank/backend/internal/llm"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/security"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/a2a-think-tank/backend/internal/storage"
	transporthttp "github.com/a2a-think-tank/backend/internal/transport/http"
	"github.com/a2a-think-tank/backend/internal/ws"
	"github.com/gorilla/websocket"
)

func TestHarnessEndToEndApprovalsSafetyAndToolLoop(t *testing.T) {
	tmpDir := t.TempDir()
	workDir := filepath.Join(tmpDir, "workspace")
	_ = os.MkdirAll(workDir, 0o755)

	db, err := repository.OpenSQLite(filepath.Join(tmpDir, "harness.db"), false)
	if err != nil {
		t.Fatalf("OpenSQLite failed: %v", err)
	}

	diskStorage := storage.NewLocalDiskStorage(filepath.Join(tmpDir, "attachments"))
	secretBox, _ := security.NewSecretBox(tmpDir)
	agentRepo := repository.NewAgentRepo(db)
	convRepo := repository.NewConversationRepo(db)
	msgRepo := repository.NewMessageRepo(db)
	runRepo := repository.NewTaskRunRepo(db)
	attRepo := repository.NewAttachmentRepo(db)
	memRepo := repository.NewMemoryRepo(db)
	settingRepo := repository.NewSettingRepo(db)
	toolExecRepo := repository.NewToolExecutionRepo(db)
	hub := ws.NewHub()

	var serverURL string
	a2aClient := a2acli.New()
	agentSvc := service.NewAgentService(agentRepo, func() string { return serverURL }, a2aClient, secretBox)
	llmProvider := llm.NewEinoProvider(settingRepo)
	fileSvc := service.NewFileService(attRepo, diskStorage)
	memorySvc := service.NewMemoryService(memRepo, convRepo, msgRepo, llmProvider)
	harnessRunner := harness.NewRunner(
		harness.NewRegistry(),
		harness.NewApprovalManager(),
		toolExecRepo,
		llmProvider,
		fileSvc.Upload,
	)
	hostedSrv := hosted.NewServer(agentSvc, llmProvider, harnessRunner)
	chatSvc := service.NewChatService(agentSvc, convRepo, msgRepo, runRepo, fileSvc, memorySvc, a2aClient, hub)

	router := transporthttp.NewRouter(transporthttp.Dependencies{
		DB:            db,
		Hub:           hub,
		AgentSvc:      agentSvc,
		ChatSvc:       chatSvc,
		FileSvc:       fileSvc,
		MemorySvc:     memorySvc,
		HarnessRunner: harnessRunner,
		SettingRepo:   settingRepo,
		Debug:         false,
		Version:       "test-harness",
	})
	hostedSrv.RegisterRoutes(router)

	srv := httptest.NewServer(router)
	defer srv.Close()
	serverURL = srv.URL

	// 1. Verify GET /api/v1/harness/status
	statusResp, err := http.Get(srv.URL + "/api/v1/harness/status")
	if err != nil || statusResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /harness/status failed: %v", err)
	}
	var statusBody struct {
		Tools []harness.ToolCatalogItem `json:"tools"`
	}
	_ = json.NewDecoder(statusResp.Body).Decode(&statusBody)
	_ = statusResp.Body.Close()
	if len(statusBody.Tools) < 15 {
		t.Fatalf("expected >=15 harness tools in catalog, got %d", len(statusBody.Tools))
	}

	// 2. Configure mock provider & create preset Mac Operator agent
	putJSON(t, srv.URL+"/api/v1/settings", map[string]string{"llm_provider": "mock"}, http.StatusOK)

	preset := postJSON[domain.Agent](t, srv.URL+"/api/v1/harness/preset-agent", map[string]any{}, http.StatusCreated)
	if preset.HarnessConfig == nil || !preset.HarnessConfig.Enabled {
		t.Fatalf("expected preset agent to have harness enabled, got %+v", preset)
	}
	if !strings.Contains(preset.AgentCardJSON, "macos-control") {
		t.Fatalf("expected preset AgentCard to advertise macos-control tag, got %s", preset.AgentCardJSON)
	}

	// Point working_dir to tmp workDir for clean test isolation
	hc := *preset.HarnessConfig
	hc.WorkingDir = workDir
	putJSON(t, srv.URL+"/api/v1/agents/"+preset.ID, map[string]any{
		"harness_config": hc,
	}, http.StatusOK)

	conv := postJSON[domain.Conversation](t, srv.URL+"/api/v1/conversations/direct", map[string]string{
		"agent_id": preset.ID,
	}, http.StatusOK)

	// 3. Read-only tool (system_info) auto-runs under ask_writes policy
	replyRead, toolEventsRead := sendHarnessMessage(t, srv.URL, conv.ID, `[HARNESS_CALL:system_info:{}]`, nil)
	if !strings.Contains(replyRead, "system_info") || len(toolEventsRead) == 0 {
		t.Fatalf("expected auto-executed system_info tool, reply=%q events=%v", replyRead, toolEventsRead)
	}

	// 4. Shell execution triggers awaiting_approval -> approve_session -> executes command
	approvedOnce := false
	replyShell, toolEventsShell := sendHarnessMessage(t, srv.URL, conv.ID,
		`[HARNESS_CALL:run_shell:{"command":"echo hello_from_harness"}]`,
		func(approvalID string) {
			approvedOnce = true
			postJSON[map[string]any](t, srv.URL+"/api/v1/harness/approvals/"+approvalID, map[string]any{
				"decision": "approve_session",
			}, http.StatusOK)
		},
	)
	if !approvedOnce {
		t.Fatalf("expected run_shell to pause for user approval under ask_writes")
	}
	if !strings.Contains(replyShell, "hello_from_harness") {
		t.Fatalf("expected shell output in reply, got %q (events=%v)", replyShell, toolEventsShell)
	}

	// 5. Subsequent write_file auto-executes because user chose approve_session
	writePrompt := `[HARNESS_CALL:write_file:{"path":"created.txt","content":"harness wrote this!"}]`
	replyWrite, _ := sendHarnessMessage(t, srv.URL, conv.ID, writePrompt, func(approvalID string) {
		t.Errorf("unexpected approval prompt %s after approve_session was granted", approvalID)
	})
	if !strings.Contains(replyWrite, "created.txt") {
		t.Fatalf("expected write_file reply, got %q", replyWrite)
	}
	diskContent, err := os.ReadFile(filepath.Join(workDir, "created.txt"))
	if err != nil || string(diskContent) != "harness wrote this!" {
		t.Fatalf("expected created.txt on disk, err=%v content=%q", err, string(diskContent))
	}

	// 6. Catastrophic command is hard-blocked EVEN under session auto-approve
	replyBlocked, eventsBlocked := sendHarnessMessage(t, srv.URL, conv.ID,
		`[HARNESS_CALL:run_shell:{"command":"rm -rf /"}]`,
		func(approvalID string) {
			t.Errorf("catastrophic command should be hard-blocked, not asked for approval")
		},
	)
	if !strings.Contains(replyBlocked, "安全护栏拦截") {
		t.Fatalf("expected blocked notice in reply, got %q (events=%v)", replyBlocked, eventsBlocked)
	}

	// 7. Verify message persistence preserves tool_events in parts_json AND audit log recorded all runs
	msgsResp, err := http.Get(srv.URL + "/api/v1/conversations/" + conv.ID + "/messages")
	if err != nil || msgsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET messages failed: %v", err)
	}
	var msgList struct {
		Items []domain.Message `json:"items"`
	}
	_ = json.NewDecoder(msgsResp.Body).Decode(&msgList)
	_ = msgsResp.Body.Close()
	foundPersistedTools := false
	for _, m := range msgList.Items {
		if strings.Contains(m.PartsJSON, `"tool_events"`) {
			foundPersistedTools = true
			break
		}
	}
	if !foundPersistedTools {
		t.Fatalf("expected persisted tool_events data part in conversation messages")
	}

	execResp, err := http.Get(srv.URL + "/api/v1/harness/executions?conversation_id=" + conv.ID)
	if err != nil || execResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /harness/executions failed: %v", err)
	}
	var execList struct {
		Items []domain.ToolExecution `json:"items"`
	}
	_ = json.NewDecoder(execResp.Body).Decode(&execList)
	_ = execResp.Body.Close()
	if len(execList.Items) < 4 {
		t.Fatalf("expected >=4 audit execution rows, got %d", len(execList.Items))
	}

	// 8. Real multi-step OpenAI SSE streaming tool-calling loop with Eino ChatModel.WithTools
	var llmCallCount atomic.Int32
	fakeToolLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		turn := llmCallCount.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		if turn == 1 {
			// Stream a tool call split across two SSE deltas (ID+name, then arguments)
			c1 := map[string]any{
				"id": "chatcmpl-1", "object": "chat.completion.chunk", "created": time.Now().Unix(), "model": "tool-model",
				"choices": []map[string]any{{
					"index": 0,
					"delta": map[string]any{
						"role": "assistant",
						"tool_calls": []map[string]any{{
							"index": 0,
							"id":    "call_read_1",
							"type":  "function",
							"function": map[string]any{
								"name":      "read_file",
								"arguments": `{"path":`,
							},
						}},
					},
					"finish_reason": nil,
				}},
			}
			c2 := map[string]any{
				"id": "chatcmpl-1", "object": "chat.completion.chunk", "created": time.Now().Unix(), "model": "tool-model",
				"choices": []map[string]any{{
					"index": 0,
					"delta": map[string]any{
						"tool_calls": []map[string]any{{
							"index": 0,
							"function": map[string]any{
								"arguments": `"created.txt"}`,
							},
						}},
					},
					"finish_reason": "tool_calls",
				}},
			}
			b1, _ := json.Marshal(c1)
			b2, _ := json.Marshal(c2)
			_, _ = w.Write([]byte("data: " + string(b1) + "\n\n"))
			_, _ = w.Write([]byte("data: " + string(b2) + "\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			return
		}
		// Turn 2: confirm tool result was sent back in messages and reply with final answer
		var reqBody struct {
			Messages []map[string]any `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		sawToolResult := false
		for _, m := range reqBody.Messages {
			if role, _ := m["role"].(string); role == "tool" {
				if content, _ := m["content"].(string); strings.Contains(content, "harness wrote this!") {
					sawToolResult = true
				}
			}
		}
		finalText := "工具结果未收到"
		if sawToolResult {
			finalText = "已读取文件 created.txt，内容为：harness wrote this!"
		}
		cFinal := map[string]any{
			"id": "chatcmpl-2", "object": "chat.completion.chunk", "created": time.Now().Unix(), "model": "tool-model",
			"choices": []map[string]any{{
				"index":         0,
				"delta":         map[string]any{"role": "assistant", "content": finalText},
				"finish_reason": "stop",
			}},
		}
		bf, _ := json.Marshal(cFinal)
		_, _ = w.Write([]byte("data: " + string(bf) + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer fakeToolLLM.Close()

	einoAgent := postJSON[domain.Agent](t, srv.URL+"/api/v1/agents", map[string]any{
		"type":           "hosted",
		"name":           "Eino 工具循环测试员",
		"model_provider": "custom",
		"model_base_url": fakeToolLLM.URL,
		"model_api_key":  "sk-test",
		"model_name":     "tool-model",
		"harness_config": map[string]any{
			"enabled":         true,
			"approval_policy": "ask_writes",
			"working_dir":     workDir,
			"tool_groups":     []string{"filesystem"},
		},
	}, http.StatusCreated)
	einoConv := postJSON[domain.Conversation](t, srv.URL+"/api/v1/conversations/direct", map[string]string{
		"agent_id": einoAgent.ID,
	}, http.StatusOK)

	replyEino, eventsEino := sendHarnessMessage(t, srv.URL, einoConv.ID, "请帮我读取 created.txt 的内容", nil)
	if !strings.Contains(replyEino, "harness wrote this!") {
		t.Fatalf("expected multi-step Eino tool loop reply containing file contents, got %q (events=%v)", replyEino, eventsEino)
	}
	if llmCallCount.Load() != 2 {
		t.Fatalf("expected 2 LLM calls in ReAct loop, got %d", llmCallCount.Load())
	}
}

func TestConversationWorkingDirE2E(t *testing.T) {
	tmpDir := t.TempDir()
	db, err := repository.OpenSQLite(filepath.Join(tmpDir, "workspace.db"), false)
	if err != nil {
		t.Fatalf("OpenSQLite failed: %v", err)
	}

	diskStorage := storage.NewLocalDiskStorage(filepath.Join(tmpDir, "attachments"))
	secretBox, _ := security.NewSecretBox(tmpDir)
	agentRepo := repository.NewAgentRepo(db)
	convRepo := repository.NewConversationRepo(db)
	msgRepo := repository.NewMessageRepo(db)
	runRepo := repository.NewTaskRunRepo(db)
	attRepo := repository.NewAttachmentRepo(db)
	memRepo := repository.NewMemoryRepo(db)
	settingRepo := repository.NewSettingRepo(db)
	toolExecRepo := repository.NewToolExecutionRepo(db)
	hub := ws.NewHub()

	var serverURL string
	a2aClient := a2acli.New()
	agentSvc := service.NewAgentService(agentRepo, func() string { return serverURL }, a2aClient, secretBox)
	llmProvider := llm.NewEinoProvider(settingRepo)
	fileSvc := service.NewFileService(attRepo, diskStorage)
	memorySvc := service.NewMemoryService(memRepo, convRepo, msgRepo, llmProvider)
	harnessRunner := harness.NewRunner(
		harness.NewRegistry(),
		harness.NewApprovalManager(),
		toolExecRepo,
		llmProvider,
		fileSvc.Upload,
	)
	hostedSrv := hosted.NewServer(agentSvc, llmProvider, harnessRunner)
	chatSvc := service.NewChatService(agentSvc, convRepo, msgRepo, runRepo, fileSvc, memorySvc, a2aClient, hub)

	router := transporthttp.NewRouter(transporthttp.Dependencies{
		DB:            db,
		Hub:           hub,
		AgentSvc:      agentSvc,
		ChatSvc:       chatSvc,
		FileSvc:       fileSvc,
		MemorySvc:     memorySvc,
		HarnessRunner: harnessRunner,
		SettingRepo:   settingRepo,
		Debug:         false,
		Version:       "test-workspace",
	})
	hostedSrv.RegisterRoutes(router)

	srv := httptest.NewServer(router)
	defer srv.Close()
	serverURL = srv.URL

	putJSON(t, srv.URL+"/api/v1/settings", map[string]string{"llm_provider": "mock"}, http.StatusOK)

	defaultDir := t.TempDir()
	workspaceA := t.TempDir()
	workspaceB := t.TempDir()
	if err := os.WriteFile(filepath.Join(defaultDir, "marker.txt"), []byte("FROM_DEFAULT"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspaceA, "marker.txt"), []byte("FROM_WORKSPACE_A"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspaceB, "marker.txt"), []byte("FROM_WORKSPACE_B"), 0o644); err != nil {
		t.Fatal(err)
	}

	agent := postJSON[domain.Agent](t, srv.URL+"/api/v1/agents", map[string]any{
		"type":           "hosted",
		"name":           "工作空间测试 Agent",
		"model_provider": "mock",
		"harness_config": map[string]any{
			"enabled":         true,
			"approval_policy": "ask_writes",
			"working_dir":     defaultDir,
			"tool_groups":     []string{"filesystem", "shell"},
		},
	}, http.StatusCreated)

	conv := postJSON[domain.Conversation](t, srv.URL+"/api/v1/conversations/direct", map[string]string{
		"agent_id": agent.ID,
	}, http.StatusOK)
	if conv.WorkingDir != "" {
		t.Fatalf("expected initial conversation working_dir empty, got %q", conv.WorkingDir)
	}

	// 1. Non-existent directory must be rejected with 400
	badBody, _ := json.Marshal(map[string]string{"working_dir": filepath.Join(workspaceA, "does-not-exist-dir")})
	badReq, _ := http.NewRequest(http.MethodPatch, srv.URL+"/api/v1/conversations/"+conv.ID, bytes.NewReader(badBody))
	badReq.Header.Set("Content-Type", "application/json")
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatalf("patch bad dir failed: %v", err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-existent working_dir, got %d", badResp.StatusCode)
	}

	patchWorkingDir := func(convID, dir string) domain.Conversation {
		t.Helper()
		b, _ := json.Marshal(map[string]string{"working_dir": dir})
		req, _ := http.NewRequest(http.MethodPatch, srv.URL+"/api/v1/conversations/"+convID, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("patch working_dir failed: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 patching working_dir=%q, got %d", dir, resp.StatusCode)
		}
		var out domain.Conversation
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode updated conversation: %v", err)
		}
		return out
	}

	// 2. Point direct conversation to workspaceA and verify read_file reads from workspaceA (overriding agent default)
	updatedA := patchWorkingDir(conv.ID, workspaceA)
	if updatedA.WorkingDir != workspaceA {
		t.Fatalf("expected working_dir=%q, got %q", workspaceA, updatedA.WorkingDir)
	}
	replyA, _ := sendHarnessMessage(t, srv.URL, conv.ID, `[HARNESS_CALL:read_file:{"path":"marker.txt"}]`, nil)
	if !strings.Contains(replyA, "FROM_WORKSPACE_A") {
		t.Fatalf("expected read_file to read from workspaceA, got %q", replyA)
	}

	// 3. Switch same conversation to workspaceB and verify immediate switch
	updatedB := patchWorkingDir(conv.ID, workspaceB)
	if updatedB.WorkingDir != workspaceB {
		t.Fatalf("expected working_dir=%q, got %q", workspaceB, updatedB.WorkingDir)
	}
	replyB, _ := sendHarnessMessage(t, srv.URL, conv.ID, `[HARNESS_CALL:read_file:{"path":"marker.txt"}]`, nil)
	if !strings.Contains(replyB, "FROM_WORKSPACE_B") {
		t.Fatalf("expected read_file to read from workspaceB, got %q", replyB)
	}

	// 4. Clear conversation working_dir and verify fallback to agent's defaultDir
	cleared := patchWorkingDir(conv.ID, "")
	if cleared.WorkingDir != "" {
		t.Fatalf("expected cleared working_dir empty, got %q", cleared.WorkingDir)
	}
	replyDefault, _ := sendHarnessMessage(t, srv.URL, conv.ID, `[HARNESS_CALL:read_file:{"path":"marker.txt"}]`, nil)
	if !strings.Contains(replyDefault, "FROM_DEFAULT") {
		t.Fatalf("expected read_file to fall back to agent defaultDir, got %q", replyDefault)
	}

	// 5. Group conversation also persists and applies per-conversation working_dir
	groupConv := postJSON[domain.Conversation](t, srv.URL+"/api/v1/conversations", map[string]any{
		"title":       "空间测试群",
		"group_mode":  "broadcast",
		"working_dir": workspaceA,
		"member_ids":  []string{agent.ID},
	}, http.StatusCreated)
	if groupConv.WorkingDir != workspaceA {
		t.Fatalf("expected group working_dir=%q, got %q", workspaceA, groupConv.WorkingDir)
	}
	replyGroup, _ := sendHarnessMessage(t, srv.URL, groupConv.ID, `[HARNESS_CALL:read_file:{"path":"marker.txt"}]`, nil)
	if !strings.Contains(replyGroup, "FROM_WORKSPACE_A") {
		t.Fatalf("expected group read_file to use group workspaceA, got %q", replyGroup)
	}
}

func sendHarnessMessage(
	t *testing.T,
	baseURL, convID, text string,
	onApproval func(approvalID string),
) (string, []map[string]any) {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(baseURL, "http") + "/api/v1/ws?conversation_id=" + convID
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("ws dial failed: %v", err)
	}
	defer conn.Close()

	_ = postJSON[service.SendMessageResult](t, baseURL+"/api/v1/conversations/"+convID+"/messages", map[string]any{
		"text": text,
	}, http.StatusAccepted)

	var got strings.Builder
	var toolEvents []map[string]any
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("ws read failed: %v", err)
		}
		var env struct {
			Event string         `json:"event"`
			Data  map[string]any `json:"data"`
		}
		_ = json.Unmarshal(raw, &env)
		switch env.Event {
		case "harness.tool_event":
			toolEvents = append(toolEvents, env.Data)
			if st, _ := env.Data["status"].(string); st == "awaiting_approval" {
				if apprID, _ := env.Data["approval_id"].(string); apprID != "" && onApproval != nil {
					go onApproval(apprID)
				}
			}
		case "message.delta":
			if d, ok := env.Data["delta"].(string); ok {
				got.WriteString(d)
			}
		case "message.error":
			t.Fatalf("received message.error: %v", env.Data)
		case "message.done":
			return got.String(), toolEvents
		}
	}
}
