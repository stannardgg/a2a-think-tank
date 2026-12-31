package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/repository"
)

// CitationVerifier deterministically validates conclusion card citations against persisted
// conversation data. Hallucinated or cross-conversation references are always marked verified=false.
type CitationVerifier struct {
	msgRepo  domain.MessageRepository
	toolRepo domain.ToolExecutionRepository
	attRepo  domain.AttachmentRepository
	qaRepo   domain.QARunRepository
}

func NewCitationVerifier(
	msgRepo domain.MessageRepository,
	toolRepo domain.ToolExecutionRepository,
	attRepo domain.AttachmentRepository,
	qaRepo domain.QARunRepository,
) *CitationVerifier {
	return &CitationVerifier{msgRepo: msgRepo, toolRepo: toolRepo, attRepo: attRepo, qaRepo: qaRepo}
}

// CitationVerificationResult summarizes one verification pass.
type CitationVerificationResult struct {
	Total              int `json:"total"`
	VerifiedCount      int `json:"verified_count"`
	RejectedCount      int `json:"rejected_count"`
	DowngradedEvidence int `json:"downgraded_evidence"`
}

// VerifyCitations checks each citation belongs to conversationID and locates quoted text offsets.
func (v *CitationVerifier) VerifyCitations(ctx context.Context, conversationID string, citations []domain.CitationRef) ([]domain.CitationRef, CitationVerificationResult) {
	out := make([]domain.CitationRef, len(citations))
	copy(out, citations)
	res := CitationVerificationResult{Total: len(out)}
	for i := range out {
		c := &out[i]
		if strings.TrimSpace(c.CiteID) == "" {
			c.CiteID = fmt.Sprintf("C%d", i+1)
		}
		c.Verified = false
		c.VerifyNote = ""
		switch strings.TrimSpace(c.SourceType) {
		case domain.CitationSourceMessage:
			v.verifyMessage(ctx, conversationID, c)
		case domain.CitationSourceToolExecution:
			v.verifyToolExecution(ctx, conversationID, c)
		case domain.CitationSourceAttachment:
			v.verifyAttachment(ctx, conversationID, c)
		case domain.CitationSourceQAFinding:
			v.verifyQAFinding(ctx, conversationID, c)
		default:
			if strings.TrimSpace(c.MessageID) != "" {
				c.SourceType = domain.CitationSourceMessage
				v.verifyMessage(ctx, conversationID, c)
			} else if strings.TrimSpace(c.ToolExecutionID) != "" {
				c.SourceType = domain.CitationSourceToolExecution
				v.verifyToolExecution(ctx, conversationID, c)
			} else if strings.TrimSpace(c.AttachmentID) != "" {
				c.SourceType = domain.CitationSourceAttachment
				v.verifyAttachment(ctx, conversationID, c)
			} else if strings.TrimSpace(c.QAFindingID) != "" {
				c.SourceType = domain.CitationSourceQAFinding
				v.verifyQAFinding(ctx, conversationID, c)
			} else {
				c.VerifyNote = "引用缺少来源标识"
			}
		}
		if c.Verified {
			res.VerifiedCount++
		} else {
			res.RejectedCount++
		}
	}
	return out, res
}

func (v *CitationVerifier) verifyMessage(ctx context.Context, conversationID string, c *domain.CitationRef) {
	if strings.TrimSpace(c.MessageID) == "" {
		c.VerifyNote = "缺少 message_id"
		return
	}
	if v.msgRepo == nil {
		c.VerifyNote = "消息仓储不可用"
		return
	}
	msg, err := v.msgRepo.GetByID(ctx, strings.TrimSpace(c.MessageID))
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			c.VerifyNote = "消息不存在"
		} else {
			c.VerifyNote = "消息查询失败"
		}
		return
	}
	if msg.ConversationID != conversationID {
		c.VerifyNote = "消息不属于当前会话"
		return
	}
	if msg.SenderAgentID != nil && strings.TrimSpace(c.AgentID) == "" {
		c.AgentID = *msg.SenderAgentID
	}
	text := conclusionMessageText(msg.PartsJSON)
	quote := strings.TrimSpace(c.Quote)
	if quote == "" {
		c.CharStart = 0
		c.CharEnd = 0
		c.Verified = true
		c.VerifyNote = "已核验消息归属（未提供引文）"
		return
	}
	start, end, ok, normalized := findQuoteRange(text, quote)
	if !ok {
		c.VerifyNote = "引文未在消息原文中找到"
		return
	}
	c.CharStart = start
	c.CharEnd = end
	c.Verified = true
	if normalized {
		c.VerifyNote = "已通过规范化匹配定位引文"
	} else {
		c.VerifyNote = "精确匹配定位引文"
	}
}

func (v *CitationVerifier) verifyToolExecution(ctx context.Context, conversationID string, c *domain.CitationRef) {
	id := strings.TrimSpace(c.ToolExecutionID)
	if id == "" {
		c.VerifyNote = "缺少 tool_execution_id"
		return
	}
	if v.toolRepo == nil {
		c.VerifyNote = "工具执行仓储不可用"
		return
	}
	exec, err := v.toolRepo.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			c.VerifyNote = "工具执行记录不存在"
		} else {
			c.VerifyNote = "工具执行记录查询失败"
		}
		return
	}
	if exec.ConversationID != conversationID {
		c.VerifyNote = "工具执行记录不属于当前会话"
		return
	}
	c.Verified = true
	c.VerifyNote = "已核验工具执行记录归属"
	if strings.TrimSpace(c.MessageID) == "" {
		c.MessageID = exec.MessageID
	}
	if strings.TrimSpace(c.AgentID) == "" {
		c.AgentID = exec.AgentID
	}
}

func (v *CitationVerifier) verifyAttachment(ctx context.Context, conversationID string, c *domain.CitationRef) {
	id := strings.TrimSpace(c.AttachmentID)
	if id == "" {
		c.VerifyNote = "缺少 attachment_id"
		return
	}
	if v.attRepo == nil || v.msgRepo == nil {
		c.VerifyNote = "附件仓储不可用"
		return
	}
	att, err := v.attRepo.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			c.VerifyNote = "附件不存在"
		} else {
			c.VerifyNote = "附件查询失败"
		}
		return
	}
	if att.MessageID == nil || strings.TrimSpace(*att.MessageID) == "" {
		c.VerifyNote = "附件未绑定到当前会话消息"
		return
	}
	msg, err := v.msgRepo.GetByID(ctx, *att.MessageID)
	if err != nil || msg.ConversationID != conversationID {
		c.VerifyNote = "附件所属消息不属于当前会话"
		return
	}
	c.MessageID = *att.MessageID
	c.Verified = true
	c.VerifyNote = "已核验附件归属"
}

func (v *CitationVerifier) verifyQAFinding(ctx context.Context, conversationID string, c *domain.CitationRef) {
	id := strings.TrimSpace(c.QAFindingID)
	if id == "" {
		c.VerifyNote = "缺少 qa_finding_id"
		return
	}
	if v.qaRepo == nil {
		c.VerifyNote = "QA 仓储不可用"
		return
	}
	runs, err := v.qaRepo.List(ctx, conversationID, 200)
	if err != nil {
		c.VerifyNote = "QA 记录查询失败"
		return
	}
	for _, run := range runs {
		if run.ConversationID != conversationID {
			continue
		}
		for _, f := range run.Findings {
			if f.ID == id {
				c.Verified = true
				c.VerifyNote = "已核验 QA 发现项归属"
				if strings.TrimSpace(c.AgentID) == "" {
					c.AgentID = f.AgentID
				}
				if strings.TrimSpace(c.AgentName) == "" {
					c.AgentName = f.AgentName
				}
				return
			}
		}
	}
	c.VerifyNote = "QA 发现项不存在或不属于当前会话"
}

// VerifyEvidences checks evidence entries against verified citations; any entry without a
// verified citation is downgraded to strength="inferred" and verified_by_server=false.
func VerifyEvidences(evidences []domain.EvidenceEntry, citations []domain.CitationRef) ([]domain.EvidenceEntry, int) {
	verified := make(map[string]bool, len(citations))
	for _, c := range citations {
		if c.Verified {
			verified[c.CiteID] = true
		}
	}
	out := make([]domain.EvidenceEntry, len(evidences))
	copy(out, evidences)
	downgraded := 0
	for i := range out {
		e := &out[i]
		hasVerified := false
		for _, cid := range e.CitationIDs {
			if verified[strings.TrimSpace(cid)] {
				hasVerified = true
				break
			}
		}
		if !hasVerified {
			e.VerifiedByServer = false
			if e.Strength != "inferred" {
				e.Strength = "inferred"
			}
			downgraded++
			continue
		}
		e.VerifiedByServer = true
		if strings.TrimSpace(e.Strength) == "" {
			e.Strength = "observed"
		}
	}
	return out, downgraded
}

// Verify runs citation verification followed by evidence downgrade enforcement.
func (v *CitationVerifier) Verify(ctx context.Context, conversationID string, citations []domain.CitationRef, evidences []domain.EvidenceEntry) ([]domain.CitationRef, []domain.EvidenceEntry, CitationVerificationResult) {
	verifiedCitations, res := v.VerifyCitations(ctx, conversationID, citations)
	verifiedEvidences, downgraded := VerifyEvidences(evidences, verifiedCitations)
	res.DowngradedEvidence = downgraded
	return verifiedCitations, verifiedEvidences, res
}

func conclusionMessageText(partsJSON string) string {
	if strings.TrimSpace(partsJSON) == "" {
		return ""
	}
	var parts []domain.Part
	if err := json.Unmarshal([]byte(partsJSON), &parts); err != nil {
		return ""
	}
	var b strings.Builder
	for _, p := range parts {
		if p.Kind != "text" {
			continue
		}
		t := strings.TrimSpace(p.Text)
		if t == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(t)
	}
	return b.String()
}

// findQuoteRange locates quote inside text and returns rune offsets [start, end).
// It first tries an exact match, then a whitespace/case-normalized match.
func findQuoteRange(text, quote string) (start, end int, ok bool, normalized bool) {
	q := strings.TrimSpace(quote)
	if q == "" {
		return 0, 0, false, false
	}
	if idx := strings.Index(text, q); idx >= 0 {
		s := utf8.RuneCountInString(text[:idx])
		return s, s + utf8.RuneCountInString(q), true, false
	}
	textRunes := []rune(text)
	var normText []rune
	var mapIdx []int
	for i, r := range textRunes {
		if unicode.IsSpace(r) {
			continue
		}
		normText = append(normText, unicode.ToLower(r))
		mapIdx = append(mapIdx, i)
	}
	var normQuote []rune
	for _, r := range []rune(q) {
		if unicode.IsSpace(r) {
			continue
		}
		normQuote = append(normQuote, unicode.ToLower(r))
	}
	if len(normQuote) == 0 || len(normQuote) > len(normText) {
		return 0, 0, false, false
	}
	for i := 0; i+len(normQuote) <= len(normText); i++ {
		match := true
		for j := range normQuote {
			if normText[i+j] != normQuote[j] {
				match = false
				break
			}
		}
		if match {
			s := mapIdx[i]
			e := mapIdx[i+len(normQuote)-1] + 1
			return s, e, true, true
		}
	}
	return 0, 0, false, false
}
