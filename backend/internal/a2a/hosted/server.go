package hosted

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/harness"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/a2aproject/a2a-go/a2a"
	"github.com/a2aproject/a2a-go/a2asrv"
	"github.com/a2aproject/a2a-go/a2asrv/eventqueue"
	"github.com/gin-gonic/gin"
)

// Server dynamically serves A2A AgentCard and JSON-RPC endpoints for hosted agents.
type Server struct {
	agentSvc      *service.AgentService
	llm           domain.LLMProvider
	harnessRunner *harness.Runner

	mu            sync.Mutex
	handlers      map[string]http.Handler
	history       map[string][]domain.LLMMessage // key: agentID + ":" + contextID
	activeCancels map[a2a.TaskID]context.CancelFunc

	MaxContextRunes        int // triggers automatic in-context compression when history exceeds this rune budget
	HarnessMaxContextRunes int // higher rune budget for tool-enabled harness agents (code/shell/QA workflows)
	KeepRecentMsgs         int // number of recent messages preserved verbatim during compression
}

func NewServer(agentSvc *service.AgentService, llm domain.LLMProvider, harnessRunner ...*harness.Runner) *Server {
	var runner *harness.Runner
	if len(harnessRunner) > 0 {
		runner = harnessRunner[0]
	}
	return &Server{
		agentSvc:               agentSvc,
		llm:                    llm,
		harnessRunner:          runner,
		handlers:               make(map[string]http.Handler),
		history:                make(map[string][]domain.LLMMessage),
		activeCancels:          make(map[a2a.TaskID]context.CancelFunc),
		MaxContextRunes:        100000,
		HarnessMaxContextRunes: 180000,
		KeepRecentMsgs:         12,
	}
}

// RegisterRoutes mounts hosted A2A endpoints on the Gin router.
func (s *Server) RegisterRoutes(r *gin.Engine) {
	a2aGroup := r.Group("/a2a/agents/:id")
	{
		a2aGroup.GET("/.well-known/agent.json", s.handleAgentCard)
		a2aGroup.GET("/.well-known/agent-card.json", s.handleAgentCard)
		a2aGroup.POST("", s.handleJSONRPC)
		a2aGroup.POST("/", s.handleJSONRPC)
	}
}

func (s *Server) handleAgentCard(c *gin.Context) {
	agentID := c.Param("id")
	agent, err := s.agentSvc.GetByID(c.Request.Context(), agentID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "agent not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if agent.Type != domain.AgentTypeHosted {
		c.JSON(http.StatusNotFound, gin.H{"error": "not a hosted agent"})
		return
	}
	card := s.agentSvc.BuildHostedCard(agent, nil)
	a2asrv.NewStaticAgentCardHandler(card).ServeHTTP(c.Writer, c.Request)
}

func (s *Server) handleJSONRPC(c *gin.Context) {
	agentID := c.Param("id")
	agent, err := s.agentSvc.GetByID(c.Request.Context(), agentID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "agent not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if agent.Type != domain.AgentTypeHosted {
		c.JSON(http.StatusNotFound, gin.H{"error": "not a hosted agent"})
		return
	}

	h := s.getOrCreateHandler(agentID)
	h.ServeHTTP(c.Writer, c.Request)
}

func (s *Server) getOrCreateHandler(agentID string) http.Handler {
	s.mu.Lock()
	defer s.mu.Unlock()
	if h, ok := s.handlers[agentID]; ok {
		return h
	}
	exec := &hostedExecutor{
		agentID: agentID,
		server:  s,
	}
	reqHandler := a2asrv.NewHandler(exec)
	rpcHandler := a2asrv.NewJSONRPCHandler(reqHandler)
	s.handlers[agentID] = rpcHandler
	return rpcHandler
}

func (s *Server) getHistory(key string) []domain.LLMMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	src := s.history[key]
	out := make([]domain.LLMMessage, len(src))
	copy(out, src)
	return out
}

func (s *Server) appendHistory(key string, msgs ...domain.LLMMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.history[key] = append(s.history[key], msgs...)
	// Keep working window bounded for Phase 1 (rolling summary comes in Phase 2).
	const maxWindow = 80
	if len(s.history[key]) > maxWindow {
		s.history[key] = s.history[key][len(s.history[key])-maxWindow:]
	}
}

func (s *Server) replaceHistory(key string, msgs []domain.LLMMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := make([]domain.LLMMessage, len(msgs))
	copy(cp, msgs)
	s.history[key] = cp
}

type historyCompressionStats struct {
	Compressed      bool
	CompressedCount int
	BeforeRunes     int
	AfterRunes      int
	Summary         string
}

func (s *Server) compactHistoryIfNeeded(ctx context.Context, key string, history []domain.LLMMessage, currentMsg domain.LLMMessage, isHarness bool) ([]domain.LLMMessage, historyCompressionStats) {
	budget := s.MaxContextRunes
	if budget <= 0 {
		budget = 100000
	}
	if isHarness {
		harnessBudget := s.HarnessMaxContextRunes
		if harnessBudget <= 0 {
			harnessBudget = 180000
		}
		if harnessBudget > budget {
			budget = harnessBudget
		}
	}
	keep := s.KeepRecentMsgs
	if keep < 2 {
		keep = 2
	}

	totalRunes := countLLMMsgRunes(currentMsg)
	for _, m := range history {
		totalRunes += countLLMMsgRunes(m)
	}
	if totalRunes <= budget || len(history) <= 2 {
		return history, historyCompressionStats{}
	}

	if keep >= len(history) {
		keep = 2
	}
	for keep > 2 {
		recentRunes := countLLMMsgRunes(currentMsg)
		for _, m := range history[len(history)-keep:] {
			recentRunes += countLLMMsgRunes(m)
		}
		if recentRunes <= budget*2/3 {
			break
		}
		keep--
	}

	cut := len(history) - keep
	if cut <= 0 {
		return history, historyCompressionStats{}
	}
	older := history[:cut]
	recent := history[cut:]

	beforeRunes := 0
	var transcript strings.Builder
	for _, m := range older {
		txt := extractLLMMsgText(m)
		if txt == "" {
			continue
		}
		beforeRunes += len([]rune(txt))
		role := "用户"
		if m.Role == "assistant" || m.Role == "agent" {
			role = "助手"
		} else if m.Role == "system" {
			role = "历史摘要"
		}
		transcript.WriteString(fmt.Sprintf("%s: %s\n", role, truncateHostedRunes(txt, 1600)))
	}

	var summary string
	if completer, ok := s.llm.(interface {
		CompleteOnce(ctx context.Context, systemPrompt, userPrompt string) (string, error)
	}); ok {
		prompt := "请将以下较早的对话记录压缩为简洁、高密度的中文上下文摘要（保留关键事实、目标、约束、代码/文件结论与未决问题，不超过 1200 字）：\n\n" + transcript.String()
		if out, err := completer.CompleteOnce(ctx, "你是对话上下文压缩助手，只输出精炼摘要正文。", prompt); err == nil && strings.TrimSpace(out) != "" {
			summary = strings.TrimSpace(out)
		}
	}
	if summary == "" {
		summary = buildHostedExtractiveSummary(older)
	}

	summaryMsg := domain.LLMMessage{
		Role:  "system",
		Parts: []domain.Part{{Kind: "text", Text: "[自动压缩的历史上下文摘要]\n" + summary}},
	}
	compacted := make([]domain.LLMMessage, 0, 1+len(recent))
	compacted = append(compacted, summaryMsg)
	compacted = append(compacted, recent...)
	s.replaceHistory(key, compacted)

	return compacted, historyCompressionStats{
		Compressed:      true,
		CompressedCount: len(older),
		BeforeRunes:     beforeRunes,
		AfterRunes:      len([]rune(summary)),
		Summary:         summary,
	}
}

func countLLMMsgRunes(m domain.LLMMessage) int {
	n := 0
	for _, p := range m.Parts {
		if p.Text != "" {
			n += len([]rune(p.Text))
		}
	}
	return n
}

func extractLLMMsgText(m domain.LLMMessage) string {
	var b strings.Builder
	for _, p := range m.Parts {
		if p.Text != "" {
			if b.Len() > 0 {
				b.WriteString("\n")
			}
			b.WriteString(p.Text)
		}
	}
	return strings.TrimSpace(b.String())
}

func truncateHostedRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

func buildHostedExtractiveSummary(msgs []domain.LLMMessage) string {
	var segs []string
	for _, m := range msgs {
		txt := extractLLMMsgText(m)
		if txt == "" {
			continue
		}
		role := "用户"
		if m.Role == "assistant" || m.Role == "agent" {
			role = "助手"
		}
		segs = append(segs, role+"："+truncateHostedRunes(txt, 80))
	}
	return truncateHostedRunes(strings.Join(segs, "；"), 450)
}

func (s *Server) registerTaskCancel(taskID a2a.TaskID, cancel context.CancelFunc) {
	if taskID == "" || cancel == nil {
		return
	}
	s.mu.Lock()
	s.activeCancels[taskID] = cancel
	s.mu.Unlock()
}

func (s *Server) unregisterTaskCancel(taskID a2a.TaskID) {
	if taskID == "" {
		return
	}
	s.mu.Lock()
	delete(s.activeCancels, taskID)
	s.mu.Unlock()
}

func (s *Server) cancelRunningTask(taskID a2a.TaskID) {
	if taskID == "" {
		return
	}
	s.mu.Lock()
	cancel := s.activeCancels[taskID]
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

type hostedExecutor struct {
	agentID string
	server  *Server
}

func (e *hostedExecutor) Execute(ctx context.Context, reqCtx *a2asrv.RequestContext, queue eventqueue.Queue) error {
	execCtx, execCancel := context.WithCancel(ctx)
	e.server.registerTaskCancel(reqCtx.TaskID, execCancel)
	defer func() {
		execCancel()
		e.server.unregisterTaskCancel(reqCtx.TaskID)
	}()

	if reqCtx.StoredTask == nil {
		if err := queue.Write(execCtx, a2a.NewStatusUpdateEvent(reqCtx, a2a.TaskStateSubmitted, nil)); err != nil {
			return fmt.Errorf("write submitted: %w", err)
		}
	}

	if err := queue.Write(execCtx, a2a.NewStatusUpdateEvent(reqCtx, a2a.TaskStateWorking, nil)); err != nil {
		return fmt.Errorf("write working: %w", err)
	}

	agent, err := e.server.agentSvc.GetByID(execCtx, e.agentID)
	if err != nil {
		return e.writeFailure(execCtx, reqCtx, queue, fmt.Errorf("load agent: %w", err))
	}

	systemPrompt := agent.SystemPrompt
	if reqCtx.Metadata != nil {
		if extra, ok := reqCtx.Metadata["memory_context"].(string); ok && strings.TrimSpace(extra) != "" {
			if systemPrompt != "" {
				systemPrompt += "\n\n"
			}
			systemPrompt += extra
		}
	}

	userParts := convertFromA2AParts(reqCtx.Message)
	histKey := e.agentID + ":" + reqCtx.ContextID
	history := e.server.getHistory(histKey)
	userMsg := domain.LLMMessage{Role: "user", Parts: userParts}

	var artifactID a2a.ArtifactID
	var fullText strings.Builder
	writeArtifactPart := func(part a2a.Part) error {
		var ev *a2a.TaskArtifactUpdateEvent
		if artifactID == "" {
			ev = a2a.NewArtifactEvent(reqCtx, part)
			artifactID = ev.Artifact.ID
		} else {
			ev = a2a.NewArtifactUpdateEvent(reqCtx, artifactID, part)
		}
		return queue.Write(execCtx, ev)
	}

	disableHarness, _ := reqCtx.Metadata["disable_harness"].(bool)
	isHarnessAgent := !disableHarness && agent.HarnessConfig != nil && agent.HarnessConfig.Enabled && e.server.harnessRunner != nil

	var compStats historyCompressionStats
	history, compStats = e.server.compactHistoryIfNeeded(execCtx, histKey, history, userMsg, isHarnessAgent)
	if compStats.Compressed {
		_ = writeArtifactPart(a2a.DataPart{
			Data: normalizeDataPartMap(map[string]any{
				"kind":             "context_compressed",
				"compressed_count": compStats.CompressedCount,
				"before_runes":     compStats.BeforeRunes,
				"after_runes":      compStats.AfterRunes,
				"summary":          compStats.Summary,
			}),
		})
	}
	callMsgs := append(history, userMsg)

	llmCfg := domain.LLMConfig{
		Provider: agent.ModelProvider,
		BaseURL:  agent.ModelBaseURL,
		APIKey:   e.server.agentSvc.DecryptModelAPIKey(agent),
		Model:    agent.ModelName,
	}

	// Harness execution path for laptop-control & A2A orchestration agents
	testContext := metadataTestContext(reqCtx.Metadata)
	convWorkingDir := ""
	if reqCtx.Metadata != nil {
		if rawWD, ok := reqCtx.Metadata["working_dir"].(string); ok {
			convWorkingDir = strings.TrimSpace(rawWD)
		}
	}
	if !disableHarness && agent.HarnessConfig != nil && agent.HarnessConfig.Enabled && e.server.harnessRunner != nil {
		convID, _ := reqCtx.Metadata["conversation_id"].(string)
		msgID, _ := reqCtx.Metadata["message_id"].(string)
		taskRunID, _ := reqCtx.Metadata["task_run_id"].(string)
		delegationDepth := metadataInt(reqCtx.Metadata, "delegation_depth")
		effectiveHarnessCfg := *agent.HarnessConfig
		if convWorkingDir != "" {
			effectiveHarnessCfg.WorkingDir = convWorkingDir
		}
		if skipA2A, _ := reqCtx.Metadata["disable_a2a_delegation"].(bool); skipA2A {
			filtered := make([]string, 0, len(effectiveHarnessCfg.ToolGroups))
			for _, g := range effectiveHarnessCfg.ToolGroups {
				if !strings.EqualFold(strings.TrimSpace(g), "a2a") {
					filtered = append(filtered, g)
				}
			}
			effectiveHarnessCfg.ToolGroups = filtered
			if len(filtered) == 0 {
				disableHarness = true
			}
		}
		if !disableHarness {
			replyText, runErr := e.server.harnessRunner.Run(execCtx, harness.RunRequest{
				ConversationID:         convID,
				MessageID:              msgID,
				TaskRunID:              taskRunID,
				Agent:                  agent,
				LLMConfig:              llmCfg,
				HarnessConfig:          effectiveHarnessCfg,
				ConversationWorkingDir: convWorkingDir,
				SystemPrompt:           systemPrompt,
				Messages:               callMsgs,
				SupportsImages:         strings.Contains(strings.ToLower(agent.AgentCardJSON), "image/"),
				DelegationDepth:        delegationDepth,
				TestContext:            testContext,
			}, harness.Callbacks{
				OnTextDelta: func(delta string) error {
					fullText.WriteString(delta)
					return writeArtifactPart(a2a.TextPart{Text: delta})
				},
				OnToolEvent: func(ev harness.ToolEvent) error {
					return writeArtifactPart(a2a.DataPart{Data: normalizeDataPartMap(ev.ToMap())})
				},
				OnDataPart: func(data map[string]any) error {
					return writeArtifactPart(a2a.DataPart{Data: normalizeDataPartMap(data)})
				},
			})
			if runErr != nil {
				if errors.Is(runErr, context.Canceled) {
					ev := a2a.NewStatusUpdateEvent(reqCtx, a2a.TaskStateCanceled, nil)
					ev.Final = true
					_ = queue.Write(context.Background(), ev)
					return nil
				}
				return e.writeFailure(execCtx, reqCtx, queue, runErr)
			}
			if fullText.Len() == 0 && replyText != "" {
				fullText.WriteString(replyText)
			}
		}
	}
	if disableHarness || agent.HarnessConfig == nil || !agent.HarnessConfig.Enabled || e.server.harnessRunner == nil {
		if convWorkingDir != "" {
			if systemPrompt != "" {
				systemPrompt += "\n\n"
			}
			systemPrompt += "[当前对话本地操作空间]\n- 目录路径: " + convWorkingDir
		}
		streamCh, err := e.server.llm.StreamChat(execCtx, llmCfg, systemPrompt, callMsgs)
		if err != nil {
			return e.writeFailure(execCtx, reqCtx, queue, err)
		}

		for chunk := range streamCh {
			if chunk.Err != nil {
				if errors.Is(chunk.Err, context.Canceled) {
					ev := a2a.NewStatusUpdateEvent(reqCtx, a2a.TaskStateCanceled, nil)
					ev.Final = true
					_ = queue.Write(context.Background(), ev)
					return nil
				}
				return e.writeFailure(execCtx, reqCtx, queue, chunk.Err)
			}
			if chunk.Delta != "" {
				fullText.WriteString(chunk.Delta)
				if err := writeArtifactPart(a2a.TextPart{Text: chunk.Delta}); err != nil {
					return fmt.Errorf("write artifact update: %w", err)
				}
			}
			if chunk.Done {
				break
			}
		}
	}

	if fullText.Len() > 0 {
		e.server.appendHistory(histKey, userMsg, domain.LLMMessage{
			Role:  "assistant",
			Parts: []domain.Part{{Kind: "text", Text: fullText.String()}},
		})
	}

	doneEv := a2a.NewStatusUpdateEvent(reqCtx, a2a.TaskStateCompleted, nil)
	doneEv.Final = true
	return queue.Write(execCtx, doneEv)
}

func (e *hostedExecutor) Cancel(ctx context.Context, reqCtx *a2asrv.RequestContext, queue eventqueue.Queue) error {
	e.server.cancelRunningTask(reqCtx.TaskID)
	ev := a2a.NewStatusUpdateEvent(reqCtx, a2a.TaskStateCanceled, nil)
	ev.Final = true
	return queue.Write(ctx, ev)
}

func (e *hostedExecutor) writeFailure(ctx context.Context, reqCtx *a2asrv.RequestContext, queue eventqueue.Queue, err error) error {
	errMsg := a2a.NewMessageForTask(a2a.MessageRoleAgent, reqCtx, a2a.TextPart{Text: err.Error()})
	ev := a2a.NewStatusUpdateEvent(reqCtx, a2a.TaskStateFailed, errMsg)
	ev.Final = true
	return queue.Write(ctx, ev)
}

func convertFromA2AParts(msg *a2a.Message) []domain.Part {
	if msg == nil {
		return nil
	}
	out := make([]domain.Part, 0, len(msg.Parts))
	for _, p := range msg.Parts {
		switch v := p.(type) {
		case a2a.TextPart:
			out = append(out, domain.Part{Kind: "text", Text: v.Text})
		case *a2a.TextPart:
			if v != nil {
				out = append(out, domain.Part{Kind: "text", Text: v.Text})
			}
		case a2a.FilePart:
			if fp := convertA2AFilePart(v); fp != nil {
				out = append(out, domain.Part{Kind: "file", File: fp})
			}
		case *a2a.FilePart:
			if v != nil {
				if fp := convertA2AFilePart(*v); fp != nil {
					out = append(out, domain.Part{Kind: "file", File: fp})
				}
			}
		}
	}
	return out
}

func convertA2AFilePart(p a2a.FilePart) *domain.FilePart {
	switch f := p.File.(type) {
	case a2a.FileBytes:
		return &domain.FilePart{
			Name:     f.Name,
			MimeType: f.MimeType,
			Bytes:    f.Bytes,
		}
	case *a2a.FileBytes:
		if f != nil {
			return &domain.FilePart{
				Name:     f.Name,
				MimeType: f.MimeType,
				Bytes:    f.Bytes,
			}
		}
	case a2a.FileURI:
		return &domain.FilePart{
			Name:     f.Name,
			MimeType: f.MimeType,
			URI:      f.URI,
		}
	case *a2a.FileURI:
		if f != nil {
			return &domain.FilePart{
				Name:     f.Name,
				MimeType: f.MimeType,
				URI:      f.URI,
			}
		}
	}
	return nil
}

func metadataInt(meta map[string]any, key string) int {
	if meta == nil {
		return 0
	}
	switch v := meta[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	default:
		return 0
	}
}

func normalizeDataPartMap(in map[string]any) map[string]any {
	if len(in) == 0 {
		return map[string]any{}
	}
	b, err := json.Marshal(in)
	if err != nil {
		return in
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return in
	}
	return out
}

func metadataTestContext(meta map[string]any) *domain.TestContext {
	if meta == nil {
		return nil
	}
	raw, ok := meta["test_context"]
	if !ok || raw == nil {
		return nil
	}
	if tc, ok := raw.(*domain.TestContext); ok && tc != nil {
		cp := *tc
		return &cp
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var tc domain.TestContext
	if err := json.Unmarshal(b, &tc); err != nil {
		return nil
	}
	if tc.RunID == "" && tc.SandboxDir == "" && tc.TenantID == "" && !tc.ScopePolicy.EnforceScope && !tc.RequireEvidenceChain {
		return nil
	}
	return &tc
}
