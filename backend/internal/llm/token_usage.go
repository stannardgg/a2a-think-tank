package llm

import (
	"math"
	"strings"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/cloudwego/eino/schema"
)

// NormalizeTokenUsage normalizes provider-reported token counts into consistent input/output/total fields.
func NormalizeTokenUsage(input, output, total int64, estimated bool) domain.TokenUsage {
	if input < 0 {
		input = 0
	}
	if output < 0 {
		output = 0
	}
	if total < 0 {
		total = 0
	}
	if output == 0 && total > input {
		output = total - input
	}
	if total < input+output {
		total = input + output
	}
	return domain.TokenUsage{
		InputTokens:  input,
		OutputTokens: output,
		TotalTokens:  total,
		Estimated:    estimated,
	}
}

// TokenUsageFromEino converts an Eino schema.TokenUsage into domain.TokenUsage.
func TokenUsageFromEino(u *schema.TokenUsage) *domain.TokenUsage {
	if u == nil {
		return nil
	}
	in := int64(u.PromptTokens)
	out := int64(u.CompletionTokens)
	tot := int64(u.TotalTokens)
	if in == 0 && out == 0 && tot == 0 {
		return nil
	}
	norm := NormalizeTokenUsage(in, out, tot, false)
	return &norm
}

func isCJKRune(r rune) bool {
	return (r >= 0x4E00 && r <= 0x9FFF) ||
		(r >= 0x3400 && r <= 0x4DBF) ||
		(r >= 0x3000 && r <= 0x303F) ||
		(r >= 0xFF00 && r <= 0xFFEF)
}

// EstimateTextTokens estimates token count for mixed CJK/ASCII text when an upstream provider omits usage metadata.
func EstimateTextTokens(text string) int64 {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return 0
	}
	var cjk, other float64
	for _, r := range trimmed {
		if isCJKRune(r) {
			cjk++
		} else {
			other++
		}
	}
	est := int64(math.Ceil(cjk*0.65 + other*0.25))
	if est < 1 {
		est = 1
	}
	return est
}

// TokenEstimator incrementally accumulates token estimates across streamed deltas in O(total
// length) instead of re-scanning the whole accumulated text on every update (O(N^2)).
type TokenEstimator struct {
	cjk   float64
	other float64
	seen  bool
}

// Add accumulates one streamed delta. Non-empty text marks the estimator as having content.
func (e *TokenEstimator) Add(delta string) {
	if delta == "" {
		return
	}
	for _, r := range delta {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			// Whitespace still counts toward the "other" bucket, mirroring EstimateTextTokens
			// which only trims leading/trailing whitespace.
			if !e.seen {
				continue
			}
			e.other++
			continue
		}
		e.seen = true
		if isCJKRune(r) {
			e.cjk++
		} else {
			e.other++
		}
	}
}

// Estimate returns the same rounded estimate as EstimateTextTokens over the accumulated text.
func (e *TokenEstimator) Estimate() int64 {
	if !e.seen {
		return 0
	}
	est := int64(math.Ceil(e.cjk*0.65 + e.other*0.25))
	if est < 1 {
		est = 1
	}
	return est
}

// EstimateMessagesInputTokens estimates prompt input tokens for domain LLM messages.
func EstimateMessagesInputTokens(systemPrompt string, messages []domain.LLMMessage) int64 {
	var total int64
	if strings.TrimSpace(systemPrompt) != "" {
		total += 4 + EstimateTextTokens(systemPrompt)
	}
	for _, m := range messages {
		total += 4
		for _, p := range m.Parts {
			if p.Text != "" {
				total += EstimateTextTokens(p.Text)
			}
			if p.Kind == "file" && p.File != nil {
				mimeLower := strings.ToLower(p.File.MimeType)
				if strings.HasPrefix(mimeLower, "image/") {
					total += 256
				} else {
					total += EstimateTextTokens(formatFilePartAsText(p.File))
				}
			}
		}
	}
	return total
}

// EstimateEinoMessagesInputTokens estimates prompt input tokens for Eino schema messages (including tool messages/calls).
func EstimateEinoMessagesInputTokens(messages []*schema.Message) int64 {
	var total int64
	for _, m := range messages {
		if m == nil {
			continue
		}
		total += 4
		if m.Content != "" {
			total += EstimateTextTokens(m.Content)
		}
		for _, p := range m.UserInputMultiContent {
			switch p.Type {
			case schema.ChatMessagePartTypeText:
				total += EstimateTextTokens(p.Text)
			case schema.ChatMessagePartTypeImageURL:
				total += 256
			case schema.ChatMessagePartTypeAudioURL:
				total += 128
			}
		}
		for _, tc := range m.ToolCalls {
			total += 8 + EstimateTextTokens(tc.Function.Name) + EstimateTextTokens(tc.Function.Arguments)
		}
	}
	return total
}

// EstimateOutputTokensFromMessage estimates output tokens for an assistant Eino message (text + tool calls + reasoning).
func EstimateOutputTokensFromMessage(msg *schema.Message, fallbackText string) int64 {
	var total int64
	if msg != nil {
		if msg.Content != "" {
			total += EstimateTextTokens(msg.Content)
		} else if fallbackText != "" {
			total += EstimateTextTokens(fallbackText)
		}
		if msg.ReasoningContent != "" {
			total += EstimateTextTokens(msg.ReasoningContent)
		}
		for _, tc := range msg.ToolCalls {
			total += 8 + EstimateTextTokens(tc.Function.Name) + EstimateTextTokens(tc.Function.Arguments)
		}
		return total
	}
	return EstimateTextTokens(fallbackText)
}
