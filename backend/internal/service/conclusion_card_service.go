package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/llm"
)

// GenerateConclusionCardInput is the POST /conversations/:id/conclusion-cards request body.
type GenerateConclusionCardInput struct {
	Scope     string `json:"scope"`
	FromMsgID string `json:"from_msg_id,omitempty"`
	ToMsgID   string `json:"to_msg_id,omitempty"`
	Async     bool   `json:"async,omitempty"`
}

// UpdateConclusionCardInput is the PATCH /conclusion-cards/:cardId request body.
type UpdateConclusionCardInput struct {
	Title            *string                  `json:"title,omitempty"`
	ExecutiveSummary *string                  `json:"executive_summary,omitempty"`
	ActionItems      *[]domain.ActionItem     `json:"action_items,omitempty"`
	Hypotheses       *[]domain.HypothesisItem `json:"hypotheses,omitempty"`
}

// PromoteMemoriesInput selects card items to persist into long-term memory.
type PromoteMemoriesInput struct {
	ConclusionIDs           []string `json:"conclusion_ids,omitempty"`
	ActionItemIDs           []string `json:"action_item_ids,omitempty"`
	HypothesisIDs           []string `json:"hypothesis_ids,omitempty"`
	IncludeExecutiveSummary bool     `json:"include_executive_summary,omitempty"`
}

// ConclusionCardService orchestrates structured conclusion card generation, verification,
// persistence, export, and long-term memory promotion.
type ConclusionCardService struct {
	cards     domain.ConclusionCardRepository
	convRepo  domain.ConversationRepository
	msgRepo   domain.MessageRepository
	runRepo   domain.TaskRunRepository
	toolRepo  domain.ToolExecutionRepository
	attRepo   domain.AttachmentRepository
	qaRepo    domain.QARunRepository
	agentSvc  *AgentService
	memorySvc *MemoryService
	llm       *llm.EinoProvider
	pub       domain.EventPublisher
	verifier  *CitationVerifier

	completeOnceFn func(ctx context.Context, systemPrompt, userPrompt string) (string, error)
}

func NewConclusionCardService(
	cards domain.ConclusionCardRepository,
	convRepo domain.ConversationRepository,
	msgRepo domain.MessageRepository,
	runRepo domain.TaskRunRepository,
	toolRepo domain.ToolExecutionRepository,
	attRepo domain.AttachmentRepository,
	qaRepo domain.QARunRepository,
	agentSvc *AgentService,
	memorySvc *MemoryService,
	llmProvider *llm.EinoProvider,
	pub domain.EventPublisher,
) *ConclusionCardService {
	return &ConclusionCardService{
		cards:     cards,
		convRepo:  convRepo,
		msgRepo:   msgRepo,
		runRepo:   runRepo,
		toolRepo:  toolRepo,
		attRepo:   attRepo,
		qaRepo:    qaRepo,
		agentSvc:  agentSvc,
		memorySvc: memorySvc,
		llm:       llmProvider,
		pub:       pub,
		verifier:  NewCitationVerifier(msgRepo, toolRepo, attRepo, qaRepo),
	}
}

// SetLLMCompletionFunc overrides the LLM completion call (used by deterministic tests).
func (s *ConclusionCardService) SetLLMCompletionFunc(fn func(ctx context.Context, systemPrompt, userPrompt string) (string, error)) {
	s.completeOnceFn = fn
}

func (s *ConclusionCardService) publish(card *domain.ConclusionCard, event string, summary string) {
	if s == nil || s.pub == nil || card == nil {
		return
	}
	if summary == "" {
		summary = card.ExecutiveSummary
	}
	if r := []rune(strings.TrimSpace(summary)); len(r) > 200 {
		summary = string(r[:200]) + "…"
	}
	s.pub.Publish(card.ConversationID, domain.StreamEnvelope{
		Event:          event,
		ConversationID: card.ConversationID,
		Data: map[string]any{
			"card_id": card.ID,
			"status":  card.Status,
			"summary": summary,
		},
	})
}

func (s *ConclusionCardService) nextVersion(ctx context.Context, conversationID string) int {
	if s.cards == nil {
		return 1
	}
	existing, err := s.cards.ListByConversation(ctx, conversationID, 200)
	if err != nil {
		return 1
	}
	maxVersion := 0
	for i := range existing {
		if existing[i].Version > maxVersion {
			maxVersion = existing[i].Version
		}
	}
	return maxVersion + 1
}

// Generate creates a conclusion card for the requested conversation scope.
func (s *ConclusionCardService) Generate(ctx context.Context, conversationID string, in GenerateConclusionCardInput) (*domain.ConclusionCard, error) {
	if s == nil || s.cards == nil || s.convRepo == nil || s.msgRepo == nil {
		return nil, domain.NewInternalError(errors.New("conclusion card service not configured"))
	}
	conv, err := s.convRepo.GetByID(ctx, strings.TrimSpace(conversationID))
	if err != nil {
		if isNotFound(err) {
			return nil, domain.NewNotFoundError("conversation not found")
		}
		return nil, domain.NewInternalError(err)
	}
	scope := strings.ToLower(strings.TrimSpace(in.Scope))
	if scope == "" {
		scope = "latest_round"
	}
	switch scope {
	case "latest_round", "full_conversation", "message_range":
	default:
		return nil, domain.NewValidationError("invalid conclusion card scope %q", in.Scope)
	}
	msgs, err := s.loadScopeMessages(ctx, conv.ID, scope, strings.TrimSpace(in.FromMsgID), strings.TrimSpace(in.ToMsgID))
	if err != nil {
		if _, ok := domain.AsAppError(err); ok {
			return nil, err
		}
		return nil, domain.NewInternalError(err)
	}
	if len(msgs) == 0 {
		return nil, domain.NewValidationError("no messages found in the requested scope")
	}
	fromID := msgs[0].ID
	toID := msgs[len(msgs)-1].ID
	anchor := lastUserMessageID(msgs)

	now := time.Now()
	card := &domain.ConclusionCard{
		ID:               domain.NewID("cc_"),
		WorkspaceID:      "ws_personal",
		ConversationID:   conv.ID,
		RoundAnchorMsgID: anchor,
		FromMsgID:        fromID,
		ToMsgID:          toID,
		Version:          s.nextVersion(ctx, conv.ID),
		Title:            "结论卡生成中…",
		Status:           domain.ConclusionCardStatusGenerating,
		CreatedBy:        "usr_local_owner",
		CreatedAt:        now,
		UpdatedAt:        now,
		Conclusions:      []domain.ConclusionItem{},
		Divergences:      []domain.DivergenceItem{},
		Evidences:        []domain.EvidenceEntry{},
		Hypotheses:       []domain.HypothesisItem{},
		ActionItems:      []domain.ActionItem{},
		Citations:        []domain.CitationRef{},
	}
	if err := s.cards.Create(ctx, card); err != nil {
		return nil, domain.NewInternalError(err)
	}
	s.publish(card, "conclusion_card.generating", "正在生成结论卡…")

	if in.Async {
		go func(cardCopy *domain.ConclusionCard, msgsCopy []domain.Message) {
			genCtx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			_ = s.completeCard(genCtx, conv, cardCopy, msgsCopy)
		}(card, msgs)
		return card, nil
	}
	if err := s.completeCard(ctx, conv, card, msgs); err != nil {
		return nil, err
	}
	return card, nil
}

// completeCard generates content, verifies citations, persists terminal status, and publishes events.
func (s *ConclusionCardService) completeCard(ctx context.Context, conv *domain.Conversation, card *domain.ConclusionCard, msgs []domain.Message) error {
	content, modelUsed, genErr := s.synthesize(ctx, conv, msgs)
	if genErr != nil {
		card.Status = domain.ConclusionCardStatusFailed
		card.ErrorMessage = genErr.Error()
		card.UpdatedAt = time.Now()
		if s.cards != nil {
			_ = s.cards.Update(ctx, card)
		}
		s.publish(card, "conclusion_card.failed", genErr.Error())
		return genErr
	}
	card.Title = content.Title
	card.ExecutiveSummary = content.ExecutiveSummary
	card.Conclusions = content.Conclusions
	card.Divergences = content.Divergences
	card.Evidences = content.Evidences
	card.Hypotheses = content.Hypotheses
	card.ActionItems = content.ActionItems
	card.Citations = content.Citations
	card.ConfidenceLevel = content.ConfidenceLevel
	card.ModelUsed = modelUsed

	// Deterministic server-side citation verification (anti-hallucination gate).
	verifiedCitations, verifiedEvidences, res := s.verifier.Verify(ctx, conv.ID, card.Citations, card.Evidences)
	card.Citations = verifiedCitations
	card.Evidences = verifiedEvidences
	card.ConfidenceLevel = resolveCardConfidence(card.ConfidenceLevel, res)

	metrics, err := s.computeMetrics(ctx, conv.ID, msgs)
	if err == nil {
		card.Metrics = metrics
	}
	card.Status = domain.ConclusionCardStatusCompleted
	card.ErrorMessage = ""
	card.UpdatedAt = time.Now()
	if err := s.cards.Update(ctx, card); err != nil {
		card.Status = domain.ConclusionCardStatusFailed
		card.ErrorMessage = err.Error()
		s.publish(card, "conclusion_card.failed", "保存结论卡失败")
		return domain.NewInternalError(err)
	}
	s.publish(card, "conclusion_card.ready", card.ExecutiveSummary)
	return nil
}

func resolveCardConfidence(current string, res CitationVerificationResult) string {
	cur := strings.ToLower(strings.TrimSpace(current))
	if cur != "high" && cur != "medium" && cur != "low" {
		cur = ""
	}
	if res.Total == 0 {
		return "low"
	}
	ratio := float64(res.VerifiedCount) / float64(res.Total)
	derived := "low"
	if ratio >= 0.8 {
		derived = "high"
	} else if ratio >= 0.4 {
		derived = "medium"
	}
	if cur == "" {
		return derived
	}
	rank := map[string]int{"low": 0, "medium": 1, "high": 2}
	if rank[derived] < rank[cur] {
		return derived
	}
	return cur
}

// synthesize builds the card content via LLM (with one schema-repair retry) or deterministic fallback.
func (s *ConclusionCardService) synthesize(ctx context.Context, conv *domain.Conversation, msgs []domain.Message) (conclusionCardLLMOutput, string, error) {
	corpus, agentNames, toolCount := s.buildCorpus(ctx, conv.ID, msgs)
	model := s.resolveModelName(ctx)

	raw, llmErr := s.callLLM(ctx, buildConclusionCardSystemPrompt(), buildConclusionCardUserPrompt(conv, corpus))
	if llmErr == nil && strings.TrimSpace(raw) != "" {
		out, parseErr := parseConclusionCardLLMOutput(raw)
		if parseErr == nil {
			return normalizeLLMOutput(out, msgs, conv), model, nil
		}
		// One schema-repair retry including the parse error and required schema.
		repairPrompt := buildConclusionCardRepairPrompt(conv, corpus, raw, parseErr)
		raw2, llmErr2 := s.callLLM(ctx, buildConclusionCardSystemPrompt(), repairPrompt)
		if llmErr2 == nil {
			if out2, parseErr2 := parseConclusionCardLLMOutput(raw2); parseErr2 == nil {
				return normalizeLLMOutput(out2, msgs, conv), model, nil
			}
		}
	}

	_ = toolCount
	out := buildDeterministicConclusionCard(conv, msgs, agentNames)
	return out, "deterministic", nil
}

func (s *ConclusionCardService) resolveModelName(ctx context.Context) string {
	if s.llm != nil {
		if _, _, _, model := s.llm.ResolveConfig(ctx, domain.LLMConfig{}); strings.TrimSpace(model) != "" {
			return model
		}
	}
	return "unknown"
}

func (s *ConclusionCardService) callLLM(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	attrCtx := domain.WithTokenUsageAttribution(ctx, domain.TokenUsageAttribution{
		Source: "conclusion_card",
		CallID: domain.NewID("llm_"),
	})
	if s.completeOnceFn != nil {
		return s.completeOnceFn(attrCtx, systemPrompt, userPrompt)
	}
	if s.llm == nil {
		return "", errors.New("llm not configured")
	}
	return s.llm.CompleteOnce(attrCtx, systemPrompt, userPrompt)
}

func buildConclusionCardSystemPrompt() string {
	return `你是严谨的群聊结论提炼引擎。你的输出必须是单个严格合法的 JSON 对象，不得包含 Markdown 代码块或任何解释性文字。
必须基于提供的锚点材料写作，禁止编造不存在的消息、工具执行、附件或 QA 发现项；每个断言都必须通过 citation_ids 关联到 citations 中的条目。
JSON Schema：
{
  "title": "string",
  "executive_summary": "string",
  "confidence_level": "high|medium|low",
  "conclusions": [{"id":"con_1","statement":"string","rationale":"string","consensus_agents":["专家名"],"confidence":"high|medium|low","citation_ids":["C1"]}],
  "divergences": [{"id":"div_1","topic":"string","positions":[{"agent_id":"string","agent_name":"string","stance":"string","argument":"string","citation_ids":["C1"]}],"resolution_status":"unresolved|deferred|conditional","suggested_tiebreaker":"string"}],
  "evidences": [{"id":"ev_1","claim":"string","kind":"message|tool_execution|attachment|qa_finding","strength":"verified|observed|inferred","citation_ids":["C1"]}],
  "hypotheses": [{"id":"hyp_1","hypothesis":"string","risk_if_false":"high|medium|low","verification_method":"string","owner_suggestion":"string","status":"open|verified|falsified","citation_ids":["C1"]}],
  "action_items": [{"id":"act_1","title":"string","description":"string","priority":"P0|P1|P2","owner":"string","due_hint":"string","status":"todo|in_progress|done","citation_ids":["C1"]}],
  "citations": [{"cite_id":"C1","source_type":"message|tool_execution|attachment|qa_finding","message_id":"string","agent_id":"string","agent_name":"string","tool_execution_id":"string","attachment_id":"string","qa_finding_id":"string","quote":"原文中逐字存在的片段","char_start":0,"char_end":0,"verified":false}]
}
引用规则：
- 引用群聊消息时 source_type="message"，quote 必须逐字取自该 [Mx|msg_id] 锚点消息正文。
- 引用工具执行时 source_type="tool_execution" 并填写 tool_execution_id；引用附件填 attachment_id；引用 QA 发现填 qa_finding_id。
- 所有 citation_id（如 C1）必须出现在 citations 数组中。`
}

func buildConclusionCardUserPrompt(conv *domain.Conversation, corpus string) string {
	return fmt.Sprintf("会话标题：%s\n会话 ID：%s\n\n以下是带锚点的讨论材料（[M#|message_id|发言人]、[T#|tool_execution_id|工具名]、[A#|attachment_id|文件名]、[Q#|qa_finding_id|标题]）：\n\n%s\n\n请严格输出 JSON 结论卡。",
		conv.Title, conv.ID, corpus)
}

func buildConclusionCardRepairPrompt(conv *domain.Conversation, corpus, previous string, parseErr error) string {
	prev := previous
	if r := []rune(prev); len(r) > 12000 {
		prev = string(r[:12000]) + "…"
	}
	return fmt.Sprintf("上一次输出无法通过 JSON 解析：%v。请只输出符合 Schema 的单个 JSON 对象，不要代码块，不要额外文字。\n会话标题：%s\n会话 ID：%s\n\n锚点材料：\n%s\n\n上次输出片段：\n%s",
		parseErr, conv.Title, conv.ID, corpus, prev)
}

func parseConclusionCardLLMOutput(raw string) (conclusionCardLLMOutput, error) {
	trimmed := strings.TrimSpace(raw)
	// Strip optional ```json fences defensively.
	if strings.HasPrefix(trimmed, "```") {
		trimmed = strings.TrimPrefix(trimmed, "```json")
		trimmed = strings.TrimPrefix(trimmed, "```JSON")
		trimmed = strings.TrimPrefix(trimmed, "```")
		trimmed = strings.TrimSuffix(trimmed, "```")
		trimmed = strings.TrimSpace(trimmed)
	}
	start := strings.Index(trimmed, "{")
	end := strings.LastIndex(trimmed, "}")
	if start < 0 || end <= start {
		return conclusionCardLLMOutput{}, errors.New("response does not contain a JSON object")
	}
	var out conclusionCardLLMOutput
	if err := json.Unmarshal([]byte(trimmed[start:end+1]), &out); err != nil {
		return conclusionCardLLMOutput{}, err
	}
	return out, nil
}

type conclusionCardLLMOutput struct {
	Title            string                  `json:"title"`
	ExecutiveSummary string                  `json:"executive_summary"`
	ConfidenceLevel  string                  `json:"confidence_level"`
	Conclusions      []domain.ConclusionItem `json:"conclusions"`
	Divergences      []domain.DivergenceItem `json:"divergences"`
	Evidences        []domain.EvidenceEntry  `json:"evidences"`
	Hypotheses       []domain.HypothesisItem `json:"hypotheses"`
	ActionItems      []domain.ActionItem     `json:"action_items"`
	Citations        []domain.CitationRef    `json:"citations"`
}

func normalizeLLMOutput(out conclusionCardLLMOutput, msgs []domain.Message, conv *domain.Conversation) conclusionCardLLMOutput {
	if strings.TrimSpace(out.Title) == "" {
		out.Title = defaultCardTitle(conv, msgs)
	}
	if strings.TrimSpace(out.ExecutiveSummary) == "" {
		out.ExecutiveSummary = "已生成结构化结论卡。"
	}
	out.ConfidenceLevel = normalizeConfidence(out.ConfidenceLevel, "medium")
	out.Citations = normalizeCitations(out.Citations)
	citeIDs := map[string]bool{}
	for _, c := range out.Citations {
		citeIDs[c.CiteID] = true
	}
	out.Conclusions = normalizeConclusions(out.Conclusions)
	for i := range out.Conclusions {
		out.Conclusions[i].CitationIDs = filterCitationIDs(out.Conclusions[i].CitationIDs, citeIDs)
		if out.Conclusions[i].Confidence == "" {
			out.Conclusions[i].Confidence = "medium"
		} else {
			out.Conclusions[i].Confidence = normalizeConfidence(out.Conclusions[i].Confidence, "medium")
		}
	}
	for i := range out.Divergences {
		d := &out.Divergences[i]
		if strings.TrimSpace(d.ID) == "" {
			d.ID = fmt.Sprintf("div_%d", i+1)
		}
		if d.ResolutionStatus != "deferred" && d.ResolutionStatus != "conditional" {
			d.ResolutionStatus = "unresolved"
		}
		for j := range d.Positions {
			d.Positions[j].CitationIDs = filterCitationIDs(d.Positions[j].CitationIDs, citeIDs)
		}
	}
	for i := range out.Evidences {
		e := &out.Evidences[i]
		if strings.TrimSpace(e.ID) == "" {
			e.ID = fmt.Sprintf("ev_%d", i+1)
		}
		if e.Strength != "verified" && e.Strength != "inferred" {
			e.Strength = "observed"
		}
		e.CitationIDs = filterCitationIDs(e.CitationIDs, citeIDs)
		e.VerifiedByServer = false
	}
	for i := range out.Hypotheses {
		h := &out.Hypotheses[i]
		if strings.TrimSpace(h.ID) == "" {
			h.ID = fmt.Sprintf("hyp_%d", i+1)
		}
		if h.RiskIfFalse != "high" && h.RiskIfFalse != "medium" && h.RiskIfFalse != "low" {
			h.RiskIfFalse = "medium"
		}
		if h.Status != "verified" && h.Status != "falsified" {
			h.Status = "open"
		}
		h.CitationIDs = filterCitationIDs(h.CitationIDs, citeIDs)
	}
	for i := range out.ActionItems {
		a := &out.ActionItems[i]
		if strings.TrimSpace(a.ID) == "" {
			a.ID = fmt.Sprintf("act_%d", i+1)
		}
		if a.Priority != "P0" && a.Priority != "P1" && a.Priority != "P2" {
			a.Priority = "P1"
		}
		if a.Status != "in_progress" && a.Status != "done" {
			a.Status = "todo"
		}
		a.CitationIDs = filterCitationIDs(a.CitationIDs, citeIDs)
	}
	// Drop citations that were not referenced anywhere? Keep them for transparency/verification.
	return out
}

func normalizeConfidence(raw, fallback string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "high" || v == "medium" || v == "low" {
		return v
	}
	return fallback
}

func normalizeCitations(citations []domain.CitationRef) []domain.CitationRef {
	out := make([]domain.CitationRef, 0, len(citations))
	for i, c := range citations {
		if strings.TrimSpace(c.CiteID) == "" {
			c.CiteID = fmt.Sprintf("C%d", i+1)
		}
		c.CiteID = strings.TrimSpace(c.CiteID)
		c.SourceType = strings.ToLower(strings.TrimSpace(c.SourceType))
		c.MessageID = strings.TrimSpace(c.MessageID)
		c.ToolExecutionID = strings.TrimSpace(c.ToolExecutionID)
		c.AttachmentID = strings.TrimSpace(c.AttachmentID)
		c.QAFindingID = strings.TrimSpace(c.QAFindingID)
		c.Verified = false
		c.VerifyNote = ""
		out = append(out, c)
	}
	return out
}

func normalizeConclusions(items []domain.ConclusionItem) []domain.ConclusionItem {
	out := make([]domain.ConclusionItem, 0, len(items))
	for i := range items {
		c := items[i]
		if strings.TrimSpace(c.ID) == "" {
			c.ID = fmt.Sprintf("con_%d", i+1)
		}
		out = append(out, c)
	}
	return out
}

func filterCitationIDs(ids []string, valid map[string]bool) []string {
	if len(ids) == 0 {
		return nil
	}
	out := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] || !valid[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func defaultCardTitle(conv *domain.Conversation, msgs []domain.Message) string {
	title := strings.TrimSpace(conv.Title)
	if title == "" {
		for i := len(msgs) - 1; i >= 0; i-- {
			if msgs[i].SenderType == domain.SenderTypeUser {
				if t := strings.TrimSpace(conclusionMessageText(msgs[i].PartsJSON)); t != "" {
					if r := []rune(t); len(r) > 40 {
						t = string(r[:40]) + "…"
					}
					title = t
					break
				}
			}
		}
	}
	if title == "" {
		title = "群聊"
	}
	return "结论卡 · " + title
}

// buildDeterministicConclusionCard produces a valid, fully grounded card without any LLM call.
func buildDeterministicConclusionCard(conv *domain.Conversation, msgs []domain.Message, agentNames map[string]string) conclusionCardLLMOutput {
	out := conclusionCardLLMOutput{
		Title:       defaultCardTitle(conv, msgs),
		Conclusions: []domain.ConclusionItem{},
		Divergences: []domain.DivergenceItem{},
		Evidences:   []domain.EvidenceEntry{},
		Hypotheses:  []domain.HypothesisItem{},
		ActionItems: []domain.ActionItem{},
		Citations:   []domain.CitationRef{},
	}
	citeSeq := 0
	addCitation := func(sourceType, messageID, agentID, agentName, quote string) string {
		citeSeq++
		id := fmt.Sprintf("C%d", citeSeq)
		out.Citations = append(out.Citations, domain.CitationRef{
			CiteID:     id,
			SourceType: sourceType,
			MessageID:  messageID,
			AgentID:    agentID,
			AgentName:  agentName,
			Quote:      quote,
		})
		return id
	}

	type agentTurn struct {
		msg       domain.Message
		text      string
		agentID   string
		agentName string
	}
	var turns []agentTurn
	for _, m := range msgs {
		if m.SenderType != domain.SenderTypeAgent {
			continue
		}
		if m.Status == domain.MessageStatusStreaming || m.Status == domain.MessageStatusPending || m.Status == domain.MessageStatusFailed {
			continue
		}
		text := strings.TrimSpace(conclusionMessageText(m.PartsJSON))
		if text == "" {
			continue
		}
		agentID := ""
		if m.SenderAgentID != nil {
			agentID = *m.SenderAgentID
		}
		name := agentNames[agentID]
		if name == "" {
			name = agentID
		}
		if name == "" {
			name = "专家"
		}
		turns = append(turns, agentTurn{msg: m, text: text, agentID: agentID, agentName: name})
	}

	// Keep the newest turns to bound card size.
	if len(turns) > 8 {
		turns = turns[len(turns)-8:]
	}
	for i, t := range turns {
		quote := prefixRunes(t.text, 160)
		citeID := addCitation(domain.CitationSourceMessage, t.msg.ID, t.agentID, t.agentName, quote)
		statement := prefixRunes(strings.Join(strings.Fields(t.text), " "), 120)
		out.Conclusions = append(out.Conclusions, domain.ConclusionItem{
			ID:              fmt.Sprintf("con_%d", i+1),
			Statement:       statement,
			Rationale:       t.agentName + " 的发言要点",
			ConsensusAgents: []string{t.agentName},
			Confidence:      "medium",
			CitationIDs:     []string{citeID},
		})
		out.Evidences = append(out.Evidences, domain.EvidenceEntry{
			ID:          fmt.Sprintf("ev_%d", i+1),
			Claim:       statement,
			Kind:        domain.CitationSourceMessage,
			Strength:    "observed",
			CitationIDs: []string{citeID},
		})
	}

	// Extract action-like and hypothesis-like lines deterministically.
	actionKeywords := []string{"建议", "下一步", "行动项", "待办", "需要尽快", "应当", "TODO", "todo"}
	hypKeywords := []string{"假设", "待验证", "需要验证", "可能存在", "需要进一步验证"}
	for _, m := range msgs {
		if m.Status == domain.MessageStatusStreaming || m.Status == domain.MessageStatusPending || m.Status == domain.MessageStatusFailed {
			continue
		}
		text := conclusionMessageText(m.PartsJSON)
		if strings.TrimSpace(text) == "" {
			continue
		}
		agentID := ""
		name := "用户"
		if m.SenderType == domain.SenderTypeAgent {
			if m.SenderAgentID != nil {
				agentID = *m.SenderAgentID
			}
			name = agentNames[agentID]
			if name == "" {
				name = "专家"
			}
		}
		for _, rawLine := range strings.Split(text, "\n") {
			trimmedLine := strings.TrimSpace(rawLine)
			line := strings.TrimSpace(strings.TrimLeft(trimmedLine, "-*•0123456789.、) "))
			if line == "" {
				continue
			}
			lower := strings.ToLower(line)
			if len(out.ActionItems) < 4 && containsAny(lower, actionKeywords) && len([]rune(line)) <= 200 {
				citeID := addCitation(domain.CitationSourceMessage, m.ID, agentID, name, prefixRunes(line, 120))
				out.ActionItems = append(out.ActionItems, domain.ActionItem{
					ID:          fmt.Sprintf("act_%d", len(out.ActionItems)+1),
					Title:       prefixRunes(line, 80),
					Description: line,
					Priority:    "P1",
					Status:      "todo",
					CitationIDs: []string{citeID},
				})
			}
			if len(out.Hypotheses) < 4 && containsAny(lower, hypKeywords) && len([]rune(line)) <= 200 {
				citeID := addCitation(domain.CitationSourceMessage, m.ID, agentID, name, prefixRunes(line, 120))
				out.Hypotheses = append(out.Hypotheses, domain.HypothesisItem{
					ID:                 fmt.Sprintf("hyp_%d", len(out.Hypotheses)+1),
					Hypothesis:         prefixRunes(line, 100),
					RiskIfFalse:        "medium",
					VerificationMethod: "补充证据或实验验证",
					Status:             "open",
					CitationIDs:        []string{citeID},
				})
			}
		}
	}

	if len(out.Conclusions) > 0 {
		parts := make([]string, 0, len(out.Conclusions))
		for _, c := range out.Conclusions {
			parts = append(parts, c.Statement)
		}
		out.ExecutiveSummary = fmt.Sprintf("本次范围共形成 %d 条结构化结论：%s", len(out.Conclusions), prefixRunes(strings.Join(parts, "；"), 500))
		out.ConfidenceLevel = "medium"
	} else {
		out.ExecutiveSummary = fmt.Sprintf("本次范围共包含 %d 条消息，暂未识别到专家回复内容。", len(msgs))
		out.ConfidenceLevel = "low"
	}
	return out
}

func containsAny(s string, keywords []string) bool {
	for _, k := range keywords {
		if strings.Contains(s, strings.ToLower(k)) {
			return true
		}
	}
	return false
}

func prefixRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func (s *ConclusionCardService) buildCorpus(ctx context.Context, conversationID string, msgs []domain.Message) (string, map[string]string, int) {
	agentIDs := make([]string, 0)
	for _, m := range msgs {
		if m.SenderAgentID != nil && strings.TrimSpace(*m.SenderAgentID) != "" {
			agentIDs = append(agentIDs, *m.SenderAgentID)
		}
	}
	agentNames := map[string]string{}
	if s.agentSvc != nil && len(agentIDs) > 0 {
		if agents, err := s.agentSvc.GetByIDs(ctx, agentIDs); err == nil {
			for id, a := range agents {
				agentNames[id] = a.Name
			}
		}
	}

	var b strings.Builder
	for i, m := range msgs {
		speaker := "用户"
		if m.SenderType == domain.SenderTypeAgent {
			speaker = "专家"
			if m.SenderAgentID != nil {
				if name := agentNames[*m.SenderAgentID]; name != "" {
					speaker = name
				} else if *m.SenderAgentID != "" {
					speaker = *m.SenderAgentID
				}
			}
		} else if m.SenderType == domain.SenderTypeSystem {
			speaker = "系统"
		}
		text := prefixRunes(strings.TrimSpace(conclusionMessageText(m.PartsJSON)), 20000)
		b.WriteString(fmt.Sprintf("[M%d|%s|%s]\n%s\n\n", i+1, m.ID, speaker, text))
	}

	msgIDSet := make(map[string]bool, len(msgs))
	for _, m := range msgs {
		msgIDSet[m.ID] = true
	}
	toolCount := 0
	if s.toolRepo != nil {
		if tools, err := s.toolRepo.List(ctx, conversationID, domain.MaxPageLimit); err == nil {
			// List returns newest-first; reverse to chronological for the prompt.
			for i, j := 0, len(tools)-1; i < j; i, j = i+1, j-1 {
				tools[i], tools[j] = tools[j], tools[i]
			}
			for _, t := range tools {
				if len(msgIDSet) > 0 && t.MessageID != "" && !msgIDSet[t.MessageID] {
					continue
				}
				toolCount++
				b.WriteString(fmt.Sprintf("[T%d|%s|%s]\nstatus=%s summary=%s output=%s\n\n",
					toolCount, t.ID, t.ToolName, t.Status, prefixRunes(t.Summary, 1000), prefixRunes(t.Output, 4000)))
			}
		}
	}
	if s.attRepo != nil {
		ids := make([]string, 0, len(msgs))
		for _, m := range msgs {
			ids = append(ids, m.ID)
		}
		if atts, err := s.attRepo.ListByMessageIDs(ctx, ids); err == nil {
			for i, a := range atts {
				b.WriteString(fmt.Sprintf("[A%d|%s|%s] mime=%s size=%d\n\n", i+1, a.ID, a.FileName, a.MimeType, a.SizeBytes))
			}
		}
	}
	if s.qaRepo != nil {
		if runs, err := s.qaRepo.List(ctx, conversationID, 50); err == nil {
			seq := 0
			for _, run := range runs {
				if len(msgs) > 0 && !run.StartedAt.IsZero() {
					first, last := msgs[0].CreatedAt, msgs[len(msgs)-1].CreatedAt
					if run.StartedAt.Before(first.Add(-time.Minute)) || run.StartedAt.After(last.Add(time.Minute)) {
						continue
					}
				}
				for _, f := range run.Findings {
					seq++
					b.WriteString(fmt.Sprintf("[Q%d|%s|%s] severity=%s classification=%s desc=%s\n\n",
						seq, f.ID, f.Title, f.Severity, f.Classification, prefixRunes(f.Description, 1000)))
				}
			}
		}
	}

	corpus := b.String()
	budget := domain.DefaultContextMaxTokens
	if s.memorySvc != nil {
		if p := s.memorySvc.EffectiveContextPolicy(ctx); p.MaxContextTokens > 0 {
			budget = p.MaxContextTokens
		}
	}
	if int(llm.EstimateTextTokens(corpus)) > budget {
		maxRunes := budget * 3 / 4
		if maxRunes < 4000 {
			maxRunes = 4000
		}
		r := []rune(corpus)
		if len(r) > maxRunes {
			head := maxRunes / 4
			tail := maxRunes - head
			corpus = string(r[:head]) + "\n…[中间较早材料已按 300K Token 预算折叠]…\n" + string(r[len(r)-tail:])
		}
	}
	return corpus, agentNames, toolCount
}

func (s *ConclusionCardService) computeMetrics(ctx context.Context, conversationID string, msgs []domain.Message) (domain.ConclusionMetrics, error) {
	m := domain.ConclusionMetrics{MessageCount: len(msgs)}
	agentSet := map[string]bool{}
	for _, msg := range msgs {
		if msg.SenderType == domain.SenderTypeAgent && msg.SenderAgentID != nil && *msg.SenderAgentID != "" {
			agentSet[*msg.SenderAgentID] = true
		}
	}
	m.ParticipatingAgents = len(agentSet)
	if len(msgs) > 0 {
		first := msgs[0].CreatedAt
		last := msgs[len(msgs)-1].CreatedAt
		m.TotalDurationMS = last.Sub(first).Milliseconds()
	}
	if s.toolRepo != nil {
		if tools, err := s.toolRepo.List(ctx, conversationID, domain.MaxPageLimit); err == nil {
			for _, t := range tools {
				if len(msgs) > 0 && t.MessageID != "" && !messageInSlice(msgs, t.MessageID) {
					continue
				}
				m.ToolCallCount++
				if t.DurationMS > 0 && t.DurationMS > m.TotalDurationMS {
					m.TotalDurationMS = t.DurationMS
				}
			}
		}
	}
	if s.runRepo != nil {
		if runs, err := s.runRepo.ListByConversation(ctx, conversationID, domain.MaxPageLimit); err == nil {
			for _, r := range runs {
				m.TotalTokens += usageJSONTotalTokens(r.UsageJSON)
			}
		}
	}
	return m, nil
}

func messageInSlice(msgs []domain.Message, id string) bool {
	for i := range msgs {
		if msgs[i].ID == id {
			return true
		}
	}
	return false
}

func usageJSONTotalTokens(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return 0
	}
	if v, ok := obj["total_tokens"]; ok {
		return toInt64(v)
	}
	if v, ok := obj["TotalTokens"]; ok {
		return toInt64(v)
	}
	return 0
}

func toInt64(v any) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	case int:
		return int64(n)
	case string:
		i, _ := strconv.ParseInt(strings.TrimSpace(n), 10, 64)
		return i
	}
	return 0
}

// loadScopeMessages returns chronologically ordered messages selected by scope.
func (s *ConclusionCardService) loadScopeMessages(ctx context.Context, conversationID, scope, fromMsgID, toMsgID string) ([]domain.Message, error) {
	const maxMessages = 1000
	var all []domain.Message
	offset := 0
	for len(all) < maxMessages {
		page, err := s.msgRepo.ListByConversation(ctx, conversationID, domain.MaxPageLimit, offset)
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			break
		}
		all = append(all, page...)
		if len(page) < domain.MaxPageLimit {
			break
		}
		offset += len(page)
	}
	if len(all) > maxMessages {
		all = all[len(all)-maxMessages:]
	}

	switch scope {
	case "latest_round":
		start := 0
		for i := len(all) - 1; i >= 0; i-- {
			if all[i].SenderType == domain.SenderTypeUser {
				start = i
				break
			}
		}
		return all[start:], nil
	case "message_range":
		start, end := 0, len(all)-1
		if fromMsgID != "" {
			found := false
			for i := range all {
				if all[i].ID == fromMsgID {
					start = i
					found = true
					break
				}
			}
			if !found {
				return nil, domain.NewValidationError("from_msg_id not found in conversation")
			}
		}
		if toMsgID != "" {
			found := false
			for i := range all {
				if all[i].ID == toMsgID {
					end = i
					found = true
					break
				}
			}
			if !found {
				return nil, domain.NewValidationError("to_msg_id not found in conversation")
			}
		}
		if start > end {
			return nil, domain.NewValidationError("from_msg_id must not be after to_msg_id")
		}
		return all[start : end+1], nil
	default: // full_conversation
		return all, nil
	}
}

func lastUserMessageID(msgs []domain.Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].SenderType == domain.SenderTypeUser {
			return msgs[i].ID
		}
	}
	if len(msgs) > 0 {
		return msgs[len(msgs)-1].ID
	}
	return ""
}

func isNotFound(err error) bool {
	if err == nil {
		return false
	}
	if e, ok := domain.AsAppError(err); ok && e.Kind == domain.ErrorKindNotFound {
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "not found") || strings.Contains(strings.ToLower(err.Error()), "record not found")
}

// List returns conclusion cards for a conversation ordered newest-first.
func (s *ConclusionCardService) List(ctx context.Context, conversationID string, limit int) ([]domain.ConclusionCard, error) {
	if s == nil || s.cards == nil {
		return nil, domain.NewInternalError(errors.New("conclusion card service not configured"))
	}
	items, err := s.cards.ListByConversation(ctx, strings.TrimSpace(conversationID), limit)
	if err != nil {
		return nil, domain.NewInternalError(err)
	}
	if items == nil {
		items = []domain.ConclusionCard{}
	}
	return items, nil
}

// Get returns a single conclusion card.
func (s *ConclusionCardService) Get(ctx context.Context, cardID string) (*domain.ConclusionCard, error) {
	if s == nil || s.cards == nil {
		return nil, domain.NewInternalError(errors.New("conclusion card service not configured"))
	}
	card, err := s.cards.GetByID(ctx, strings.TrimSpace(cardID))
	if err != nil {
		if isNotFound(err) {
			return nil, domain.NewNotFoundError("conclusion card not found")
		}
		return nil, domain.NewInternalError(err)
	}
	return card, nil
}

// Update applies manual edits and action/hypothesis status updates.
func (s *ConclusionCardService) Update(ctx context.Context, cardID string, in UpdateConclusionCardInput) (*domain.ConclusionCard, error) {
	card, err := s.Get(ctx, cardID)
	if err != nil {
		return nil, err
	}
	if in.Title != nil {
		if t := strings.TrimSpace(*in.Title); t != "" {
			card.Title = t
		}
	}
	if in.ExecutiveSummary != nil {
		card.ExecutiveSummary = strings.TrimSpace(*in.ExecutiveSummary)
	}
	if in.ActionItems != nil {
		items := *in.ActionItems
		for i := range items {
			if strings.TrimSpace(items[i].Title) == "" {
				return nil, domain.NewValidationError("action item title is required")
			}
			if items[i].Priority != "P0" && items[i].Priority != "P1" && items[i].Priority != "P2" {
				items[i].Priority = "P1"
			}
			if items[i].Status != "todo" && items[i].Status != "in_progress" && items[i].Status != "done" {
				items[i].Status = "todo"
			}
		}
		card.ActionItems = items
	}
	if in.Hypotheses != nil {
		items := *in.Hypotheses
		for i := range items {
			if strings.TrimSpace(items[i].Hypothesis) == "" {
				return nil, domain.NewValidationError("hypothesis text is required")
			}
			if items[i].Status != "open" && items[i].Status != "verified" && items[i].Status != "falsified" {
				items[i].Status = "open"
			}
			if items[i].RiskIfFalse != "high" && items[i].RiskIfFalse != "medium" && items[i].RiskIfFalse != "low" {
				items[i].RiskIfFalse = "medium"
			}
		}
		card.Hypotheses = items
	}
	if err := s.cards.Update(ctx, card); err != nil {
		return nil, domain.NewInternalError(err)
	}
	return card, nil
}

// Delete removes a conclusion card.
func (s *ConclusionCardService) Delete(ctx context.Context, cardID string) error {
	if s == nil || s.cards == nil {
		return domain.NewInternalError(errors.New("conclusion card service not configured"))
	}
	if err := s.cards.Delete(ctx, strings.TrimSpace(cardID)); err != nil {
		if isNotFound(err) {
			return domain.NewNotFoundError("conclusion card not found")
		}
		return domain.NewInternalError(err)
	}
	return nil
}

// Export renders a card in the requested format.
func (s *ConclusionCardService) Export(ctx context.Context, cardID, format string) ([]byte, string, string, error) {
	card, err := s.Get(ctx, cardID)
	if err != nil {
		return nil, "", "", err
	}
	return RenderConclusionCard(card, format)
}

// PromoteMemories persists selected card items into long-term memory as decision records.
func (s *ConclusionCardService) PromoteMemories(ctx context.Context, cardID string, in PromoteMemoriesInput) ([]*domain.Memory, error) {
	if s.memorySvc == nil {
		return nil, domain.NewInternalError(errors.New("memory service not configured"))
	}
	card, err := s.Get(ctx, cardID)
	if err != nil {
		return nil, err
	}
	convID := card.ConversationID
	scope := domain.MemoryScopeGroup
	decision := domain.MemoryCategoryDecision
	importances := 0.8
	created := make([]*domain.Memory, 0)

	allSelected := len(in.ConclusionIDs) == 0 && len(in.ActionItemIDs) == 0 && len(in.HypothesisIDs) == 0 && !in.IncludeExecutiveSummary
	if in.IncludeExecutiveSummary && strings.TrimSpace(card.ExecutiveSummary) != "" {
		mem, err := s.memorySvc.Create(ctx, CreateMemoryInput{
			Scope:          scope,
			ConversationID: &convID,
			Category:       decision,
			Content:        "【结论摘要】" + strings.TrimSpace(card.ExecutiveSummary),
			Importance:     &importances,
		})
		if err != nil {
			return created, domain.NewInternalError(err)
		}
		created = append(created, mem)
	}
	selectedIDs := func(ids []string) map[string]bool {
		out := map[string]bool{}
		for _, id := range ids {
			out[strings.TrimSpace(id)] = true
		}
		return out
	}
	conIDs := selectedIDs(in.ConclusionIDs)
	actIDs := selectedIDs(in.ActionItemIDs)
	hypIDs := selectedIDs(in.HypothesisIDs)
	if len(conIDs) == 0 && len(actIDs) == 0 && len(hypIDs) == 0 && !in.IncludeExecutiveSummary {
		for i := range card.Conclusions {
			conIDs[card.Conclusions[i].ID] = true
		}
		for i := range card.ActionItems {
			actIDs[card.ActionItems[i].ID] = true
		}
	}
	for _, c := range card.Conclusions {
		if !allSelected && !conIDs[c.ID] {
			continue
		}
		if strings.TrimSpace(c.Statement) == "" {
			continue
		}
		mem, err := s.memorySvc.Create(ctx, CreateMemoryInput{
			Scope:          scope,
			ConversationID: &convID,
			Category:       decision,
			Content:        "【结论】" + strings.TrimSpace(c.Statement),
			Importance:     &importances,
		})
		if err != nil {
			return created, domain.NewInternalError(err)
		}
		created = append(created, mem)
	}
	for _, a := range card.ActionItems {
		if !allSelected && !actIDs[a.ID] {
			continue
		}
		imp := 0.7
		content := "【行动项】" + strings.TrimSpace(a.Title)
		if strings.TrimSpace(a.Description) != "" {
			content += "：" + strings.TrimSpace(a.Description)
		}
		mem, err := s.memorySvc.Create(ctx, CreateMemoryInput{
			Scope:          scope,
			ConversationID: &convID,
			Category:       decision,
			Content:        content,
			Importance:     &imp,
		})
		if err != nil {
			return created, domain.NewInternalError(err)
		}
		created = append(created, mem)
	}
	for _, h := range card.Hypotheses {
		if len(hypIDs) == 0 || !hypIDs[h.ID] {
			continue
		}
		imp := 0.6
		mem, err := s.memorySvc.Create(ctx, CreateMemoryInput{
			Scope:          scope,
			ConversationID: &convID,
			Category:       decision,
			Content:        "【待验证假设】" + strings.TrimSpace(h.Hypothesis),
			Importance:     &imp,
		})
		if err != nil {
			return created, domain.NewInternalError(err)
		}
		created = append(created, mem)
	}
	if len(created) == 0 {
		return nil, domain.NewValidationError("no matching conclusion card items to promote")
	}
	return created, nil
}
