package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	einoModel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/google/uuid"
)

var geminiVersionSuffixRe = regexp.MustCompile(`/v[0-9]+(?:alpha|beta)?$`)

const geminiThoughtSigExtraKey = "gemini_thought_signatures"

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
	Error *geminiAPIError `json:"error,omitempty"`
}

// shouldUseNativeGemini determines whether a provider/baseURL pair should be invoked via
// Google's native Gemini REST API (:streamGenerateContent / :generateContent) rather than
// the OpenAI Chat Completions compatibility layer.
func shouldUseNativeGemini(provider, baseURL string) bool {
	p := strings.ToLower(strings.TrimSpace(provider))
	u := strings.ToLower(strings.TrimRight(strings.TrimSpace(baseURL), "/"))

	// Explicit OpenAI-compatible URL paths always route to the OpenAI client.
	if strings.HasSuffix(u, "/openai") || strings.Contains(u, "/openai/") || strings.HasSuffix(u, "/chat/completions") {
		return false
	}
	if p == "gemini" || p == "gemini-native" || p == "google" {
		return true
	}
	// Official Google Generative Language endpoint without /openai uses native Gemini REST API.
	if strings.Contains(u, "generativelanguage.googleapis.com") {
		return true
	}
	return false
}

// normalizeOpenAIBaseURL trims trailing slashes and accidental /chat/completions suffixes.
func normalizeOpenAIBaseURL(baseURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	lower := strings.ToLower(trimmed)
	if strings.HasSuffix(lower, "/chat/completions") {
		trimmed = trimmed[:len(trimmed)-len("/chat/completions")]
	}
	return trimmed
}

// buildGeminiEndpointURL builds the native Gemini REST endpoint for generateContent or streamGenerateContent.
func buildGeminiEndpointURL(baseURL, model string, stream bool) (string, error) {
	rawBase := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if rawBase == "" {
		return "", errors.New("empty gemini base url")
	}
	parsed, err := url.Parse(rawBase)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", fmt.Errorf("invalid gemini base url: %q", baseURL)
	}

	modelID := strings.TrimSpace(model)
	modelID = strings.TrimPrefix(modelID, "models/")
	if modelID == "" {
		return "", errors.New("empty gemini model name")
	}

	action := "generateContent"
	if stream {
		action = "streamGenerateContent"
	}

	cleanPath := strings.TrimRight(parsed.Path, "/")
	var suffix string
	switch {
	case strings.HasSuffix(cleanPath, "/models"):
		suffix = fmt.Sprintf("/%s:%s", url.PathEscape(modelID), action)
	case geminiVersionSuffixRe.MatchString(cleanPath):
		suffix = fmt.Sprintf("/models/%s:%s", url.PathEscape(modelID), action)
	default:
		suffix = fmt.Sprintf("/v1beta/models/%s:%s", url.PathEscape(modelID), action)
	}

	parsed.Path = cleanPath + suffix
	if stream {
		q := parsed.Query()
		q.Set("alt", "sse")
		parsed.RawQuery = q.Encode()
	}
	return parsed.String(), nil
}

func isGeminiNativeInlineMime(mimeType string) bool {
	m := strings.ToLower(strings.TrimSpace(mimeType))
	return strings.HasPrefix(m, "image/") ||
		strings.HasPrefix(m, "audio/") ||
		strings.HasPrefix(m, "video/") ||
		m == "application/pdf"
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

func extractGeminiResponseMessage(resp *geminiGenerateResponse) (*schema.Message, error) {
	if resp == nil {
		return nil, nil
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("gemini api error (%d %s): %s", resp.Error.Code, resp.Error.Status, resp.Error.Message)
	}
	if len(resp.Candidates) == 0 {
		if resp.PromptFeedback != nil && resp.PromptFeedback.BlockReason != "" {
			return nil, fmt.Errorf("gemini blocked response: %s", resp.PromptFeedback.BlockReason)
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
				callID = "call_" + uuid.NewString()[:8]
			}
			argsBytes, err := json.Marshal(part.FunctionCall.Args)
			if err != nil || len(argsBytes) == 0 || string(argsBytes) == "null" {
				argsBytes = []byte("{}")
			}
			idx := len(toolCalls)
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

	if textBuf.Len() == 0 && len(toolCalls) == 0 {
		return nil, nil
	}

	msg := &schema.Message{
		Role:      schema.Assistant,
		Content:   textBuf.String(),
		ToolCalls: toolCalls,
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
		trimmed = trimmed[:300]
	}
	if len(trimmed) == 0 {
		return fmt.Errorf("gemini api error (HTTP %d)", statusCode)
	}
	return fmt.Errorf("gemini api error (HTTP %d): %s", statusCode, string(trimmed))
}

func newGeminiHTTPClient(timeout time.Duration) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 60 * time.Second
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
	}
}

func (p *EinoProvider) streamChatGeminiNative(ctx context.Context, baseURL, apiKey, model, systemPrompt string, messages []domain.LLMMessage) (<-chan domain.LLMChunk, error) {
	endpoint, err := buildGeminiEndpointURL(baseURL, model, true)
	if err != nil {
		return nil, err
	}
	payload, err := buildGeminiRequest(systemPrompt, messages)
	if err != nil {
		return nil, err
	}
	return streamGeminiPayload(ctx, endpoint, apiKey, payload)
}

func streamGeminiPayload(ctx context.Context, endpoint, apiKey string, payload *geminiGenerateRequest) (<-chan domain.LLMChunk, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal gemini request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("build gemini request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("x-goog-api-key", apiKey)

	// Rely on ctx cancellation + ResponseHeaderTimeout so long streams are never cut off prematurely.
	resp, err := newGeminiHTTPClient(0).Do(req)
	if err != nil {
		return nil, fmt.Errorf("gemini stream request: %w", err)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusBadRequest {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		_ = resp.Body.Close()
		return nil, formatGeminiHTTPError(resp.StatusCode, errBody)
	}

	out := make(chan domain.LLMChunk, 32)
	go func() {
		defer close(out)
		defer resp.Body.Close()

		reader := bufio.NewReader(resp.Body)
		var dataLines []string

		flushEvent := func() bool {
			if len(dataLines) == 0 {
				return true
			}
			raw := strings.TrimSpace(strings.Join(dataLines, "\n"))
			dataLines = dataLines[:0]
			if raw == "" || raw == "[DONE]" {
				return true
			}
			var chunkResp geminiGenerateResponse
			if err := json.Unmarshal([]byte(raw), &chunkResp); err != nil {
				out <- domain.LLMChunk{Err: fmt.Errorf("decode gemini stream chunk: %w", err)}
				return false
			}
			delta, err := extractGeminiResponseText(&chunkResp)
			if err != nil {
				out <- domain.LLMChunk{Err: err}
				return false
			}
			if delta != "" {
				select {
				case out <- domain.LLMChunk{Delta: delta}:
				case <-ctx.Done():
					out <- domain.LLMChunk{Err: ctx.Err()}
					return false
				}
			}
			return true
		}

		for {
			line, readErr := reader.ReadString('\n')
			trimmed := strings.TrimRight(line, "\r\n")

			if trimmed == "" {
				if !flushEvent() {
					return
				}
			} else if strings.HasPrefix(trimmed, "data:") {
				dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(trimmed, "data:")))
			}

			if readErr != nil {
				if errors.Is(readErr, io.EOF) {
					if !flushEvent() {
						return
					}
					out <- domain.LLMChunk{Done: true}
					return
				}
				if ctx.Err() != nil {
					out <- domain.LLMChunk{Err: ctx.Err()}
					return
				}
				out <- domain.LLMChunk{Err: fmt.Errorf("read gemini stream: %w", readErr)}
				return
			}
		}
	}()

	return out, nil
}

func (p *EinoProvider) completeOnceGeminiNative(ctx context.Context, baseURL, apiKey, model, systemPrompt, userPrompt string) (string, error) {
	endpoint, err := buildGeminiEndpointURL(baseURL, model, false)
	if err != nil {
		return "", err
	}
	payload, err := buildGeminiRequest(systemPrompt, []domain.LLMMessage{
		{
			Role:  "user",
			Parts: []domain.Part{{Kind: "text", Text: userPrompt}},
		},
	})
	if err != nil {
		return "", err
	}
	genResp, err := doGeminiGenerate(ctx, endpoint, apiKey, payload)
	if err != nil {
		return "", err
	}
	text, err := extractGeminiResponseText(genResp)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(text), nil
}

func doGeminiGenerate(ctx context.Context, endpoint, apiKey string, payload *geminiGenerateRequest) (*geminiGenerateResponse, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal gemini request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("build gemini request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("x-goog-api-key", apiKey)

	resp, err := newGeminiHTTPClient(60 * time.Second).Do(req)
	if err != nil {
		return nil, fmt.Errorf("gemini generate request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, fmt.Errorf("read gemini response: %w", err)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusBadRequest {
		return nil, formatGeminiHTTPError(resp.StatusCode, respBody)
	}

	var genResp geminiGenerateResponse
	if err := json.Unmarshal(respBody, &genResp); err != nil {
		return nil, fmt.Errorf("decode gemini response: %w", err)
	}
	return &genResp, nil
}

// geminiNativeChatModel implements Eino's model.ToolCallingChatModel over Google's native Gemini REST API.
type geminiNativeChatModel struct {
	baseURL string
	apiKey  string
	model   string
	tools   []*schema.ToolInfo
}

var _ einoModel.ToolCallingChatModel = (*geminiNativeChatModel)(nil)

func newGeminiNativeChatModel(baseURL, apiKey, model string) *geminiNativeChatModel {
	return &geminiNativeChatModel{
		baseURL: baseURL,
		apiKey:  apiKey,
		model:   model,
	}
}

func (m *geminiNativeChatModel) WithTools(tools []*schema.ToolInfo) (einoModel.ToolCallingChatModel, error) {
	copied := make([]*schema.ToolInfo, len(tools))
	copy(copied, tools)
	return &geminiNativeChatModel{
		baseURL: m.baseURL,
		apiKey:  m.apiKey,
		model:   m.model,
		tools:   copied,
	}, nil
}

func (m *geminiNativeChatModel) Generate(ctx context.Context, input []*schema.Message, opts ...einoModel.Option) (*schema.Message, error) {
	modelName, tools := m.resolveCallOptions(opts...)
	endpoint, err := buildGeminiEndpointURL(m.baseURL, modelName, false)
	if err != nil {
		return nil, err
	}
	payload, err := buildGeminiRequestFromEino(input, tools)
	if err != nil {
		return nil, err
	}
	genResp, err := doGeminiGenerate(ctx, endpoint, m.apiKey, payload)
	if err != nil {
		return nil, err
	}
	msg, err := extractGeminiResponseMessage(genResp)
	if err != nil {
		return nil, err
	}
	if msg == nil {
		return &schema.Message{Role: schema.Assistant}, nil
	}
	return msg, nil
}

func (m *geminiNativeChatModel) Stream(ctx context.Context, input []*schema.Message, opts ...einoModel.Option) (*schema.StreamReader[*schema.Message], error) {
	modelName, tools := m.resolveCallOptions(opts...)
	endpoint, err := buildGeminiEndpointURL(m.baseURL, modelName, true)
	if err != nil {
		return nil, err
	}
	payload, err := buildGeminiRequestFromEino(input, tools)
	if err != nil {
		return nil, err
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal gemini request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("build gemini request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("x-goog-api-key", m.apiKey)

	resp, err := newGeminiHTTPClient(0).Do(req)
	if err != nil {
		return nil, fmt.Errorf("gemini stream request: %w", err)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusBadRequest {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		_ = resp.Body.Close()
		return nil, formatGeminiHTTPError(resp.StatusCode, errBody)
	}

	sr, sw := schema.Pipe[*schema.Message](16)
	go func() {
		defer sw.Close()
		defer resp.Body.Close()

		reader := bufio.NewReader(resp.Body)
		var dataLines []string

		flushEvent := func() bool {
			if len(dataLines) == 0 {
				return true
			}
			raw := strings.TrimSpace(strings.Join(dataLines, "\n"))
			dataLines = dataLines[:0]
			if raw == "" || raw == "[DONE]" {
				return true
			}
			var chunkResp geminiGenerateResponse
			if err := json.Unmarshal([]byte(raw), &chunkResp); err != nil {
				sw.Send(nil, fmt.Errorf("decode gemini stream chunk: %w", err))
				return false
			}
			msg, err := extractGeminiResponseMessage(&chunkResp)
			if err != nil {
				sw.Send(nil, err)
				return false
			}
			if msg != nil {
				if closed := sw.Send(msg, nil); closed {
					return false
				}
			}
			return true
		}

		for {
			line, readErr := reader.ReadString('\n')
			trimmed := strings.TrimRight(line, "\r\n")
			if trimmed == "" {
				if !flushEvent() {
					return
				}
			} else if strings.HasPrefix(trimmed, "data:") {
				dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(trimmed, "data:")))
			}

			if readErr != nil {
				if errors.Is(readErr, io.EOF) {
					flushEvent()
					return
				}
				if ctx.Err() != nil {
					sw.Send(nil, ctx.Err())
					return
				}
				sw.Send(nil, fmt.Errorf("read gemini stream: %w", readErr))
				return
			}
		}
	}()

	return sr, nil
}

func (m *geminiNativeChatModel) resolveCallOptions(opts ...einoModel.Option) (string, []*schema.ToolInfo) {
	common := einoModel.GetCommonOptions(&einoModel.Options{
		Model: &m.model,
		Tools: m.tools,
	}, opts...)
	modelName := m.model
	if common.Model != nil && strings.TrimSpace(*common.Model) != "" {
		modelName = *common.Model
	}
	tools := m.tools
	if common.Tools != nil {
		tools = common.Tools
	}
	return modelName, tools
}

func buildGeminiRequestFromEino(input []*schema.Message, tools []*schema.ToolInfo) (*geminiGenerateRequest, error) {
	var sysSegments []string
	contents := make([]geminiContent, 0, len(input))
	callIDToName := make(map[string]string)

	for _, msg := range input {
		if msg == nil {
			continue
		}
		if msg.Role == schema.System {
			if txt := strings.TrimSpace(msg.Content); txt != "" {
				sysSegments = append(sysSegments, txt)
			}
			continue
		}

		var role string
		var parts []geminiPart

		switch msg.Role {
		case schema.Assistant:
			role = "model"
			if msg.Content != "" {
				parts = append(parts, geminiPart{Text: msg.Content})
			}
			var sigs map[string]string
			if msg.Extra != nil {
				if raw, ok := msg.Extra[geminiThoughtSigExtraKey].(map[string]string); ok {
					sigs = raw
				}
			}
			for _, tc := range msg.ToolCalls {
				if tc.ID != "" && tc.Function.Name != "" {
					callIDToName[tc.ID] = tc.Function.Name
				}
				args := map[string]any{}
				if strings.TrimSpace(tc.Function.Arguments) != "" {
					_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)
				}
				part := geminiPart{
					FunctionCall: &geminiFunctionCall{
						ID:   tc.ID,
						Name: tc.Function.Name,
						Args: args,
					},
				}
				if sigs != nil {
					part.ThoughtSignature = sigs[tc.ID]
				}
				parts = append(parts, part)
			}

		case schema.Tool:
			role = "user"
			toolName := strings.TrimSpace(msg.ToolName)
			if toolName == "" {
				toolName = callIDToName[msg.ToolCallID]
			}
			if toolName == "" {
				toolName = "tool"
			}
			parts = append(parts, geminiPart{
				FunctionResponse: &geminiFunctionResponse{
					ID:   msg.ToolCallID,
					Name: toolName,
					Response: map[string]any{
						"result": msg.Content,
					},
				},
			})

		default:
			role = "user"
			if len(msg.UserInputMultiContent) > 0 {
				parts = append(parts, convertEinoMultiPartsToGemini(msg.UserInputMultiContent)...)
			} else if msg.Content != "" {
				parts = append(parts, geminiPart{Text: msg.Content})
			}
		}

		if len(parts) == 0 {
			continue
		}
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

	if len(tools) > 0 {
		decls := make([]geminiFunctionDeclaration, 0, len(tools))
		for _, t := range tools {
			if t == nil || strings.TrimSpace(t.Name) == "" {
				continue
			}
			decl := geminiFunctionDeclaration{
				Name:        t.Name,
				Description: t.Desc,
			}
			if t.ParamsOneOf != nil {
				if js, err := t.ParamsOneOf.ToJSONSchema(); err == nil && js != nil {
					if raw, err := json.Marshal(js); err == nil {
						var paramsMap map[string]any
						if err := json.Unmarshal(raw, &paramsMap); err == nil {
							sanitizeGeminiSchema(paramsMap)
							decl.Parameters = paramsMap
						}
					}
				}
			}
			decls = append(decls, decl)
		}
		if len(decls) > 0 {
			req.Tools = []geminiTool{{FunctionDeclarations: decls}}
		}
	}

	return req, nil
}

func convertEinoMultiPartsToGemini(multi []schema.MessageInputPart) []geminiPart {
	out := make([]geminiPart, 0, len(multi))
	for _, p := range multi {
		switch p.Type {
		case schema.ChatMessagePartTypeText:
			if p.Text != "" {
				out = append(out, geminiPart{Text: p.Text})
			}
		case schema.ChatMessagePartTypeImageURL:
			if p.Image == nil {
				continue
			}
			if p.Image.Base64Data != nil && *p.Image.Base64Data != "" {
				mimeType := p.Image.MIMEType
				if mimeType == "" {
					mimeType = "image/png"
				}
				out = append(out, geminiPart{
					InlineData: &geminiInlineData{MimeType: mimeType, Data: *p.Image.Base64Data},
				})
			} else if p.Image.URL != nil {
				if mimeType, b64, ok := parseDataURL(*p.Image.URL); ok {
					out = append(out, geminiPart{
						InlineData: &geminiInlineData{MimeType: mimeType, Data: b64},
					})
				}
			}
		case schema.ChatMessagePartTypeAudioURL:
			if p.Audio != nil && p.Audio.Base64Data != nil && *p.Audio.Base64Data != "" {
				out = append(out, geminiPart{
					InlineData: &geminiInlineData{MimeType: p.Audio.MIMEType, Data: *p.Audio.Base64Data},
				})
			}
		}
	}
	return out
}

func parseDataURL(raw string) (mimeType, base64Data string, ok bool) {
	if !strings.HasPrefix(raw, "data:") {
		return "", "", false
	}
	comma := strings.Index(raw, ",")
	if comma == -1 {
		return "", "", false
	}
	meta := raw[len("data:"):comma]
	if !strings.HasSuffix(strings.ToLower(meta), ";base64") {
		return "", "", false
	}
	mimeType = strings.TrimSpace(meta[:len(meta)-len(";base64")])
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	return mimeType, raw[comma+1:], true
}

func sanitizeGeminiSchema(node map[string]any) {
	delete(node, "$schema")
	delete(node, "additionalProperties")
	if props, ok := node["properties"].(map[string]any); ok {
		for _, v := range props {
			if child, ok := v.(map[string]any); ok {
				sanitizeGeminiSchema(child)
			}
		}
	}
	if items, ok := node["items"].(map[string]any); ok {
		sanitizeGeminiSchema(items)
	}
}
