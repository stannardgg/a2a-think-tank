package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	einoModel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"io"
	"net/http"
	"strings"
)

// geminiNativeChatModel implements Eino's model.ToolCallingChatModel over Google's native Gemini REST API.
type geminiNativeChatModel struct {
	baseURL string
	apiKey  string
	model   string
	tools   []*schema.ToolInfo
}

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

	// Retry transient failures (429/5xx/connection resets) before the first stream chunk is read.
	var resp *http.Response
	if err := retryTransient(ctx, func() error {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if reqErr != nil {
			return fmt.Errorf("build gemini request: %w", reqErr)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		req.Header.Set("x-goog-api-key", m.apiKey)

		r, doErr := newGeminiHTTPClient(0).Do(req)
		if doErr != nil {
			return fmt.Errorf("gemini stream request: %w", doErr)
		}
		if r.StatusCode < http.StatusOK || r.StatusCode >= http.StatusBadRequest {
			errBody, _ := io.ReadAll(io.LimitReader(r.Body, 64*1024))
			_ = r.Body.Close()
			return withRetryAfter(r, formatGeminiHTTPError(r.StatusCode, errBody))
		}
		resp = r
		return nil
	}); err != nil {
		return nil, err
	}

	sr, sw := schema.Pipe[*schema.Message](16)
	go func() {
		defer sw.Close()
		defer resp.Body.Close()

		reader := bufio.NewReader(resp.Body)
		var dataLines []string
		nextToolCallIndex := 0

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
			msg, err := extractGeminiResponseMessageWithIndexBase(&chunkResp, nextToolCallIndex)
			if err != nil {
				sw.Send(nil, err)
				return false
			}
			if msg != nil {
				nextToolCallIndex += len(msg.ToolCalls)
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
