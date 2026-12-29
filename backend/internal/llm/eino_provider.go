package llm

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/cloudwego/eino-ext/components/model/openai"
	einoModel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// ProviderPresets maps common LLM providers to their default endpoints and models.
var ProviderPresets = map[string]struct {
	BaseURL      string
	DefaultModel string
}{
	"deepseek":      {BaseURL: "https://api.deepseek.com/v1", DefaultModel: "deepseek-chat"},
	"qwen":          {BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1", DefaultModel: "qwen-plus"},
	"doubao":        {BaseURL: "https://ark.cn-beijing.volces.com/api/v3", DefaultModel: "doubao-1-5-pro-32k-250115"},
	"gemini":        {BaseURL: "https://generativelanguage.googleapis.com/v1beta", DefaultModel: "gemini-4-hydrogen"},
	"gemini-openai": {BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai", DefaultModel: "gemini-4-hydrogen"},
	"openai":        {BaseURL: "https://api.openai.com/v1", DefaultModel: "gpt-4o-mini"},
}

// EinoProvider implements domain.LLMProvider using CloudWeGo Eino's OpenAI-compatible ChatModel
// as well as Google's native Gemini REST API.
type EinoProvider struct {
	settings *repository.SettingRepo
}

func NewEinoProvider(settings *repository.SettingRepo) *EinoProvider {
	return &EinoProvider{settings: settings}
}

func (p *EinoProvider) resolveConfig(ctx context.Context, override domain.LLMConfig) (provider, baseURL, apiKey, model string) {
	saved := map[string]string{}
	if p.settings != nil {
		if m, err := p.settings.GetAll(ctx); err == nil {
			saved = m
		}
	}

	globalProvider := firstNonEmpty(saved["llm_provider"], os.Getenv("THINKTANK_LLM_PROVIDER"), "deepseek")
	globalBaseURL := firstNonEmpty(saved["llm_base_url"], os.Getenv("THINKTANK_LLM_BASE_URL"))
	globalAPIKey := firstNonEmpty(saved["llm_api_key"], os.Getenv("THINKTANK_LLM_API_KEY"))
	globalModel := firstNonEmpty(saved["llm_model"], os.Getenv("THINKTANK_LLM_MODEL"))

	ovrProvider := strings.TrimSpace(override.Provider)
	ovrBaseURL := strings.TrimSpace(override.BaseURL)
	ovrAPIKey := strings.TrimSpace(override.APIKey)
	ovrModel := strings.TrimSpace(override.Model)

	// Determine whether this invocation uses a decoupled per-agent API configuration.
	hasCustomAPI := ovrProvider != "" || ovrBaseURL != "" || ovrAPIKey != ""

	if hasCustomAPI {
		if ovrProvider != "" {
			provider = ovrProvider
		} else {
			provider = "custom"
		}
		if strings.EqualFold(provider, "mock") {
			return provider, "", "", ""
		}

		preset, hasPreset := ProviderPresets[strings.ToLower(provider)]
		sameAsGlobal := strings.EqualFold(provider, globalProvider)

		baseURL = ovrBaseURL
		if baseURL == "" && hasPreset {
			baseURL = preset.BaseURL
		}
		if baseURL == "" && sameAsGlobal {
			baseURL = globalBaseURL
		}

		model = ovrModel
		if model == "" && hasPreset {
			model = preset.DefaultModel
		}
		if model == "" && sameAsGlobal {
			model = globalModel
		}

		apiKey = ovrAPIKey
		if apiKey == "" && sameAsGlobal && ovrBaseURL == "" {
			apiKey = globalAPIKey
		}
		return provider, baseURL, apiKey, model
	}

	// Inherit global settings, with optional model name override.
	provider = globalProvider
	baseURL = globalBaseURL
	apiKey = globalAPIKey
	model = firstNonEmpty(ovrModel, globalModel)

	if preset, ok := ProviderPresets[strings.ToLower(provider)]; ok {
		if baseURL == "" {
			baseURL = preset.BaseURL
		}
		if model == "" {
			model = preset.DefaultModel
		}
	}
	return provider, baseURL, apiKey, model
}

// ResolveConfig resolves effective provider, baseURL, apiKey, and model for an invocation.
func (p *EinoProvider) ResolveConfig(ctx context.Context, override domain.LLMConfig) (provider, baseURL, apiKey, model string) {
	return p.resolveConfig(ctx, override)
}

// NewToolCallingModel initializes an Eino ToolCallingChatModel with bound tools for the agent harness.
// Returns (nil, "mock", nil) when running in mock provider mode.
func (p *EinoProvider) NewToolCallingModel(ctx context.Context, cfg domain.LLMConfig, tools []*schema.ToolInfo) (einoModel.ToolCallingChatModel, string, error) {
	provider, baseURL, apiKey, model := p.resolveConfig(ctx, cfg)
	if strings.EqualFold(provider, "mock") {
		return nil, "mock", nil
	}
	if apiKey == "" {
		return nil, provider, errors.New("未配置模型 API Key，请在该 Agent 配置中填写专属 API Key，或在右上角「设置」中配置全局默认 API")
	}
	if baseURL == "" {
		return nil, provider, errors.New("未配置模型 API Base URL，请在该 Agent 配置或右上角「设置」中填写 Base URL")
	}
	if model == "" {
		return nil, provider, errors.New("未配置模型名称，请在该 Agent 配置或右上角「设置」中填写模型名称")
	}

	if shouldUseNativeGemini(provider, baseURL) {
		var cm einoModel.ToolCallingChatModel = newGeminiNativeChatModel(baseURL, apiKey, model)
		if len(tools) > 0 {
			var err error
			cm, err = cm.WithTools(tools)
			if err != nil {
				return nil, provider, fmt.Errorf("bind gemini tools: %w", err)
			}
		}
		return cm, provider, nil
	}

	chatModel, err := openai.NewChatModel(ctx, &openai.ChatModelConfig{
		BaseURL: normalizeOpenAIBaseURL(baseURL),
		APIKey:  apiKey,
		Model:   model,
		Timeout: 120 * time.Second,
	})
	if err != nil {
		return nil, provider, fmt.Errorf("init eino chat model: %w", err)
	}
	if len(tools) == 0 {
		return chatModel, provider, nil
	}
	bound, err := chatModel.WithTools(tools)
	if err != nil {
		return nil, provider, fmt.Errorf("bind eino tools: %w", err)
	}
	return bound, provider, nil
}

// BuildEinoMessages converts domain messages into Eino schema messages.
func BuildEinoMessages(systemPrompt string, messages []domain.LLMMessage) []*schema.Message {
	return buildEinoMessages(systemPrompt, messages)
}

// StreamChat invokes the configured LLM via Eino and streams text deltas back over a channel.
func (p *EinoProvider) StreamChat(ctx context.Context, cfg domain.LLMConfig, systemPrompt string, messages []domain.LLMMessage) (<-chan domain.LLMChunk, error) {
	provider, baseURL, apiKey, model := p.resolveConfig(ctx, cfg)

	if strings.EqualFold(provider, "mock") {
		return p.streamMock(ctx, systemPrompt, messages), nil
	}

	if apiKey == "" {
		return nil, errors.New("未配置模型 API Key，请在该 Agent 配置中填写专属 API Key，或在右上角「设置」中配置全局默认 API")
	}
	if baseURL == "" {
		return nil, errors.New("未配置模型 API Base URL，请在该 Agent 配置或右上角「设置」中填写 Base URL")
	}
	if model == "" {
		return nil, errors.New("未配置模型名称，请在该 Agent 配置或右上角「设置」中填写模型名称")
	}

	if shouldUseNativeGemini(provider, baseURL) {
		return p.streamChatGeminiNative(ctx, baseURL, apiKey, model, systemPrompt, messages)
	}

	chatModel, err := openai.NewChatModel(ctx, &openai.ChatModelConfig{
		BaseURL: normalizeOpenAIBaseURL(baseURL),
		APIKey:  apiKey,
		Model:   model,
		Timeout: 120 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("init eino chat model: %w", err)
	}

	einoMsgs := buildEinoMessages(systemPrompt, messages)
	reader, err := chatModel.Stream(ctx, einoMsgs)
	if err != nil {
		return nil, fmt.Errorf("eino stream chat: %w", err)
	}

	out := make(chan domain.LLMChunk, 32)
	go func() {
		defer close(out)
		defer reader.Close()
		for {
			msg, err := reader.Recv()
			if errors.Is(err, io.EOF) {
				out <- domain.LLMChunk{Done: true}
				return
			}
			if err != nil {
				out <- domain.LLMChunk{Err: err}
				return
			}
			if msg != nil && msg.Content != "" {
				select {
				case out <- domain.LLMChunk{Delta: msg.Content}:
				case <-ctx.Done():
					out <- domain.LLMChunk{Err: ctx.Err()}
					return
				}
			}
		}
	}()

	return out, nil
}

// CompleteOnce runs a non-streaming completion for internal tasks (rolling summary, memory extraction).
func (p *EinoProvider) CompleteOnce(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	provider, baseURL, apiKey, model := p.resolveConfig(ctx, domain.LLMConfig{})
	if strings.EqualFold(provider, "mock") {
		return "", errors.New("mock_mode")
	}
	if apiKey == "" || baseURL == "" || model == "" {
		return "", errors.New("llm not configured")
	}

	if shouldUseNativeGemini(provider, baseURL) {
		return p.completeOnceGeminiNative(ctx, baseURL, apiKey, model, systemPrompt, userPrompt)
	}

	chatModel, err := openai.NewChatModel(ctx, &openai.ChatModelConfig{
		BaseURL: normalizeOpenAIBaseURL(baseURL),
		APIKey:  apiKey,
		Model:   model,
		Timeout: 60 * time.Second,
	})
	if err != nil {
		return "", err
	}

	msgs := []*schema.Message{
		schema.SystemMessage(systemPrompt),
		schema.UserMessage(userPrompt),
	}
	resp, err := chatModel.Generate(ctx, msgs)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(resp.Content), nil
}

func buildEinoMessages(systemPrompt string, messages []domain.LLMMessage) []*schema.Message {
	einoMsgs := make([]*schema.Message, 0, len(messages)+1)
	if strings.TrimSpace(systemPrompt) != "" {
		einoMsgs = append(einoMsgs, schema.SystemMessage(systemPrompt))
	}
	for _, m := range messages {
		switch m.Role {
		case "assistant", "agent":
			einoMsgs = append(einoMsgs, schema.AssistantMessage(extractText(m.Parts), nil))
		case "system":
			einoMsgs = append(einoMsgs, schema.SystemMessage(extractText(m.Parts)))
		default:
			einoMsgs = append(einoMsgs, buildUserEinoMessage(m.Parts))
		}
	}
	return einoMsgs
}

func buildUserEinoMessage(parts []domain.Part) *schema.Message {
	hasImage := false
	for _, p := range parts {
		if p.Kind == "file" && p.File != nil && strings.HasPrefix(strings.ToLower(p.File.MimeType), "image/") {
			hasImage = true
			break
		}
	}

	if !hasImage {
		return schema.UserMessage(flattenPartsToText(parts))
	}

	multi := make([]schema.MessageInputPart, 0, len(parts))
	for _, p := range parts {
		if p.Kind == "file" && p.File != nil {
			mimeLower := strings.ToLower(p.File.MimeType)
			if strings.HasPrefix(mimeLower, "image/") && p.File.Bytes != "" {
				dataURL := fmt.Sprintf("data:%s;base64,%s", p.File.MimeType, p.File.Bytes)
				multi = append(multi, schema.MessageInputPart{
					Type: schema.ChatMessagePartTypeImageURL,
					Image: &schema.MessageInputImage{
						MessagePartCommon: schema.MessagePartCommon{
							URL:      &dataURL,
							MIMEType: p.File.MimeType,
						},
						Detail: schema.ImageURLDetailAuto,
					},
				})
				continue
			}
			// Non-image attachment alongside an image -> inline text summary
			multi = append(multi, schema.MessageInputPart{
				Type: schema.ChatMessagePartTypeText,
				Text: formatFilePartAsText(p.File),
			})
		} else if p.Text != "" {
			multi = append(multi, schema.MessageInputPart{
				Type: schema.ChatMessagePartTypeText,
				Text: p.Text,
			})
		}
	}

	return &schema.Message{
		Role:                  schema.User,
		UserInputMultiContent: multi,
	}
}

func flattenPartsToText(parts []domain.Part) string {
	var b strings.Builder
	for _, p := range parts {
		var seg string
		if p.Kind == "file" && p.File != nil {
			seg = formatFilePartAsText(p.File)
		} else {
			seg = p.Text
		}
		if seg != "" {
			if b.Len() > 0 {
				b.WriteString("\n")
			}
			b.WriteString(seg)
		}
	}
	return b.String()
}

func formatFilePartAsText(fp *domain.FilePart) string {
	mimeLower := strings.ToLower(fp.MimeType)
	if fp.Bytes != "" && (strings.HasPrefix(mimeLower, "text/") || mimeLower == "application/json" || mimeLower == "application/markdown") {
		if raw, err := base64.StdEncoding.DecodeString(fp.Bytes); err == nil {
			content := string(raw)
			if len(content) > 12000 {
				content = content[:12000] + "\n...[已截断]"
			}
			return fmt.Sprintf("[附件 %s (%s)]\n%s", fp.Name, fp.MimeType, content)
		}
	}
	return fmt.Sprintf("[附件: %s (%s)]", fp.Name, fp.MimeType)
}

func (p *EinoProvider) streamMock(ctx context.Context, systemPrompt string, messages []domain.LLMMessage) <-chan domain.LLMChunk {
	out := make(chan domain.LLMChunk, 16)
	go func() {
		defer close(out)
		var lastText string
		var fileNames []string
		if len(messages) > 0 {
			for _, part := range messages[len(messages)-1].Parts {
				if part.Kind == "file" && part.File != nil {
					fileNames = append(fileNames, fmt.Sprintf("%s(%s)", part.File.Name, part.File.MimeType))
				} else if part.Text != "" {
					lastText += part.Text
				}
			}
		}

		var b strings.Builder
		b.WriteString(fmt.Sprintf("[Mock 响应] 已收到：「%s」。", lastText))
		if len(fileNames) > 0 {
			b.WriteString(fmt.Sprintf("已解析多模态附件：%s。", strings.Join(fileNames, ", ")))
		}
		if strings.Contains(systemPrompt, "[长期记忆]") {
			b.WriteString("（已召回长期记忆上下文）")
		}
		if strings.Contains(systemPrompt, "[早期对话摘要]") {
			b.WriteString("（已加载短期滚动摘要）")
		}
		if strings.Contains(systemPrompt, "[群聊共享历史上下文]") {
			b.WriteString("（已同步群聊共享上下文）")
		}

		const mockChunkRunes = 2
		runes := []rune(b.String())
		for i := 0; i < len(runes); i += mockChunkRunes {
			end := i + mockChunkRunes
			if end > len(runes) {
				end = len(runes)
			}
			select {
			case <-ctx.Done():
				out <- domain.LLMChunk{Err: ctx.Err()}
				return
			case out <- domain.LLMChunk{Delta: string(runes[i:end])}:
				time.Sleep(5 * time.Millisecond)
			}
		}
		out <- domain.LLMChunk{Done: true}
	}()
	return out
}

func extractText(parts []domain.Part) string {
	var b strings.Builder
	for _, p := range parts {
		if p.Kind == "text" || p.Text != "" {
			if b.Len() > 0 {
				b.WriteString("\n")
			}
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
