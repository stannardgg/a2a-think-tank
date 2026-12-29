package llm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/cloudwego/eino/schema"
	"strings"
)

type geminiGenerateRequest struct {
	SystemInstruction *geminiContent  `json:"systemInstruction,omitempty"`
	Contents          []geminiContent `json:"contents"`
	Tools             []geminiTool    `json:"tools,omitempty"`
}

type geminiTool struct {
	FunctionDeclarations []geminiFunctionDeclaration `json:"functionDeclarations,omitempty"`
}

type geminiFunctionDeclaration struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiPart struct {
	Text             string                  `json:"text,omitempty"`
	InlineData       *geminiInlineData       `json:"inlineData,omitempty"`
	FunctionCall     *geminiFunctionCall     `json:"functionCall,omitempty"`
	FunctionResponse *geminiFunctionResponse `json:"functionResponse,omitempty"`
	Thought          bool                    `json:"thought,omitempty"`
	ThoughtSignature string                  `json:"thoughtSignature,omitempty"`
}

type geminiInlineData struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

type geminiFunctionCall struct {
	ID   string         `json:"id,omitempty"`
	Name string         `json:"name"`
	Args map[string]any `json:"args,omitempty"`
}

type geminiFunctionResponse struct {
	ID       string         `json:"id,omitempty"`
	Name     string         `json:"name"`
	Response map[string]any `json:"response"`
}

type geminiAPIError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Status  string `json:"status"`
}

type geminiUsageMetadata struct {
	PromptTokenCount     int64 `json:"promptTokenCount"`
	CandidatesTokenCount int64 `json:"candidatesTokenCount"`
	ThoughtsTokenCount   int64 `json:"thoughtsTokenCount"`
	TotalTokenCount      int64 `json:"totalTokenCount"`
}

type geminiGenerateResponse struct {
	Candidates []struct {
		Content struct {
			Parts []geminiPart `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason,omitempty"`
	} `json:"candidates"`
	PromptFeedback *struct {
		BlockReason string `json:"blockReason,omitempty"`
	} `json:"promptFeedback,omitempty"`
	UsageMetadata *geminiUsageMetadata `json:"usageMetadata,omitempty"`
	Error         *geminiAPIError      `json:"error,omitempty"`
}

func buildGeminiRequest(systemPrompt string, messages []domain.LLMMessage) (*geminiGenerateRequest, error) {
	var sysSegments []string
	if s := strings.TrimSpace(systemPrompt); s != "" {
		sysSegments = append(sysSegments, s)
	}

	contents := make([]geminiContent, 0, len(messages))
	for _, m := range messages {
		if m.Role == "system" {
			if txt := strings.TrimSpace(extractText(m.Parts)); txt != "" {
				sysSegments = append(sysSegments, txt)
			}
			continue
		}

		role := "user"
		if m.Role == "assistant" || m.Role == "agent" {
			role = "model"
		}

		parts := buildGeminiParts(m.Parts)
		if len(parts) == 0 {
			continue
		}

		// Merge consecutive same-role turns so Gemini never rejects non-alternating history.
		if len(contents) > 0 && contents[len(contents)-1].Role == role {
			contents[len(contents)-1].Parts = append(contents[len(contents)-1].Parts, parts...)
		} else {
			contents = append(contents, geminiContent{
				Role:  role,
				Parts: parts,
			})
		}
	}

	if len(contents) == 0 {
		return nil, errors.New("no valid messages for gemini request")
	}

	req := &geminiGenerateRequest{
		Contents: contents,
	}
	if len(sysSegments) > 0 {
		req.SystemInstruction = &geminiContent{
			Parts: []geminiPart{{Text: strings.Join(sysSegments, "\n\n")}},
		}
	}
	return req, nil
}

func buildGeminiParts(parts []domain.Part) []geminiPart {
	out := make([]geminiPart, 0, len(parts))
	for _, p := range parts {
		if p.Kind == "file" && p.File != nil {
			if p.File.Bytes != "" && isGeminiNativeInlineMime(p.File.MimeType) {
				out = append(out, geminiPart{
					InlineData: &geminiInlineData{
						MimeType: p.File.MimeType,
						Data:     p.File.Bytes,
					},
				})
				continue
			}
			if txt := formatFilePartAsText(p.File); txt != "" {
				out = append(out, geminiPart{Text: txt})
			}
		} else if p.Text != "" {
			out = append(out, geminiPart{Text: p.Text})
		}
	}
	return out
}

func extractGeminiTokenUsage(resp *geminiGenerateResponse) *domain.TokenUsage {
	if resp == nil || resp.UsageMetadata == nil {
		return nil
	}
	u := resp.UsageMetadata
	if u.PromptTokenCount == 0 && u.CandidatesTokenCount == 0 && u.ThoughtsTokenCount == 0 && u.TotalTokenCount == 0 {
		return nil
	}
	output := u.CandidatesTokenCount + u.ThoughtsTokenCount
	norm := NormalizeTokenUsage(u.PromptTokenCount, output, u.TotalTokenCount, false)
	return &norm
}

func extractGeminiResponseMessage(resp *geminiGenerateResponse) (*schema.Message, error) {
	return extractGeminiResponseMessageWithIndexBase(resp, 0)
}

// extractGeminiResponseMessageWithIndexBase converts a Gemini response/chunk into an Eino
// message. indexBase offsets ToolCall.Index so streamed chunks accumulate monotonically within
// a single stream instead of restarting at zero for every chunk.
func extractGeminiResponseMessageWithIndexBase(resp *geminiGenerateResponse, indexBase int) (*schema.Message, error) {
	if resp == nil {
		return nil, nil
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("gemini api error (%d %s): %s", resp.Error.Code, resp.Error.Status, resp.Error.Message)
	}
	usage := extractGeminiTokenUsage(resp)
	if len(resp.Candidates) == 0 {
		if resp.PromptFeedback != nil && resp.PromptFeedback.BlockReason != "" {
			return nil, fmt.Errorf("gemini blocked response: %s", resp.PromptFeedback.BlockReason)
		}
		if usage != nil {
			return &schema.Message{
				Role: schema.Assistant,
				ResponseMeta: &schema.ResponseMeta{
					Usage: &schema.TokenUsage{
						PromptTokens:     int(usage.InputTokens),
						CompletionTokens: int(usage.OutputTokens),
						TotalTokens:      int(usage.TotalTokens),
					},
				},
			}, nil
		}
		return nil, nil
	}

	var textBuf strings.Builder
	var toolCalls []schema.ToolCall
	var thoughtSigs map[string]string

	for _, part := range resp.Candidates[0].Content.Parts {
		if part.FunctionCall != nil {
			callID := strings.TrimSpace(part.FunctionCall.ID)
			if callID == "" {
				callID = domain.NewID("call_")
			}
			argsBytes, err := json.Marshal(part.FunctionCall.Args)
			if err != nil || len(argsBytes) == 0 || string(argsBytes) == "null" {
				argsBytes = []byte("{}")
			}
			idx := indexBase + len(toolCalls)
			toolCalls = append(toolCalls, schema.ToolCall{
				Index: &idx,
				ID:    callID,
				Type:  "function",
				Function: schema.FunctionCall{
					Name:      part.FunctionCall.Name,
					Arguments: string(argsBytes),
				},
			})
			if part.ThoughtSignature != "" {
				if thoughtSigs == nil {
					thoughtSigs = make(map[string]string)
				}
				thoughtSigs[callID] = part.ThoughtSignature
			}
			continue
		}
		if part.Thought || part.Text == "" {
			continue
		}
		textBuf.WriteString(part.Text)
	}

	if textBuf.Len() == 0 && len(toolCalls) == 0 && usage == nil {
		return nil, nil
	}

	msg := &schema.Message{
		Role:      schema.Assistant,
		Content:   textBuf.String(),
		ToolCalls: toolCalls,
	}
	if usage != nil {
		msg.ResponseMeta = &schema.ResponseMeta{
			Usage: &schema.TokenUsage{
				PromptTokens:     int(usage.InputTokens),
				CompletionTokens: int(usage.OutputTokens),
				TotalTokens:      int(usage.TotalTokens),
			},
		}
	}
	if len(thoughtSigs) > 0 {
		msg.Extra = map[string]any{
			geminiThoughtSigExtraKey: thoughtSigs,
		}
	}
	return msg, nil
}

func extractGeminiResponseText(resp *geminiGenerateResponse) (string, error) {
	msg, err := extractGeminiResponseMessage(resp)
	if err != nil || msg == nil {
		return "", err
	}
	return msg.Content, nil
}

func formatGeminiHTTPError(statusCode int, body []byte) error {
	trimmed := bytes.TrimSpace(body)
	var single struct {
		Error *geminiAPIError `json:"error"`
	}
	if err := json.Unmarshal(trimmed, &single); err == nil && single.Error != nil && single.Error.Message != "" {
		return fmt.Errorf("gemini api error (HTTP %d): %s", statusCode, single.Error.Message)
	}
	var arr []struct {
		Error *geminiAPIError `json:"error"`
	}
	if err := json.Unmarshal(trimmed, &arr); err == nil && len(arr) > 0 && arr[0].Error != nil && arr[0].Error.Message != "" {
		return fmt.Errorf("gemini api error (HTTP %d): %s", statusCode, arr[0].Error.Message)
	}
	if len(trimmed) > 300 {
		trimmed = []byte(truncateUTF8Runes(string(trimmed), 300))
	}
	if len(trimmed) == 0 {
		return fmt.Errorf("gemini api error (HTTP %d)", statusCode)
	}
	return fmt.Errorf("gemini api error (HTTP %d): %s", statusCode, string(trimmed))
}
