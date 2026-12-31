package service_test

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/service"
)

type captureCardPub struct {
	events []domain.StreamEnvelope
}

func (p *captureCardPub) Publish(_ string, env domain.StreamEnvelope) {
	p.events = append(p.events, env)
}

type conclusionTestEnv struct {
	ctx       context.Context
	convRepo  *repository.ConversationRepo
	msgRepo   *repository.MessageRepo
	runRepo   *repository.TaskRunRepo
	toolRepo  *repository.ToolExecutionRepo
	attRepo   *repository.AttachmentRepo
	qaRepo    *repository.QARunRepo
	cardRepo  *repository.ConclusionCardRepo
	memRepo   *repository.MemoryRepo
	memSvc    *service.MemoryService
	svc       *service.ConclusionCardService
	replaySvc *service.ConversationReplayService
	verifier  *service.CitationVerifier
	pub       *captureCardPub
	base      time.Time
	conv1     *domain.Conversation
	conv2     *domain.Conversation
	msgs      map[string]*domain.Message
}

func setupConclusionTestEnv(t *testing.T) *conclusionTestEnv {
	t.Helper()
	ctx := context.Background()
	db, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "conclusion.db"), false)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	agentRepo := repository.NewAgentRepo(db)
	convRepo := repository.NewConversationRepo(db)
	msgRepo := repository.NewMessageRepo(db)
	runRepo := repository.NewTaskRunRepo(db)
	toolRepo := repository.NewToolExecutionRepo(db)
	attRepo := repository.NewAttachmentRepo(db)
	qaRepo := repository.NewQARunRepo(db)
	cardRepo := repository.NewConclusionCardRepo(db)
	memRepo := repository.NewMemoryRepo(db)

	for _, a := range []*domain.Agent{
		{ID: "agent_a", Type: domain.AgentTypeHosted, Role: domain.AgentRoleSpecialist, Name: "专家A", Status: domain.AgentStatusActive},
		{ID: "agent_b", Type: domain.AgentTypeHosted, Role: domain.AgentRoleSpecialist, Name: "专家B", Status: domain.AgentStatusActive},
	} {
		if err := agentRepo.Create(ctx, a); err != nil {
			t.Fatalf("seed agent: %v", err)
		}
	}

	base := time.Now().Add(-10 * time.Minute).Truncate(time.Millisecond)
	conv1 := &domain.Conversation{ID: "conv_card_1", Type: domain.ConversationTypeGroup, Title: "登录性能评审", GroupMode: domain.GroupModeRoundRobin, CreatedAt: base, UpdatedAt: base}
	conv2 := &domain.Conversation{ID: "conv_card_2", Type: domain.ConversationTypeDirect, Title: "其他会话", CreatedAt: base, UpdatedAt: base}
	if err := convRepo.Create(ctx, conv1); err != nil {
		t.Fatalf("create conv1: %v", err)
	}
	if err := convRepo.Create(ctx, conv2); err != nil {
		t.Fatalf("create conv2: %v", err)
	}

	msgs := map[string]*domain.Message{}
	seedMsg := func(id, convID string, sender domain.SenderType, agentID *string, text string, at time.Time) *domain.Message {
		m := &domain.Message{
			ID:             id,
			ConversationID: convID,
			SenderType:     sender,
			SenderAgentID:  agentID,
			PartsJSON:      fmt.Sprintf(`[{"kind":"text","text":%q}]`, text),
			Status:         domain.MessageStatusCompleted,
			CreatedAt:      at,
		}
		if err := msgRepo.Create(ctx, m); err != nil {
			t.Fatalf("seed msg %s: %v", id, err)
		}
		msgs[id] = m
		return m
	}
	agentA := "agent_a"
	agentB := "agent_b"
	seedMsg("m1", conv1.ID, domain.SenderTypeUser, nil, "请分析登录模块性能问题，并给出改进建议。", base)
	seedMsg("m2", conv1.ID, domain.SenderTypeAgent, &agentA, "分析结论：登录耗时主要来自数据库慢查询，建议对登录日志表增加联合索引。\n假设：缓存失效策略可能导致重复查询，需要验证。", base.Add(time.Second))
	seedMsg("m3", conv1.ID, domain.SenderTypeAgent, &agentB, "我不同意该判断，登录耗时主要来自外部认证服务超时。\n建议：为认证服务增加熔断与重试上限。", base.Add(2*time.Second))
	seedMsg("m4", conv1.ID, domain.SenderTypeUser, nil, "请继续补充排查方案。", base.Add(3*time.Second))
	seedMsg("m_other", conv2.ID, domain.SenderTypeUser, nil, "这是其他会话的私密内容，不能跨会话引用。", base.Add(time.Second))

	// Tool executions in both conversations.
	tool1 := &domain.ToolExecution{
		ID: "tool_1", ConversationID: conv1.ID, MessageID: "m2", AgentID: "agent_a", TaskRunID: "run_1",
		ToolName: "shell", Summary: "执行慢查询日志分析", Output: "slow query log: login took 2.4s", Status: "completed",
		DurationMS: 1200, CreatedAt: base.Add(1500 * time.Millisecond),
	}
	toolOther := &domain.ToolExecution{
		ID: "tool_other", ConversationID: conv2.ID, MessageID: "m_other", AgentID: "agent_a",
		ToolName: "shell", Summary: "其他会话工具", Output: "other", Status: "completed", CreatedAt: base.Add(1500 * time.Millisecond),
	}
	for _, te := range []*domain.ToolExecution{tool1, toolOther} {
		if err := toolRepo.Create(ctx, te); err != nil {
			t.Fatalf("seed tool: %v", err)
		}
	}

	// Attachments: one bound in conv1, one bound in conv2, one unbound.
	m2ID := "m2"
	m1ID := "m1"
	_ = m2ID
	att1 := &domain.Attachment{ID: "att_1", MessageID: &m1ID, FileName: "登录性能报告.pdf", MimeType: "application/pdf", SizeBytes: 1024, StorageKey: "k1", CreatedAt: base}
	otherMsgID := "m_other"
	attOther := &domain.Attachment{ID: "att_other", MessageID: &otherMsgID, FileName: "secret.pdf", MimeType: "application/pdf", SizeBytes: 10, StorageKey: "k2", CreatedAt: base}
	attUnbound := &domain.Attachment{ID: "att_unbound", FileName: "free.pdf", MimeType: "application/pdf", SizeBytes: 10, StorageKey: "k3", CreatedAt: base}
	for _, a := range []*domain.Attachment{att1, attOther, attUnbound} {
		if err := attRepo.Create(ctx, a); err != nil {
			t.Fatalf("seed attachment: %v", err)
		}
	}

	// QA runs with findings in both conversations.
	qa1 := &domain.QARunRecord{
		ID: "qarun_1", ConversationID: conv1.ID, TargetURL: "https://example.test", Status: "completed", Summary: "QA 完成",
		Findings: []domain.QAFinding{{
			ID: "qa_f_1", AgentID: "agent_a", AgentName: "专家A", Title: "登录接口 P95 超标", Severity: "P0",
			Description: "压测发现登录接口 P95 超过 2 秒", Classification: "confirmed_defect", CreatedAt: base.Add(2500 * time.Millisecond),
		}},
		StartedAt: base.Add(2 * time.Second),
	}
	qaOther := &domain.QARunRecord{
		ID: "qarun_2", ConversationID: conv2.ID, TargetURL: "https://other.test", Status: "completed",
		Findings:  []domain.QAFinding{{ID: "qa_f_other", Title: "其他会话缺陷", Description: "other", Classification: "confirmed_defect", CreatedAt: base.Add(2500 * time.Millisecond)}},
		StartedAt: base.Add(2 * time.Second),
	}
	for _, q := range []*domain.QARunRecord{qa1, qaOther} {
		if err := qaRepo.Create(ctx, q); err != nil {
			t.Fatalf("seed qa run: %v", err)
		}
	}

	// Task run with token usage for metrics/replay.
	if err := runRepo.Create(ctx, &domain.TaskRun{
		ID: "run_1", MessageID: "m2", AgentID: "agent_a", Status: "completed",
		StartedAt: base.Add(1200 * time.Millisecond), UsageJSON: `{"total_tokens":321}`,
	}); err != nil {
		t.Fatalf("seed task run: %v", err)
	}

	memSvc := service.NewMemoryService(memRepo, convRepo, msgRepo, nil)
	pub := &captureCardPub{}
	svc := service.NewConclusionCardService(cardRepo, convRepo, msgRepo, runRepo, toolRepo, attRepo, qaRepo, nil, memSvc, nil, pub)
	replaySvc := service.NewConversationReplayService(convRepo, msgRepo, runRepo, toolRepo, qaRepo, cardRepo, nil)
	verifier := service.NewCitationVerifier(msgRepo, toolRepo, attRepo, qaRepo)
	return &conclusionTestEnv{
		ctx: ctx, convRepo: convRepo, msgRepo: msgRepo, runRepo: runRepo, toolRepo: toolRepo,
		attRepo: attRepo, qaRepo: qaRepo, cardRepo: cardRepo, memRepo: memRepo, memSvc: memSvc,
		svc: svc, replaySvc: replaySvc, verifier: verifier, pub: pub, base: base,
		conv1: conv1, conv2: conv2, msgs: msgs,
	}
}

func TestCitationVerifierGroundedAndForgedReferences(t *testing.T) {
	env := setupConclusionTestEnv(t)
	ctx := env.ctx

	m2Text := "分析结论：登录耗时主要来自数据库慢查询，建议对登录日志表增加联合索引。\n假设：缓存失效策略可能导致重复查询，需要验证。"
	quote := "登录耗时主要来自数据库慢查询"

	citations := []domain.CitationRef{
		{CiteID: "C1", SourceType: domain.CitationSourceMessage, MessageID: "m2", Quote: quote},
		{CiteID: "C2", SourceType: domain.CitationSourceMessage, MessageID: "m2", Quote: "分析结论： 登录耗时主要来自数据库慢查询"},
		{CiteID: "C3", SourceType: domain.CitationSourceMessage, MessageID: "m_other", Quote: "这是其他会话的私密内容"},
		{CiteID: "C4", SourceType: domain.CitationSourceMessage, MessageID: "msg_ghost", Quote: "不存在"},
		{CiteID: "C5", SourceType: domain.CitationSourceMessage, MessageID: "m2", Quote: "完全编造的引文"},
		{CiteID: "C6", SourceType: domain.CitationSourceToolExecution, ToolExecutionID: "tool_1", Quote: "slow query log"},
		{CiteID: "C7", SourceType: domain.CitationSourceToolExecution, ToolExecutionID: "tool_other"},
		{CiteID: "C8", SourceType: domain.CitationSourceAttachment, AttachmentID: "att_1"},
		{CiteID: "C9", SourceType: domain.CitationSourceAttachment, AttachmentID: "att_other"},
		{CiteID: "C10", SourceType: domain.CitationSourceAttachment, AttachmentID: "att_unbound"},
		{CiteID: "C11", SourceType: domain.CitationSourceQAFinding, QAFindingID: "qa_f_1"},
		{CiteID: "C12", SourceType: domain.CitationSourceQAFinding, QAFindingID: "qa_f_other"},
	}
	evidences := []domain.EvidenceEntry{
		{ID: "e1", Claim: "有依据", Strength: "observed", CitationIDs: []string{"C1"}},
		{ID: "e2", Claim: "伪造引用", Strength: "verified", CitationIDs: []string{"C3", "C4"}},
		{ID: "e3", Claim: "无引用", Strength: "verified"},
	}
	verified, evOut, res := env.verifier.Verify(ctx, env.conv1.ID, citations, evidences)
	byID := map[string]domain.CitationRef{}
	for _, c := range verified {
		byID[c.CiteID] = c
	}
	if c := byID["C1"]; !c.Verified || c.VerifyNote == "" {
		t.Fatalf("expected C1 verified, got %+v", c)
	} else {
		runes := []rune(m2Text)
		if c.CharStart < 0 || c.CharEnd > len(runes) || string(runes[c.CharStart:c.CharEnd]) != quote {
			t.Fatalf("expected exact rune offsets for quote, got %d-%d %q", c.CharStart, c.CharEnd, string(runes[c.CharStart:c.CharEnd]))
		}
	}
	if c := byID["C2"]; !c.Verified || !strings.Contains(c.VerifyNote, "规范化") {
		t.Fatalf("expected C2 normalized match verified, got %+v", c)
	}
	if c := byID["C3"]; c.Verified {
		t.Fatalf("expected cross-conversation message citation rejected, got %+v", c)
	}
	if byID["C4"].Verified || byID["C5"].Verified {
		t.Fatalf("expected nonexistent message and fabricated quote rejected: %+v %+v", byID["C4"], byID["C5"])
	}
	if !byID["C6"].Verified {
		t.Fatalf("expected valid tool execution verified, got %+v", byID["C6"])
	}
	if byID["C7"].Verified {
		t.Fatalf("expected cross-conversation tool execution rejected, got %+v", byID["C7"])
	}
	if !byID["C8"].Verified {
		t.Fatalf("expected bound attachment verified, got %+v", byID["C8"])
	}
	if byID["C9"].Verified {
		t.Fatalf("expected cross-conversation attachment rejected, got %+v", byID["C9"])
	}
	if byID["C10"].Verified {
		t.Fatalf("expected unbound attachment rejected, got %+v", byID["C10"])
	}
	if !byID["C11"].Verified {
		t.Fatalf("expected QA finding verified, got %+v", byID["C11"])
	}
	if byID["C12"].Verified {
		t.Fatalf("expected cross-conversation QA finding rejected, got %+v", byID["C12"])
	}
	if res.VerifiedCount != 5 || res.RejectedCount != 7 {
		t.Fatalf("unexpected verification counters: %+v", res)
	}
	if !evOut[0].VerifiedByServer || evOut[0].Strength != "observed" {
		t.Fatalf("expected evidence with verified citation retained, got %+v", evOut[0])
	}
	if evOut[1].VerifiedByServer || evOut[1].Strength != "inferred" {
		t.Fatalf("expected forged evidence downgraded to inferred, got %+v", evOut[1])
	}
	if evOut[2].VerifiedByServer || evOut[2].Strength != "inferred" {
		t.Fatalf("expected unreferenced evidence downgraded to inferred, got %+v", evOut[2])
	}
	if res.DowngradedEvidence != 2 {
		t.Fatalf("expected 2 downgraded evidences, got %d", res.DowngradedEvidence)
	}
}

func TestConclusionCardServiceDeterministicGenerationVerificationAndExport(t *testing.T) {
	env := setupConclusionTestEnv(t)
	ctx := env.ctx

	card, err := env.svc.Generate(ctx, env.conv1.ID, service.GenerateConclusionCardInput{Scope: "full_conversation"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if card.Status != domain.ConclusionCardStatusCompleted {
		t.Fatalf("expected completed status, got %q (%s)", card.Status, card.ErrorMessage)
	}
	if card.Version != 1 || card.WorkspaceID != "ws_personal" || card.CreatedBy != "usr_local_owner" {
		t.Fatalf("unexpected card metadata: version=%d ws=%s creator=%s", card.Version, card.WorkspaceID, card.CreatedBy)
	}
	if card.ModelUsed != "deterministic" {
		t.Fatalf("expected deterministic model used, got %q", card.ModelUsed)
	}
	if len(card.Conclusions) == 0 || len(card.Citations) == 0 || len(card.Evidences) == 0 {
		t.Fatalf("expected deterministic conclusions/citations/evidences, got %+v", card)
	}
	if len(card.ActionItems) == 0 {
		t.Fatalf("expected action items extracted from suggestion lines")
	}
	if len(card.Hypotheses) == 0 {
		t.Fatalf("expected hypothesis extracted from 假设 line")
	}
	for _, c := range card.Citations {
		if !c.Verified {
			t.Fatalf("expected deterministic citation verified, got %+v", c)
		}
	}
	for _, e := range card.Evidences {
		if !e.VerifiedByServer {
			t.Fatalf("expected deterministic evidence verified by server, got %+v", e)
		}
	}
	if card.Metrics.MessageCount != 4 || card.Metrics.ToolCallCount != 1 || card.Metrics.ParticipatingAgents != 2 || card.Metrics.TotalTokens != 321 {
		t.Fatalf("unexpected metrics: %+v", card.Metrics)
	}
	if len(env.pub.events) == 0 || env.pub.events[len(env.pub.events)-1].Event != "conclusion_card.ready" {
		t.Fatalf("expected ready event published, got %+v", env.pub.events)
	}

	// Second generation increments version and list is newest-first.
	card2, err := env.svc.Generate(ctx, env.conv1.ID, service.GenerateConclusionCardInput{Scope: "latest_round"})
	if err != nil {
		t.Fatalf("Generate latest_round: %v", err)
	}
	if card2.Version != 2 {
		t.Fatalf("expected version 2, got %d", card2.Version)
	}
	cards, err := env.svc.List(ctx, env.conv1.ID, 10)
	if err != nil || len(cards) != 2 {
		t.Fatalf("expected 2 cards, got %d err=%v", len(cards), err)
	}
	if cards[0].ID != card2.ID {
		t.Fatalf("expected newest card first, got %s vs %s", cards[0].ID, card2.ID)
	}

	// Read reload keeps hydrated fields.
	reloaded, err := env.svc.Get(ctx, card.ID)
	if err != nil || len(reloaded.Conclusions) == 0 || len(reloaded.Citations) == 0 {
		t.Fatalf("reloaded card lost hydrated fields: %+v err=%v", reloaded, err)
	}

	// Exports: markdown, JSON, HTML.
	md, ct, fn, err := env.svc.Export(ctx, card.ID, "markdown")
	if err != nil {
		t.Fatalf("export markdown: %v", err)
	}
	if !strings.Contains(ct, "text/markdown") || !strings.HasSuffix(fn, ".md") {
		t.Fatalf("unexpected markdown metadata: %s %s", ct, fn)
	}
	if !strings.Contains(string(md), "## 引用溯源表") || !strings.Contains(string(md), "- [ ]") {
		t.Fatalf("markdown export missing citation table or action checkbox: %s", string(md))
	}
	js, ct, fn, err := env.svc.Export(ctx, card.ID, "json")
	if err != nil || !strings.Contains(ct, "application/json") || !strings.HasSuffix(fn, ".json") {
		t.Fatalf("export json failed: %v %s %s", err, ct, fn)
	}
	var parsed domain.ConclusionCard
	if err := json.Unmarshal(js, &parsed); err != nil || parsed.ID != card.ID {
		t.Fatalf("json export invalid: %v id=%s", err, parsed.ID)
	}
	htmlDoc, ct, fn, err := env.svc.Export(ctx, card.ID, "html")
	if err != nil || !strings.Contains(ct, "text/html") || !strings.HasSuffix(fn, ".html") {
		t.Fatalf("export html failed: %v %s %s", err, ct, fn)
	}
	if !strings.Contains(string(htmlDoc), "<!DOCTYPE html>") || !strings.Contains(string(htmlDoc), "引用溯源表") {
		t.Fatalf("html export missing expected markup")
	}
	if _, _, _, err := env.svc.Export(ctx, card.ID, "pdf"); err == nil {
		t.Fatalf("expected unsupported format validation error")
	}

	// XSS hardening: html/template must escape malicious title content.
	malicious := `<script>alert("xss")</script>`
	patched, err := env.svc.Update(ctx, card.ID, service.UpdateConclusionCardInput{Title: &malicious})
	if err != nil {
		t.Fatalf("patch title: %v", err)
	}
	if patched.Title != malicious {
		t.Fatalf("expected title updated")
	}
	htmlDoc, _, _, err = env.svc.Export(ctx, card.ID, "html")
	if err != nil {
		t.Fatalf("export html after patch: %v", err)
	}
	if strings.Contains(string(htmlDoc), malicious) {
		t.Fatalf("expected malicious script HTML to be escaped")
	}
	if !strings.Contains(string(htmlDoc), "&lt;script&gt;") {
		t.Fatalf("expected escaped script text in html export")
	}
}

func TestConclusionCardServiceUsesLLMAndRepairsSchema(t *testing.T) {
	env := setupConclusionTestEnv(t)
	ctx := env.ctx

	calls := 0
	validJSON := `{
      "title": "LLM 结构化结论卡",
      "executive_summary": "LLM 摘要",
      "confidence_level": "high",
      "conclusions": [
        {"id":"con_1","statement":"慢查询是主因","rationale":"来自专家A","consensus_agents":["专家A"],"confidence":"high","citation_ids":["C1"]}
      ],
      "divergences": [],
      "evidences": [
        {"id":"ev_1","claim":"慢查询已确认","kind":"message","strength":"verified","citation_ids":["C1"]},
        {"id":"ev_2","claim":"跨会话伪造证据","kind":"message","strength":"verified","citation_ids":["C2"]}
      ],
      "hypotheses": [
        {"id":"hyp_1","hypothesis":"缓存失效导致重复查询","risk_if_false":"high","verification_method":"检查缓存命中率","status":"open","citation_ids":["C1"]}
      ],
      "action_items": [
        {"id":"act_1","title":"增加联合索引","description":"对登录日志表加索引","priority":"P0","status":"todo","citation_ids":["C1"]}
      ],
      "citations": [
        {"cite_id":"C1","source_type":"message","message_id":"m2","quote":"登录耗时主要来自数据库慢查询"},
        {"cite_id":"C2","source_type":"message","message_id":"m_other","quote":"这是其他会话的私密内容"}
      ]
    }`
	env.svc.SetLLMCompletionFunc(func(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
		calls++
		if calls == 1 {
			return "这里不是合法 JSON", nil
		}
		// Second call is the schema repair retry; ensure it carries the parse error hint.
		if !strings.Contains(userPrompt, "无法通过 JSON 解析") {
			t.Errorf("expected repair prompt to carry schema error context")
		}
		return validJSON, nil
	})

	card, err := env.svc.Generate(ctx, env.conv1.ID, service.GenerateConclusionCardInput{Scope: "full_conversation"})
	if err != nil {
		t.Fatalf("Generate with LLM: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected 1 initial + 1 repair retry call, got %d", calls)
	}
	if card.Title != "LLM 结构化结论卡" || card.ExecutiveSummary != "LLM 摘要" {
		t.Fatalf("expected LLM title/summary, got %q / %q", card.Title, card.ExecutiveSummary)
	}
	cites := map[string]domain.CitationRef{}
	for _, c := range card.Citations {
		cites[c.CiteID] = c
	}
	if !cites["C1"].Verified || cites["C2"].Verified {
		t.Fatalf("expected C1 verified and forged cross-conversation C2 rejected: %+v", cites)
	}
	evs := map[string]domain.EvidenceEntry{}
	for _, e := range card.Evidences {
		evs[e.ID] = e
	}
	if !evs["ev_1"].VerifiedByServer {
		t.Fatalf("expected ev_1 verified by server, got %+v", evs["ev_1"])
	}
	if evs["ev_2"].VerifiedByServer || evs["ev_2"].Strength != "inferred" {
		t.Fatalf("expected forged ev_2 downgraded, got %+v", evs["ev_2"])
	}
	if card.ConfidenceLevel != "medium" && card.ConfidenceLevel != "low" && card.ConfidenceLevel != "high" {
		t.Fatalf("unexpected confidence: %s", card.ConfidenceLevel)
	}
	// Resolution must not report LLM-forged cross-conversation content as verified.
	if card.ConfidenceLevel == "high" && cites["C2"].Verified {
		t.Fatalf("unexpected verified forged citation")
	}
}

func TestConclusionCardServicePatchPromoteAndReplay(t *testing.T) {
	env := setupConclusionTestEnv(t)
	ctx := env.ctx

	card, err := env.svc.Generate(ctx, env.conv1.ID, service.GenerateConclusionCardInput{Scope: "full_conversation"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(card.ActionItems) == 0 {
		t.Fatalf("expected action items")
	}

	newTitle := "人工修订标题"
	items := card.ActionItems
	items[0].Status = "done"
	hyp := card.Hypotheses
	if len(hyp) > 0 {
		hyp[0].Status = "verified"
	}
	updated, err := env.svc.Update(ctx, card.ID, service.UpdateConclusionCardInput{
		Title:       &newTitle,
		ActionItems: &items,
		Hypotheses:  &hyp,
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.Title != newTitle || updated.ActionItems[0].Status != "done" {
		t.Fatalf("patch not applied: %+v", updated)
	}
	if len(hyp) > 0 && updated.Hypotheses[0].Status != "verified" {
		t.Fatalf("hypothesis status not updated: %+v", updated.Hypotheses[0])
	}
	reloaded, err := env.svc.Get(ctx, card.ID)
	if err != nil || reloaded.ActionItems[0].Status != "done" || reloaded.Title != newTitle {
		t.Fatalf("patch not persisted: %+v err=%v", reloaded, err)
	}

	// Promote selected conclusion + action item into long-term memory.
	conID := reloaded.Conclusions[0].ID
	actID := reloaded.ActionItems[0].ID
	mems, err := env.svc.PromoteMemories(ctx, card.ID, service.PromoteMemoriesInput{
		ConclusionIDs: []string{conID},
		ActionItemIDs: []string{actID},
	})
	if err != nil {
		t.Fatalf("PromoteMemories: %v", err)
	}
	if len(mems) != 2 {
		t.Fatalf("expected 2 promoted memories, got %d", len(mems))
	}
	for _, m := range mems {
		if m.Category != domain.MemoryCategoryDecision || m.Scope != domain.MemoryScopeGroup {
			t.Fatalf("unexpected memory scope/category: %+v", m)
		}
		if m.ConversationID == nil || *m.ConversationID != env.conv1.ID {
			t.Fatalf("memory not linked to conversation: %+v", m)
		}
	}
	if !strings.HasPrefix(mems[0].Content, "【结论】") || !strings.HasPrefix(mems[1].Content, "【行动项】") {
		t.Fatalf("unexpected promoted memory content: %q / %q", mems[0].Content, mems[1].Content)
	}
	if _, err := env.svc.PromoteMemories(ctx, card.ID, service.PromoteMemoriesInput{ConclusionIDs: []string{"missing"}}); err == nil {
		t.Fatalf("expected validation error for unmatched promote selection")
	}

	// Replay timeline aggregation.
	timeline, err := env.replaySvc.BuildTimeline(ctx, env.conv1.ID, "", "", "")
	if err != nil {
		t.Fatalf("BuildTimeline: %v", err)
	}
	if len(timeline.Steps) == 0 {
		t.Fatalf("expected replay steps")
	}
	types := map[string]bool{}
	var prevTS int64 = -1
	for i, step := range timeline.Steps {
		if step.StepIndex != i {
			t.Fatalf("expected sequential step_index, got %d at %d", step.StepIndex, i)
		}
		if step.TimestampMS < prevTS {
			t.Fatalf("replay steps not sorted by timestamp at %d", i)
		}
		prevTS = step.TimestampMS
		types[step.EventType] = true
	}
	for _, want := range []string{"user_prompt", "agent_turn_complete", "tool_call", "qa_finding", "conclusion_card", "agent_turn_start"} {
		if !types[want] {
			t.Fatalf("replay timeline missing event type %q; got %+v", want, types)
		}
	}
	if timeline.TotalDurationMS < 0 || timeline.Steps[len(timeline.Steps)-1].OffsetMS != timeline.TotalDurationMS {
		t.Fatalf("unexpected total duration/offset: %+v total=%d", timeline.Steps[len(timeline.Steps)-1], timeline.TotalDurationMS)
	}

	// Replay scoped by card restricts to card range and includes that card node.
	scoped, err := env.replaySvc.BuildTimeline(ctx, env.conv1.ID, card.ID, "", "")
	if err != nil {
		t.Fatalf("BuildTimeline scoped: %v", err)
	}
	foundCard := false
	for _, step := range scoped.Steps {
		if step.EventType == "conclusion_card" {
			foundCard = true
			if step.Metadata == nil || step.Metadata["card_id"] != card.ID {
				t.Fatalf("expected card metadata on conclusion_card step, got %+v", step)
			}
		}
	}
	if !foundCard {
		t.Fatalf("scoped replay missing conclusion_card event")
	}
	if _, err := env.replaySvc.BuildTimeline(ctx, env.conv1.ID, "cc_missing", "", ""); err == nil {
		t.Fatalf("expected not found for missing card")
	}
	if _, err := env.replaySvc.BuildTimeline(ctx, env.conv2.ID, card.ID, "", ""); err == nil {
		t.Fatalf("expected validation error for cross-conversation card")
	}

	// Delete.
	if err := env.svc.Delete(ctx, card.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := env.svc.Get(ctx, card.ID); err == nil {
		t.Fatalf("expected error after delete")
	}
}

func TestConclusionCardEmptyScopeAndValidation(t *testing.T) {
	env := setupConclusionTestEnv(t)
	ctx := env.ctx

	if _, err := env.svc.Generate(ctx, "conv_missing", service.GenerateConclusionCardInput{Scope: "latest_round"}); err == nil {
		t.Fatalf("expected not found for missing conversation")
	}
	if _, err := env.svc.Generate(ctx, env.conv1.ID, service.GenerateConclusionCardInput{Scope: "bogus"}); err == nil {
		t.Fatalf("expected validation error for invalid scope")
	}
	if _, err := env.svc.Generate(ctx, env.conv1.ID, service.GenerateConclusionCardInput{Scope: "message_range", FromMsgID: "m_missing"}); err == nil {
		t.Fatalf("expected validation error for missing from_msg_id")
	}
	// Empty conversation has no messages in scope.
	empty := &domain.Conversation{ID: "conv_empty", Type: domain.ConversationTypeGroup, Title: "空会话"}
	if err := env.convRepo.Create(ctx, empty); err != nil {
		t.Fatalf("create empty conv: %v", err)
	}
	if _, err := env.svc.Generate(ctx, empty.ID, service.GenerateConclusionCardInput{Scope: "full_conversation"}); err == nil {
		t.Fatalf("expected validation error when no messages in scope")
	}
}
