package hosted

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/harness"
	"github.com/a2a-think-tank/backend/internal/obs"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/a2aproject/a2a-go/a2a"
	"github.com/a2aproject/a2a-go/a2asrv"
	"github.com/a2aproject/a2a-go/a2asrv/eventqueue"
	"github.com/gin-gonic/gin"
)

type hostedActiveTask struct {
	cancel         context.CancelFunc
	conversationID string
}

// HistoryLoader rebuilds hosted-agent prompt history from the persisted conversation store.
// SQLite is the single source of truth; hosted execution never keeps its own transcript.
// maxContextTokens carries the active token budget (default 300000) resolved from settings.
type HistoryLoader func(ctx context.Context, conversationID, excludeMessageID string, maxMessages, maxContextTokens int) ([]domain.LLMMessage, error)

const (
	// maxHostedHistoryCacheEntries bounds the short-TTL read cache used to coalesce repeated
	// loads within the same turn (e.g. retries) without retaining long-lived in-memory history.
	maxHostedHistoryCacheEntries = 128
	maxHostedHandlers            = 256
	// defaultHostedHistoryCacheTTL is the short read-cache TTL; each turn uses its own key.
	defaultHostedHistoryCacheTTL = 5 * time.Second
	// maxHostedContextMessages is the upper bound of persisted messages hydrated per turn;
	// the effective window is governed by the token budget (300K by default), not this count.
	maxHostedContextMessages = 200
)

type hostedHistoryCacheEntry struct {
	messages   []domain.LLMMessage
	expiresAt  time.Time
	lastAccess time.Time
}

// SkillPromptProvider formats inline skill instructions for non-Harness hosted agents.
type SkillPromptProvider interface {
	BuildInlinePrompt(ctx context.Context, enabledSkillIDs []string, maxRunes int) string
}

// Server dynamically serves A2A AgentCard and JSON-RPC endpoints for hosted agents.
type Server struct {
	agentSvc      *service.AgentService
	llm           domain.LLMProvider
	harnessRunner *harness.Runner
	skillProvider SkillPromptProvider
	historyLoader HistoryLoader

	authToken       string
	contextBudget   func(ctx context.Context) int
	mu              sync.Mutex
	handlers        map[string]http.Handler
	handlersAccess  map[string]int64
	historyCache    map[string]hostedHistoryCacheEntry // short-TTL read cache keyed by agent/context/turn
	historyCacheTTL time.Duration
	activeCancels   map[a2a.TaskID]hostedActiveTask
	taskStore       *boundedTaskStore
}

func NewServer(agentSvc *service.AgentService, llm domain.LLMProvider, harnessRunner ...*harness.Runner) *Server {
	var runner *harness.Runner
	if len(harnessRunner) > 0 {
		runner = harnessRunner[0]
	}
	return &Server{
		agentSvc:        agentSvc,
		llm:             llm,
		harnessRunner:   runner,
		handlers:        make(map[string]http.Handler),
		handlersAccess:  make(map[string]int64),
		historyCache:    make(map[string]hostedHistoryCacheEntry),
		historyCacheTTL: defaultHostedHistoryCacheTTL,
		activeCancels:   make(map[a2a.TaskID]hostedActiveTask),
		taskStore:       newBoundedTaskStore(hostedTaskStoreMaxEntries, hostedTaskStoreTTL),
	}
}

// SetHistoryLoader registers the callback that rebuilds hosted agent context from persisted history.
func (s *Server) SetHistoryLoader(loader HistoryLoader) {
	s.mu.Lock()
	s.historyLoader = loader
	s.mu.Unlock()
}

// SetSkillProvider configures inline skill prompt injection for plain-chat (non-Harness) hosted agents.
func (s *Server) SetSkillProvider(provider SkillPromptProvider) {
	s.mu.Lock()
	s.skillProvider = provider
	s.mu.Unlock()
}

// SetContextBudgetProvider registers a resolver for the active MaxContextTokens budget
// (defaults to domain.DefaultContextMaxTokens = 300000 when unset).
func (s *Server) SetContextBudgetProvider(fn func(ctx context.Context) int) {
	s.mu.Lock()
	s.contextBudget = fn
	s.mu.Unlock()
}

func (s *Server) effectiveContextTokens(ctx context.Context) int {
	s.mu.Lock()
	fn := s.contextBudget
	s.mu.Unlock()
	if fn != nil {
		if v := fn(ctx); v > 0 {
			return v
		}
	}
	return domain.DefaultContextMaxTokens
}

// SetAuthToken configures the local auth token required for hosted A2A JSON-RPC execution.
func (s *Server) SetAuthToken(token string) {
	s.mu.Lock()
	s.authToken = strings.TrimSpace(token)
	s.mu.Unlock()
}

func (s *Server) hostedAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		s.mu.Lock()
		expected := s.authToken
		s.mu.Unlock()
		// Agent Card discovery is public metadata; execution (POST) requires the local auth token.
		if expected == "" || c.Request.Method == http.MethodGet || c.Request.Method == http.MethodHead || c.Request.Method == http.MethodOptions {
			c.Next()
			return
		}
		provided := ""
		if authHeader := strings.TrimSpace(c.GetHeader("Authorization")); len(authHeader) > 7 && strings.EqualFold(authHeader[:7], "Bearer ") {
			provided = strings.TrimSpace(authHeader[7:])
		} else if headerToken := strings.TrimSpace(c.GetHeader("X-ThinkTank-Token")); headerToken != "" {
			provided = headerToken
		}
		if subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized: hosted A2A endpoint requires local auth token"})
			return
		}
		c.Next()
	}
}

// RegisterRoutes mounts hosted A2A endpoints on the Gin router.
func (s *Server) RegisterRoutes(r *gin.Engine) {
	a2aGroup := r.Group("/a2a/agents/:id")
	a2aGroup.Use(s.hostedAuthMiddleware())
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
	now := time.Now().UnixNano()
	if h, ok := s.handlers[agentID]; ok {
		s.handlersAccess[agentID] = now
		return h
	}
	if len(s.handlers) >= maxHostedHandlers {
		var victim string
		var oldest int64
		first := true
		for k := range s.handlers {
			ts := s.handlersAccess[k]
			if first || ts < oldest {
				victim = k
				oldest = ts
				first = false
			}
		}
		if victim != "" {
			delete(s.handlers, victim)
			delete(s.handlersAccess, victim)
		}
	}
	exec := &hostedExecutor{
		agentID: agentID,
		server:  s,
	}
	reqHandler := a2asrv.NewHandler(exec, a2asrv.WithTaskStore(s.taskStore))
	rpcHandler := a2asrv.NewJSONRPCHandler(reqHandler)
	s.handlers[agentID] = rpcHandler
	s.handlersAccess[agentID] = now
	return rpcHandler
}

// loadHistory returns the persisted prompt history for a hosted execution, backed by a
// short-TTL read cache keyed per turn so retries within the same turn reuse one database read.
func (s *Server) loadHistory(ctx context.Context, cacheKey, conversationID, excludeMessageID string) []domain.LLMMessage {
	now := time.Now()
	ttl := s.historyCacheTTL
	if ttl <= 0 {
		ttl = defaultHostedHistoryCacheTTL
	}
	maxTokens := s.effectiveContextTokens(ctx)
	// Include the token budget in the cache key so a policy change never serves a stale window.
	cacheKey = fmt.Sprintf("%s|%d", cacheKey, maxTokens)
	s.mu.Lock()
	if entry, ok := s.historyCache[cacheKey]; ok && now.Before(entry.expiresAt) {
		entry.lastAccess = now
		s.historyCache[cacheKey] = entry
		out := make([]domain.LLMMessage, len(entry.messages))
		copy(out, entry.messages)
		s.mu.Unlock()
		return out
	}
	loader := s.historyLoader
	s.mu.Unlock()

	if loader == nil || strings.TrimSpace(conversationID) == "" {
		return nil
	}
	msgs, err := loader(ctx, conversationID, excludeMessageID, maxHostedContextMessages, maxTokens)
	if err != nil {
		obs.Logger(ctx).Warn("load persisted hosted history failed", "error", err)
		return nil
	}
	sanitized := make([]domain.LLMMessage, len(msgs))
	for i, m := range msgs {
		sanitized[i] = sanitizeHistoryMessage(m)
	}

	s.mu.Lock()
	if s.historyCache == nil {
		s.historyCache = make(map[string]hostedHistoryCacheEntry)
	}
	s.evictHistoryCacheLocked(now)
	s.historyCache[cacheKey] = hostedHistoryCacheEntry{
		messages:   sanitized,
		expiresAt:  now.Add(ttl),
		lastAccess: now,
	}
	s.mu.Unlock()

	out := make([]domain.LLMMessage, len(sanitized))
	copy(out, sanitized)
	return out
}

// evictHistoryCacheLocked drops expired entries and enforces the cache entry bound.
func (s *Server) evictHistoryCacheLocked(now time.Time) {
	for k, entry := range s.historyCache {
		if !now.Before(entry.expiresAt) {
			delete(s.historyCache, k)
		}
	}
	for len(s.historyCache) >= maxHostedHistoryCacheEntries {
		var victim string
		var oldest time.Time
		first := true
		for k, entry := range s.historyCache {
			if first || entry.lastAccess.Before(oldest) {
				victim = k
				oldest = entry.lastAccess
				first = false
			}
		}
		if victim == "" {
			break
		}
		delete(s.historyCache, victim)
	}
}

// sanitizeHistoryMessage strips inline base64 payloads from multimodal file parts so cached history
// only retains lightweight text/metadata references.
func sanitizeHistoryMessage(m domain.LLMMessage) domain.LLMMessage {
	if len(m.Parts) == 0 {
		return m
	}
	parts := make([]domain.Part, len(m.Parts))
	for i, p := range m.Parts {
		if p.File != nil {
			f := *p.File
			if f.Bytes != "" {
				f.Bytes = ""
			}
			p.File = &f
		}
		parts[i] = p
	}
	m.Parts = parts
	return m
}

// messageText concatenates the text parts of an LLMMessage.
func messageText(m domain.LLMMessage) string {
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

func (s *Server) registerTaskCancel(taskID a2a.TaskID, conversationID string, cancel context.CancelFunc) {
	if taskID == "" || cancel == nil {
		return
	}
	s.mu.Lock()
	s.activeCancels[taskID] = hostedActiveTask{
		cancel:         cancel,
		conversationID: strings.TrimSpace(conversationID),
	}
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
	entry := s.activeCancels[taskID]
	s.mu.Unlock()
	if entry.cancel != nil {
		entry.cancel()
	}
}

// CancelConversation immediately cancels all in-process hosted A2A tasks belonging to conversationID,
// unblocking any waiting approval gates, running tools, or delegated sub-agent tasks.
func (s *Server) CancelConversation(conversationID string) int {
	target := strings.TrimSpace(conversationID)
	if target == "" {
		return 0
	}
	s.mu.Lock()
	var cancels []context.CancelFunc
	for _, entry := range s.activeCancels {
		if entry.conversationID == target && entry.cancel != nil {
			cancels = append(cancels, entry.cancel)
		}
	}
	s.mu.Unlock()
	for _, fn := range cancels {
		fn()
	}
	return len(cancels)
}

type hostedExecutor struct {
	agentID string
	server  *Server
}

func (e *hostedExecutor) Execute(ctx context.Context, reqCtx *a2asrv.RequestContext, queue eventqueue.Queue) error {
	execCtx, execCancel := context.WithCancel(ctx)
	convID := ""
	msgID := ""
	taskRunID := ""
	if reqCtx.Metadata != nil {
		if rawConv, ok := reqCtx.Metadata["conversation_id"].(string); ok {
			convID = strings.TrimSpace(rawConv)
		}
		if rawMsg, ok := reqCtx.Metadata["message_id"].(string); ok {
			msgID = strings.TrimSpace(rawMsg)
		}
		if rawRun, ok := reqCtx.Metadata["task_run_id"].(string); ok {
			taskRunID = strings.TrimSpace(rawRun)
		}
	}
	execCtx = obs.WithAttribution(execCtx, obs.Attribution{
		ConversationID: convID,
		TaskRunID:      taskRunID,
		AgentID:        e.agentID,
	})
	logger := obs.Logger(execCtx)
	e.server.registerTaskCancel(reqCtx.TaskID, convID, execCancel)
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
	implicitPrep := false
	if reqCtx.Metadata != nil {
		if v, ok := reqCtx.Metadata["implicit_prep"].(bool); ok {
			implicitPrep = v
		}
		if extra, ok := reqCtx.Metadata["memory_context"].(string); ok && strings.TrimSpace(extra) != "" {
			if systemPrompt != "" {
				systemPrompt += "\n\n"
			}
			systemPrompt += extra
		}
	}
	if implicitPrep {
		if systemPrompt != "" {
			systemPrompt += "\n\n"
		}
		systemPrompt += `[后台隐式预研阶段（等待前序成员发言期间）]
你正处于群聊轮流辩论模式的排队等待阶段，前序成员仍在发言。请先基于用户问题与自身专业视角（及允许的只读查证工具），提前完成独立的信息收集、事实核验与初步核心观点草稿。
要求：
1. 聚焦提炼可复用的事实依据、关键论点与初步结论，简明扼要，切勿编造或假设前序成员尚未发表的观点。
2. 严禁执行写入、修改或需要人工确认的操作；相关待办留待正式发言阶段再执行。`
	}

	userParts := convertFromA2AParts(reqCtx.Message)
	userMsgID := ""
	if reqCtx.Metadata != nil {
		if rawUID, ok := reqCtx.Metadata["user_message_id"].(string); ok {
			userMsgID = strings.TrimSpace(rawUID)
		}
	}
	// Hosted context always comes from the persisted conversation store (SQLite rolling summary +
	// messages after SummaryUptoMsgID); no separate in-process transcript is maintained here.
	cacheKey := e.agentID + ":" + reqCtx.ContextID + ":" + userMsgID
	history := e.server.loadHistory(execCtx, cacheKey, convID, userMsgID)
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
	// Coalesce incremental text deltas into ~35ms batches so slow consumers are not flooded
	// with one artifact event per token.
	const textFlushInterval = 35 * time.Millisecond
	var pendingText strings.Builder
	lastTextFlush := time.Now()
	flushPendingText := func() error {
		if pendingText.Len() == 0 {
			return nil
		}
		batch := pendingText.String()
		pendingText.Reset()
		lastTextFlush = time.Now()
		return writeArtifactPart(a2a.TextPart{Text: batch})
	}
	appendTextDelta := func(delta string) error {
		pendingText.WriteString(delta)
		if pendingText.Len() >= 512 || time.Since(lastTextFlush) >= textFlushInterval {
			return flushPendingText()
		}
		return nil
	}

	disableHarness, _ := reqCtx.Metadata["disable_harness"].(bool)
	isHarnessAgent := !disableHarness && agent.HarnessConfig != nil && agent.HarnessConfig.Enabled && e.server.harnessRunner != nil

	// The chat service already folds the rolling summary into memory_context for direct chats;
	// drop the duplicate summary message from persisted history in that case.
	if len(history) > 0 && history[0].Role == "system" {
		const summaryPrefix = "[早期对话摘要]"
		if txt := messageText(history[0]); strings.HasPrefix(txt, summaryPrefix) {
			summary := strings.TrimSpace(strings.TrimPrefix(txt, summaryPrefix))
			if summary != "" && strings.Contains(systemPrompt, summary) {
				history = history[1:]
			}
		}
	}
	callMsgs := make([]domain.LLMMessage, 0, len(history)+1)
	callMsgs = append(callMsgs, history...)
	callMsgs = append(callMsgs, userMsg)
	if isHarnessAgent {
		logger.Debug("hosted harness turn with persisted context", "history_messages", len(history))
	}

	llmCfg := domain.LLMConfig{
		Provider: agent.ModelProvider,
		BaseURL:  agent.ModelBaseURL,
		APIKey:   e.server.agentSvc.DecryptModelAPIKey(agent),
		Model:    agent.ModelName,
	}

	// Harness execution path for laptop-control & A2A orchestration agents
	testContext := metadataTestContext(reqCtx.Metadata)
	softDeadline := metadataSoftDeadline(reqCtx.Metadata)
	resumeCheckpoint := metadataTaskCheckpoint(reqCtx.Metadata)
	resumeExtraNote := metadataString(reqCtx.Metadata, "resume_extra_note")
	originalPrompt := metadataString(reqCtx.Metadata, "original_prompt")
	if originalPrompt == "" && resumeCheckpoint != nil {
		originalPrompt = strings.TrimSpace(resumeCheckpoint.OriginalPrompt)
	}
	if originalPrompt == "" {
		originalPrompt = messageText(userMsg)
	}
	convWorkingDir := ""
	if reqCtx.Metadata != nil {
		if rawWD, ok := reqCtx.Metadata["working_dir"].(string); ok {
			convWorkingDir = strings.TrimSpace(rawWD)
		}
	}
	if !disableHarness && agent.HarnessConfig != nil && agent.HarnessConfig.Enabled && e.server.harnessRunner != nil {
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
				ImplicitPrep:           implicitPrep,
				TestContext:            testContext,
				SoftDeadline:           softDeadline,
				OriginalPrompt:         originalPrompt,
				ResumeCheckpoint:       resumeCheckpoint,
				ResumeExtraNote:        resumeExtraNote,
				MaxContextTokens:       e.server.effectiveContextTokens(execCtx),
			}, harness.Callbacks{
				OnTextDelta: func(delta string) error {
					fullText.WriteString(delta)
					return appendTextDelta(delta)
				},
				OnToolEvent: func(ev harness.ToolEvent) error {
					return writeArtifactPart(a2a.DataPart{Data: normalizeDataPartMap(ev.ToMap())})
				},
				OnDataPart: func(data map[string]any) error {
					// Flush buffered text before emitting a data part so ordering is preserved.
					if err := flushPendingText(); err != nil {
						return err
					}
					return writeArtifactPart(a2a.DataPart{Data: normalizeDataPartMap(data)})
				},
			})
			if flushErr := flushPendingText(); runErr == nil {
				runErr = flushErr
			}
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
		e.server.mu.Lock()
		skillProvider := e.server.skillProvider
		e.server.mu.Unlock()
		if skillProvider != nil && len(agent.GlobalSkills) > 0 {
			if skillSection := skillProvider.BuildInlinePrompt(execCtx, agent.GlobalSkills, service.DefaultInlineSkillPromptRunes); skillSection != "" {
				if systemPrompt != "" {
					systemPrompt += "\n\n"
				}
				systemPrompt += skillSection
			}
		}
		if convWorkingDir != "" {
			if systemPrompt != "" {
				systemPrompt += "\n\n"
			}
			systemPrompt += "[当前对话本地操作空间]\n- 目录路径: " + convWorkingDir
		}
		if resumeCheckpoint != nil {
			if resumePrompt := harness.BuildCheckpointResumePrompt(resumeCheckpoint, resumeExtraNote); resumePrompt != "" {
				if systemPrompt != "" {
					systemPrompt += "\n\n"
				}
				systemPrompt += resumePrompt
			}
		}
		usageSource := "chat"
		usageMsgID := msgID
		if implicitPrep {
			usageSource = "round_robin_prep"
			usageMsgID = ""
		}

		workCtx := execCtx
		workCancel := func() {}
		if !softDeadline.IsZero() {
			workCtx, workCancel = context.WithDeadline(execCtx, softDeadline)
		}
		defer workCancel()

		emitPlainTimeoutFallback := func() error {
			if err := flushPendingText(); err != nil {
				return err
			}
			rawPartial := fullText.String()
			combinedPartial := strings.TrimSpace(rawPartial)
			if resumeCheckpoint != nil && strings.TrimSpace(resumeCheckpoint.PartialText) != "" {
				prev := strings.TrimSpace(resumeCheckpoint.PartialText)
				if combinedPartial == "" {
					combinedPartial = prev
				} else if !strings.Contains(combinedPartial, prev) {
					combinedPartial = prev + "\n\n" + combinedPartial
				}
			}
			appendix := harness.BuildPlainTimeoutFallbackAppendix(rawPartial)
			if appendix != "" {
				fullText.WriteString(appendix)
				if err := writeArtifactPart(a2a.TextPart{Text: appendix}); err != nil {
					return err
				}
			}
			return writeArtifactPart(a2a.DataPart{Data: normalizeDataPartMap(map[string]any{
				"kind":            "task_checkpoint",
				"timed_out":       true,
				"reason":          "timeout",
				"original_prompt": originalPrompt,
				"partial_text":    combinedPartial,
				"completed_steps": 0,
				"max_steps":       0,
			})})
		}

		chatAttrCtx := domain.WithTokenUsageAttribution(workCtx, domain.TokenUsageAttribution{
			ConversationID: convID,
			MessageID:      usageMsgID,
			TaskRunID:      taskRunID,
			AgentID:        agent.ID,
			Source:         usageSource,
		})
		streamCh, err := e.server.llm.StreamChat(chatAttrCtx, llmCfg, systemPrompt, callMsgs)
		if err != nil {
			if (errors.Is(err, context.DeadlineExceeded) || errors.Is(workCtx.Err(), context.DeadlineExceeded)) && execCtx.Err() == nil {
				if fbErr := emitPlainTimeoutFallback(); fbErr != nil {
					return fmt.Errorf("write timeout fallback: %w", fbErr)
				}
				doneEv := a2a.NewStatusUpdateEvent(reqCtx, a2a.TaskStateCompleted, nil)
				doneEv.Final = true
				return queue.Write(execCtx, doneEv)
			}
			return e.writeFailure(execCtx, reqCtx, queue, err)
		}

		flushTicker := time.NewTicker(textFlushInterval)
		streamDone := false
		for !streamDone {
			select {
			case chunk, ok := <-streamCh:
				if !ok {
					streamDone = true
					break
				}
				if chunk.Err != nil {
					flushTicker.Stop()
					_ = flushPendingText()
					if errors.Is(chunk.Err, context.Canceled) || errors.Is(execCtx.Err(), context.Canceled) {
						ev := a2a.NewStatusUpdateEvent(reqCtx, a2a.TaskStateCanceled, nil)
						ev.Final = true
						_ = queue.Write(context.Background(), ev)
						return nil
					}
					if (errors.Is(chunk.Err, context.DeadlineExceeded) || errors.Is(workCtx.Err(), context.DeadlineExceeded)) && execCtx.Err() == nil {
						if fbErr := emitPlainTimeoutFallback(); fbErr != nil {
							return fmt.Errorf("write timeout fallback: %w", fbErr)
						}
						streamDone = true
						break
					}
					return e.writeFailure(execCtx, reqCtx, queue, chunk.Err)
				}
				if chunk.Delta != "" {
					fullText.WriteString(chunk.Delta)
					if err := appendTextDelta(chunk.Delta); err != nil {
						flushTicker.Stop()
						return fmt.Errorf("write artifact update: %w", err)
					}
				}
				if chunk.Done {
					streamDone = true
				}
			case <-workCtx.Done():
				flushTicker.Stop()
				if errors.Is(execCtx.Err(), context.Canceled) {
					ev := a2a.NewStatusUpdateEvent(reqCtx, a2a.TaskStateCanceled, nil)
					ev.Final = true
					_ = queue.Write(context.Background(), ev)
					return nil
				}
				if errors.Is(workCtx.Err(), context.DeadlineExceeded) && execCtx.Err() == nil {
					if fbErr := emitPlainTimeoutFallback(); fbErr != nil {
						return fmt.Errorf("write timeout fallback: %w", fbErr)
					}
					streamDone = true
					break
				}
				return e.writeFailure(execCtx, reqCtx, queue, workCtx.Err())
			case <-flushTicker.C:
				if err := flushPendingText(); err != nil {
					flushTicker.Stop()
					return fmt.Errorf("write artifact update: %w", err)
				}
			}
		}
		flushTicker.Stop()
		if err := flushPendingText(); err != nil {
			return fmt.Errorf("write artifact update: %w", err)
		}
	}

	// The assistant reply is persisted by ChatService (the A2A stream consumer); no RAM copy is kept.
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
	obs.Logger(ctx).Error("hosted execution failed", "error", err, "task_id", string(reqCtx.TaskID))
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

// normalizeDataPartMap returns a JSON-safe copy of in without paying a marshal/unmarshal
// round-trip on every streamed data part. Primitive values are copied directly; only values the
// JSON codec would rewrite (nested structs, maps with non-string keys, etc.) fall back to encoding.
func normalizeDataPartMap(in map[string]any) map[string]any {
	if len(in) == 0 {
		return map[string]any{}
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		if nv, ok := normalizeJSONValue(v); ok {
			out[k] = nv
		} else {
			b, err := json.Marshal(in)
			if err != nil {
				return in
			}
			var fallback map[string]any
			if err := json.Unmarshal(b, &fallback); err != nil {
				return in
			}
			return fallback
		}
	}
	return out
}

// normalizeJSONValue copies JSON-native composites in place; returns false for unknown types.
func normalizeJSONValue(v any) (any, bool) {
	switch val := v.(type) {
	case nil, string, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return val, true
	case json.Number:
		return val, true
	case []string:
		out := make([]any, len(val))
		for i, s := range val {
			out[i] = s
		}
		return out, true
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			nv, ok := normalizeJSONValue(item)
			if !ok {
				return nil, false
			}
			out[i] = nv
		}
		return out, true
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, item := range val {
			nv, ok := normalizeJSONValue(item)
			if !ok {
				return nil, false
			}
			out[k] = nv
		}
		return out, true
	case map[string]string:
		out := make(map[string]any, len(val))
		for k, item := range val {
			out[k] = item
		}
		return out, true
	default:
		return nil, false
	}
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

func metadataString(meta map[string]any, key string) string {
	if meta == nil {
		return ""
	}
	if s, ok := meta[key].(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func metadataInt64(meta map[string]any, key string) int64 {
	if meta == nil {
		return 0
	}
	switch v := meta[key].(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case float64:
		return int64(v)
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return n
		}
	}
	return 0
}

func metadataSoftDeadline(meta map[string]any) time.Time {
	if ms := metadataInt64(meta, "soft_deadline_unix_ms"); ms > 0 {
		return time.UnixMilli(ms)
	}
	if durMS := metadataInt64(meta, "agent_timeout_ms"); durMS > 0 {
		return time.Now().Add(time.Duration(durMS) * time.Millisecond)
	}
	return time.Time{}
}

func metadataTaskCheckpoint(meta map[string]any) *domain.TaskCheckpoint {
	if meta == nil {
		return nil
	}
	raw, ok := meta["resume_checkpoint"]
	if !ok || raw == nil {
		return nil
	}
	if cp, ok := raw.(*domain.TaskCheckpoint); ok && cp != nil {
		cpCopy := *cp
		return &cpCopy
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var cp domain.TaskCheckpoint
	if err := json.Unmarshal(b, &cp); err != nil {
		return nil
	}
	if cp.ID == "" && cp.OriginalPrompt == "" && cp.PartialText == "" && cp.TrajectoryJSON == "" {
		return nil
	}
	return &cp
}
