package llm

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/security"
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
	settings      *repository.SettingRepo
	usageRecorder domain.TokenUsageRecorder
	secrets       *security.SecretBox

	modelMu    sync.Mutex
	modelCache map[string]einoModel.ToolCallingChatModel
}

func NewEinoProvider(settings *repository.SettingRepo) *EinoProvider {
	return &EinoProvider{
		settings:   settings,
		modelCache: make(map[string]einoModel.ToolCallingChatModel),
	}
}

var (
	openAICompatibleClientOnce sync.Once
	openAICompatibleClient     *http.Client
)

// sharedOpenAICompatibleHTTPClient returns a process-wide client with a header timeout so
// connection pools are reused across agents/models while long streams stay open.
func sharedOpenAICompatibleHTTPClient() *http.Client {
	openAICompatibleClientOnce.Do(func() {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.ResponseHeaderTimeout = 10 * time.Minute
		openAICompatibleClient = &http.Client{Transport: transport}
	})
	return openAICompatibleClient
}

// cachedOpenAICompatibleModel returns a cached Eino OpenAI-compatible ChatModel for the given
// endpoint/key/model/timeout instead of rebuilding an HTTP client on every LLM request.
func (p *EinoProvider) cachedOpenAICompatibleModel(ctx context.Context, baseURL, apiKey, model string, timeout time.Duration) (einoModel.ToolCallingChatModel, error) {
	normalized := normalizeOpenAIBaseURL(baseURL)
	keySum := sha256.Sum256([]byte(apiKey))
	key := normalized + "|" + model + "|" + timeout.String() + "|" + hex.EncodeToString(keySum[:8])

	p.modelMu.Lock()
	if cached, ok := p.modelCache[key]; ok {
		p.modelMu.Unlock()
		return cached, nil
	}
	p.modelMu.Unlock()

	// Bound only the time to first response header; total stream duration is controlled by the
	// caller's ctx so long-running completions are never truncated by a fixed 120s client timeout.
	chatModel, err := openai.NewChatModel(ctx, &openai.ChatModelConfig{
		BaseURL:    normalized,
		APIKey:     apiKey,
		Model:      model,
		HTTPClient: sharedOpenAICompatibleHTTPClient(),
	})
	if err != nil {
		return nil, err
	}

	p.modelMu.Lock()
	if p.modelCache == nil {
		p.modelCache = make(map[string]einoModel.ToolCallingChatModel)
	}
	// Bound cache size: model configs are few, but guard against unbounded growth if keys rotate.
	if len(p.modelCache) > 64 {
		p.modelCache = make(map[string]einoModel.ToolCallingChatModel)
	}
	p.modelCache[key] = chatModel
	p.modelMu.Unlock()
	return chatModel, nil
}

// SetSecretBox attaches the local SecretBox used to decrypt encrypted global settings (e.g. llm_api_key).
func (p *EinoProvider) SetSecretBox(box *security.SecretBox) {
	p.secrets = box
}

// decryptSetting decrypts an encrypted setting value; legacy plaintext values pass through unchanged.
func (p *EinoProvider) decryptSetting(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if p.secrets == nil {
		return trimmed
	}
	plain, err := p.secrets.DecryptSecret(trimmed)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(plain)
}

// SetUsageRecorder attaches a TokenUsageRecorder to track every LLM invocation in real time.
func (p *EinoProvider) SetUsageRecorder(recorder domain.TokenUsageRecorder) {
	p.usageRecorder = recorder
}

// UsageRecorder returns the configured TokenUsageRecorder, if any.
func (p *EinoProvider) UsageRecorder() domain.TokenUsageRecorder {
	return p.usageRecorder
}

func (p *EinoProvider) recordUsage(ctx context.Context, attr domain.TokenUsageAttribution, provider, model string, usage domain.TokenUsage) {
	if p == nil || p.usageRecorder == nil {
		return
	}
	p.usageRecorder.RecordUsage(ctx, attr, provider, model, usage)
}

func (p *EinoProvider) publishLiveUsage(attr domain.TokenUsageAttribution, provider, model string, usage domain.TokenUsage) {
	if p == nil || p.usageRecorder == nil {
		return
	}
	p.usageRecorder.PublishLiveUsage(attr, attr.CallID, provider, model, usage)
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
	globalAPIKey := firstNonEmpty(p.decryptSetting(saved["llm_api_key"]), os.Getenv("THINKTANK_LLM_API_KEY"))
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

	chatModel, err := p.cachedOpenAICompatibleModel(ctx, baseURL, apiKey, model, 120*time.Second)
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

	attr, _ := domain.TokenUsageAttributionFromContext(ctx)
	if strings.TrimSpace(attr.Source) == "" {
		attr.Source = "chat"
	}
	if strings.TrimSpace(attr.CallID) == "" {
		attr.CallID = domain.NewID("llm_")
	}
	estInput := EstimateMessagesInputTokens(systemPrompt, messages)

	if strings.EqualFold(provider, "mock") {
		return p.streamMock(ctx, systemPrompt, messages, attr, estInput), nil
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
		return p.streamChatGeminiNative(ctx, provider, baseURL, apiKey, model, systemPrompt, messages, attr, estInput)
	}

	chatModel, err := p.cachedOpenAICompatibleModel(ctx, baseURL, apiKey, model, 120*time.Second)
	if err != nil {
		return nil, fmt.Errorf("init eino chat model: %w", err)
	}

	einoMsgs := buildEinoMessages(systemPrompt, messages)

	// Retry transient upstream failures with exponential backoff before streaming begins.
	attempts := 0
	var reader *schema.StreamReader[*schema.Message]
	err = retryTransient(ctx, func() error {
		attempts++
		r, openErr := chatModel.Stream(ctx, einoMsgs)
		if openErr != nil {
			return openErr
		}
		reader = r
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("eino stream chat: %w", err)
	}

	if estInput > 0 {
		p.publishLiveUsage(attr, provider, model, NormalizeTokenUsage(estInput, 0, estInput, true))
	}

	out := make(chan domain.LLMChunk, 32)
	go func() {
		defer close(out)
		defer func() {
			if reader != nil {
				reader.Close()
			}
		}()
		var fullText strings.Builder
		var outTokens TokenEstimator
		var lastUsage *domain.TokenUsage
		lastLivePush := time.Now()
		recorded := false
		maxAttempts := 1 + llmMaxTransientRetries
		if attempts > maxAttempts {
			maxAttempts = attempts
		}

		commitUsage := func() *domain.TokenUsage {
			if recorded {
				return lastUsage
			}
			recorded = true
			var final domain.TokenUsage
			if lastUsage != nil && lastUsage.TotalTokens > 0 {
				final = *lastUsage
			} else {
				estOut := outTokens.Estimate()
				if estInput == 0 && estOut == 0 {
					return nil
				}
				final = NormalizeTokenUsage(estInput, estOut, 0, true)
			}
			p.recordUsage(ctx, attr, provider, model, final)
			return &final
		}

		for {
			msg, err := reader.Recv()
			if errors.Is(err, io.EOF) {
				finalUsage := commitUsage()
				sendLLMChunk(ctx, out, domain.LLMChunk{Done: true, Usage: finalUsage})
				return
			}
			if err != nil {
				// Retry transient stream failures only before any output has been emitted to the
				// consumer (retrying mid-stream would duplicate already-streamed deltas).
				if fullText.Len() == 0 && lastUsage == nil && attempts < maxAttempts &&
					ctx.Err() == nil && isTransientLLMError(err) {
					reader.Close()
					reopened := false
					reopenErr := err
					for attempts < maxAttempts {
						attempts++
						if !sleepWithContext(ctx, retryDelayFor(attempts, reopenErr)) {
							reopenErr = ctx.Err()
							break
						}
						nr, openErr := chatModel.Stream(ctx, einoMsgs)
						if openErr == nil {
							reader = nr
							reopened = true
							break
						}
						reopenErr = openErr
						if !isTransientLLMError(openErr) {
							break
						}
					}
					if reopened {
						continue
					}
					err = reopenErr
				}
				if fullText.Len() > 0 || lastUsage != nil {
					commitUsage()
				}
				sendLLMChunk(ctx, out, domain.LLMChunk{Err: err})
				return
			}
			if msg != nil {
				if msg.ResponseMeta != nil && msg.ResponseMeta.Usage != nil {
					if u := TokenUsageFromEino(msg.ResponseMeta.Usage); u != nil {
						lastUsage = u
					}
				}
				if msg.Content != "" {
					fullText.WriteString(msg.Content)
					outTokens.Add(msg.Content)
					select {
					case out <- domain.LLMChunk{Delta: msg.Content}:
					case <-ctx.Done():
						commitUsage()
						sendLLMChunk(ctx, out, domain.LLMChunk{Err: ctx.Err()})
						return
					}
				}
				if time.Since(lastLivePush) >= 220*time.Millisecond {
					lastLivePush = time.Now()
					if lastUsage != nil {
						p.publishLiveUsage(attr, provider, model, *lastUsage)
					} else if estOut := outTokens.Estimate(); estInput > 0 || estOut > 0 {
						p.publishLiveUsage(attr, provider, model, NormalizeTokenUsage(estInput, estOut, 0, true))
					}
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

	attr, _ := domain.TokenUsageAttributionFromContext(ctx)
	if strings.TrimSpace(attr.Source) == "" {
		attr.Source = "internal"
	}
	if strings.TrimSpace(attr.CallID) == "" {
		attr.CallID = domain.NewID("llm_")
	}

	if shouldUseNativeGemini(provider, baseURL) {
		text, usage, err := p.completeOnceGeminiNative(ctx, baseURL, apiKey, model, systemPrompt, userPrompt)
		if err != nil {
			return "", err
		}
		if usage == nil {
			estIn := EstimateTextTokens(systemPrompt) + EstimateTextTokens(userPrompt) + 8
			estOut := EstimateTextTokens(text)
			u := NormalizeTokenUsage(estIn, estOut, 0, true)
			usage = &u
		}
		p.recordUsage(ctx, attr, provider, model, *usage)
		return text, nil
	}

	chatModel, err := p.cachedOpenAICompatibleModel(ctx, baseURL, apiKey, model, 60*time.Second)
	if err != nil {
		return "", err
	}

	msgs := []*schema.Message{
		schema.SystemMessage(systemPrompt),
		schema.UserMessage(userPrompt),
	}
	var resp *schema.Message
	if err := retryTransient(ctx, func() error {
		r, genErr := chatModel.Generate(ctx, msgs)
		if genErr != nil {
			return genErr
		}
		resp = r
		return nil
	}); err != nil {
		return "", err
	}
	text := strings.TrimSpace(resp.Content)
	var usage *domain.TokenUsage
	if resp.ResponseMeta != nil && resp.ResponseMeta.Usage != nil {
		usage = TokenUsageFromEino(resp.ResponseMeta.Usage)
	}
	if usage == nil {
		estIn := EstimateEinoMessagesInputTokens(msgs)
		estOut := EstimateTextTokens(text)
		u := NormalizeTokenUsage(estIn, estOut, 0, true)
		usage = &u
	}
	p.recordUsage(ctx, attr, provider, model, *usage)
	return text, nil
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
			content := truncateUTF8Runes(string(raw), 80000)
			if len([]rune(string(raw))) > 80000 {
				content += "\n...[已截断]"
			}
			return fmt.Sprintf("[附件 %s (%s)]\n%s", fp.Name, fp.MimeType, content)
		}
	}
	return fmt.Sprintf("[附件: %s (%s)]", fp.Name, fp.MimeType)
}

func (p *EinoProvider) streamMock(
	ctx context.Context,
	systemPrompt string,
	messages []domain.LLMMessage,
	attr domain.TokenUsageAttribution,
	estInput int64,
) <-chan domain.LLMChunk {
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

		if estInput > 0 {
			p.publishLiveUsage(attr, "mock", "mock", NormalizeTokenUsage(estInput, 0, estInput, true))
		}

		const mockChunkRunes = 2
		runes := []rune(b.String())
		var streamed strings.Builder
		for i := 0; i < len(runes); i += mockChunkRunes {
			end := i + mockChunkRunes
			if end > len(runes) {
				end = len(runes)
			}
			seg := string(runes[i:end])
			select {
			case <-ctx.Done():
				if streamed.Len() > 0 {
					u := NormalizeTokenUsage(estInput, EstimateTextTokens(streamed.String()), 0, true)
					p.recordUsage(ctx, attr, "mock", "mock", u)
				}
				sendLLMChunk(ctx, out, domain.LLMChunk{Err: ctx.Err()})
				return
			case out <- domain.LLMChunk{Delta: seg}:
				streamed.WriteString(seg)
				time.Sleep(5 * time.Millisecond)
			}
		}
		finalUsage := NormalizeTokenUsage(estInput, EstimateTextTokens(b.String()), 0, true)
		p.recordUsage(ctx, attr, "mock", "mock", finalUsage)
		sendLLMChunk(ctx, out, domain.LLMChunk{Done: true, Usage: &finalUsage})
	}()
	return out
}

// sendLLMChunk delivers a terminal/error chunk without ever blocking forever if the consumer
// has already stopped reading and canceled ctx.
func sendLLMChunk(ctx context.Context, out chan<- domain.LLMChunk, chunk domain.LLMChunk) bool {
	select {
	case out <- chunk:
		return true
	case <-ctx.Done():
		return false
	}
}

// truncateUTF8Runes truncates s to at most maxRunes runes on a valid UTF-8 boundary.
func truncateUTF8Runes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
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
