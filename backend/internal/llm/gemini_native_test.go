package llm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/cloudwego/eino/schema"
)

func TestGeminiProviderPresets(t *testing.T) {
	native, ok := ProviderPresets["gemini"]
	if !ok {
		t.Fatalf("expected ProviderPresets[\"gemini\"] to exist")
	}
	if native.BaseURL != "https://generativelanguage.googleapis.com/v1beta" {
		t.Fatalf("unexpected gemini BaseURL: %q", native.BaseURL)
	}
	if native.DefaultModel != "gemini-4-hydrogen" {
		t.Fatalf("unexpected gemini DefaultModel: %q", native.DefaultModel)
	}

	compat, ok := ProviderPresets["gemini-openai"]
	if !ok {
		t.Fatalf("expected ProviderPresets[\"gemini-openai\"] to exist")
	}
	if compat.BaseURL != "https://generativelanguage.googleapis.com/v1beta/openai" {
		t.Fatalf("unexpected gemini-openai BaseURL: %q", compat.BaseURL)
	}
	if compat.DefaultModel != "gemini-4-hydrogen" {
		t.Fatalf("unexpected gemini-openai DefaultModel: %q", compat.DefaultModel)
	}
}

func TestShouldUseNativeGemini(t *testing.T) {
	cases := []struct {
		provider string
		baseURL  string
		want     bool
	}{
		{"gemini", "https://generativelanguage.googleapis.com/v1beta", true},
		{"gemini", "https://generativelanguage.googleapis.com", true},
		{"gemini", "https://my-gemini-proxy.example.com", true},
		{"gemini", "https://my-gemini-proxy.example.com/v1beta", true},
		{"gemini", "https://generativelanguage.googleapis.com/v1beta/openai", false},
		{"gemini", "https://generativelanguage.googleapis.com/v1beta/openai/", false},
		{"gemini", "https://my-relay.example.com/v1/chat/completions", false},
		{"gemini-openai", "https://generativelanguage.googleapis.com/v1beta/openai", false},
		{"gemini-openai", "https://oneapi.example.com/v1", false},
		{"gemini-openai", "https://generativelanguage.googleapis.com/v1beta", true},
		{"openai", "https://api.openai.com/v1", false},
		{"deepseek", "https://api.deepseek.com/v1", false},
		{"custom", "https://generativelanguage.googleapis.com/v1beta", true},
		{"custom", "https://generativelanguage.googleapis.com/v1beta/openai", false},
	}
	for _, tc := range cases {
		if got := shouldUseNativeGemini(tc.provider, tc.baseURL); got != tc.want {
			t.Errorf("shouldUseNativeGemini(%q, %q) = %v, want %v", tc.provider, tc.baseURL, got, tc.want)
		}
	}
}

func TestNormalizeOpenAIBaseURL(t *testing.T) {
	if got := normalizeOpenAIBaseURL("https://generativelanguage.googleapis.com/v1beta/openai/"); got != "https://generativelanguage.googleapis.com/v1beta/openai" {
		t.Fatalf("unexpected normalized URL: %q", got)
	}
	if got := normalizeOpenAIBaseURL("https://generativelanguage.googleapis.com/v1beta/openai/chat/completions"); got != "https://generativelanguage.googleapis.com/v1beta/openai" {
		t.Fatalf("unexpected normalized URL: %q", got)
	}
}

func TestBuildGeminiEndpointURL(t *testing.T) {
	cases := []struct {
		baseURL string
		model   string
		stream  bool
		want    string
	}{
		{
			baseURL: "https://generativelanguage.googleapis.com/v1beta",
			model:   "gemini-4-hydrogen",
			stream:  true,
			want:    "https://generativelanguage.googleapis.com/v1beta/models/gemini-4-hydrogen:streamGenerateContent?alt=sse",
		},
		{
			baseURL: "https://generativelanguage.googleapis.com",
			model:   "models/gemini-4-neon",
			stream:  false,
			want:    "https://generativelanguage.googleapis.com/v1beta/models/gemini-4-neon:generateContent",
		},
		{
			baseURL: "https://generativelanguage.googleapis.com/v1/",
			model:   "gemini-4-carbon",
			stream:  true,
			want:    "https://generativelanguage.googleapis.com/v1/models/gemini-4-carbon:streamGenerateContent?alt=sse",
		},
		{
			baseURL: "https://proxy.example.com/custom/v1beta",
			model:   "gemini-3.5-flash-lite",
			stream:  false,
			want:    "https://proxy.example.com/custom/v1beta/models/gemini-3.5-flash-lite:generateContent",
		},
		{
			baseURL: "https://proxy.example.com/v1beta/models",
			model:   "gemini-4-hydrogen",
			stream:  false,
			want:    "https://proxy.example.com/v1beta/models/gemini-4-hydrogen:generateContent",
		},
	}

	for _, tc := range cases {
		got, err := buildGeminiEndpointURL(tc.baseURL, tc.model, tc.stream)
		if err != nil {
			t.Fatalf("buildGeminiEndpointURL(%q, %q, %v) error: %v", tc.baseURL, tc.model, tc.stream, err)
		}
		if got != tc.want {
			t.Errorf("buildGeminiEndpointURL(%q, %q, %v) = %q, want %q", tc.baseURL, tc.model, tc.stream, got, tc.want)
		}
	}
}

func TestBuildGeminiRequestMultimodalAndRoleMerge(t *testing.T) {
	imgBytes := base64.StdEncoding.EncodeToString([]byte("fake-png"))
	pdfBytes := base64.StdEncoding.EncodeToString([]byte("%PDF-1.4"))
	txtBytes := base64.StdEncoding.EncodeToString([]byte("hello world"))

	req, err := buildGeminiRequest("你是资深顾问", []domain.LLMMessage{
		{Role: "system", Parts: []domain.Part{{Kind: "text", Text: "请用中文回答"}}},
		{Role: "user", Parts: []domain.Part{{Kind: "text", Text: "第一句"}}},
		{Role: "user", Parts: []domain.Part{
			{Kind: "text", Text: "请看图和文档"},
			{Kind: "file", File: &domain.FilePart{Name: "a.png", MimeType: "image/png", Bytes: imgBytes}},
			{Kind: "file", File: &domain.FilePart{Name: "b.pdf", MimeType: "application/pdf", Bytes: pdfBytes}},
			{Kind: "file", File: &domain.FilePart{Name: "c.txt", MimeType: "text/plain", Bytes: txtBytes}},
		}},
		{Role: "assistant", Parts: []domain.Part{{Kind: "text", Text: "收到"}}},
	})
	if err != nil {
		t.Fatalf("buildGeminiRequest failed: %v", err)
	}
	if req.SystemInstruction == nil || !strings.Contains(req.SystemInstruction.Parts[0].Text, "你是资深顾问") || !strings.Contains(req.SystemInstruction.Parts[0].Text, "请用中文回答") {
		t.Fatalf("unexpected systemInstruction: %+v", req.SystemInstruction)
	}
	if len(req.Contents) != 2 {
		t.Fatalf("expected 2 merged contents (user + model), got %d", len(req.Contents))
	}
	if req.Contents[0].Role != "user" || len(req.Contents[0].Parts) != 5 {
		t.Fatalf("unexpected user content: %+v", req.Contents[0])
	}
	if req.Contents[0].Parts[2].InlineData == nil || req.Contents[0].Parts[2].InlineData.MimeType != "image/png" {
		t.Fatalf("expected image inlineData part, got %+v", req.Contents[0].Parts[2])
	}
	if req.Contents[0].Parts[3].InlineData == nil || req.Contents[0].Parts[3].InlineData.MimeType != "application/pdf" {
		t.Fatalf("expected pdf inlineData part, got %+v", req.Contents[0].Parts[3])
	}
	if !strings.Contains(req.Contents[0].Parts[4].Text, "hello world") {
		t.Fatalf("expected decoded text file part, got %+v", req.Contents[0].Parts[4])
	}
	if req.Contents[1].Role != "model" || req.Contents[1].Parts[0].Text != "收到" {
		t.Fatalf("unexpected model content: %+v", req.Contents[1])
	}
}

func TestExtractGeminiResponseSkipsThoughtsAndExtractsToolCalls(t *testing.T) {
	resp := &geminiGenerateResponse{}
	raw := `{
		"candidates": [{
			"content": {
				"parts": [
					{"text": "internal chain of thought", "thought": true},
					{"text": "最终回答"},
					{"functionCall": {"name": "read_file", "args": {"path": "README.md"}}, "thoughtSignature": "sig-123"}
				]
			}
		}]
	}`
	if err := json.Unmarshal([]byte(raw), resp); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	msg, err := extractGeminiResponseMessage(resp)
	if err != nil {
		t.Fatalf("extractGeminiResponseMessage failed: %v", err)
	}
	if msg.Content != "最终回答" {
		t.Fatalf("expected only non-thought text, got %q", msg.Content)
	}
	if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].Function.Name != "read_file" {
		t.Fatalf("unexpected tool calls: %+v", msg.ToolCalls)
	}
	sigs, _ := msg.Extra[geminiThoughtSigExtraKey].(map[string]string)
	if sigs[msg.ToolCalls[0].ID] != "sig-123" {
		t.Fatalf("expected thought signature sig-123, got %+v", sigs)
	}
}

func TestExtractGeminiUsageMetadataIncludesThoughts(t *testing.T) {
	raw := `{
		"candidates": [{
			"content": {
				"parts": [{"text": "结论如下"}]
			},
			"finishReason": "STOP"
		}],
		"usageMetadata": {
			"promptTokenCount": 320,
			"candidatesTokenCount": 80,
			"thoughtsTokenCount": 40,
			"totalTokenCount": 440
		}
	}`
	var resp geminiGenerateResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	u := extractGeminiTokenUsage(&resp)
	if u == nil {
		t.Fatalf("expected non-nil usage")
	}
	if u.InputTokens != 320 || u.OutputTokens != 120 || u.TotalTokens != 440 || u.Estimated {
		t.Fatalf("unexpected gemini usage: %+v", *u)
	}
	msg, err := extractGeminiResponseMessage(&resp)
	if err != nil || msg == nil || msg.ResponseMeta == nil || msg.ResponseMeta.Usage == nil {
		t.Fatalf("expected ResponseMeta.Usage on extracted message, got msg=%+v err=%v", msg, err)
	}
	if msg.ResponseMeta.Usage.PromptTokens != 320 || msg.ResponseMeta.Usage.CompletionTokens != 120 || msg.ResponseMeta.Usage.TotalTokens != 440 {
		t.Fatalf("unexpected schema.TokenUsage: %+v", msg.ResponseMeta.Usage)
	}
}

func TestGeminiNativeAndOpenAICompatRoundTrip(t *testing.T) {
	const nativeKey = "AIza-test-native-key"
	const compatKey = "AIza-test-openai-compat-key"

	nativeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != nativeKey {
			http.Error(w, `{"error":{"code":401,"message":"bad api key","status":"UNAUTHENTICATED"}}`, http.StatusUnauthorized)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/v1beta/models/gemini-4-hydrogen:streamGenerateContent"):
			if r.URL.Query().Get("alt") != "sse" {
				http.Error(w, "missing alt=sse", http.StatusBadRequest)
				return
			}
			var req geminiGenerateRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if req.SystemInstruction == nil || !strings.Contains(req.SystemInstruction.Parts[0].Text, "Gemini 专家") {
				http.Error(w, "missing system instruction", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"隐式思考\",\"thought\":true}]}}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"你好，\"}]}}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"我是原生 Gemini\"}]}}]}\n\n"))

		case strings.HasSuffix(r.URL.Path, "/v1beta/models/gemini-4-hydrogen:generateContent"):
			var req geminiGenerateRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.Header().Set("Content-Type", "application/json")
			if len(req.Tools) > 0 {
				_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"functionCall":{"name":"get_weather","args":{"city":"Beijing"}}}]}}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"原生摘要结果"}]}}]}`))

		default:
			http.Error(w, "unexpected path: "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer nativeSrv.Close()

	compatSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+compatKey {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/v1beta/openai/chat/completions" {
			http.Error(w, "unexpected path: "+r.URL.Path, http.StatusNotFound)
			return
		}
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Model != "gemini-4-neon" {
			http.Error(w, "unexpected model: "+body.Model, http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		chunk := map[string]any{
			"id":      "chatcmpl-gemini",
			"object":  "chat.completion.chunk",
			"created": time.Now().Unix(),
			"model":   body.Model,
			"choices": []map[string]any{
				{
					"index": 0,
					"delta": map[string]any{
						"role":    "assistant",
						"content": "来自 Gemini OpenAI 兼容层",
					},
				},
			},
		}
		b, _ := json.Marshal(chunk)
		_, _ = w.Write([]byte("data: " + string(b) + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer compatSrv.Close()

	db, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "llm.db"), false)
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	settingRepo := repository.NewSettingRepo(db)
	ctx := context.Background()
	if err := settingRepo.SetMany(ctx, map[string]string{
		"llm_provider": "gemini",
		"llm_base_url": nativeSrv.URL + "/v1beta",
		"llm_api_key":  nativeKey,
		"llm_model":    "",
	}); err != nil {
		t.Fatalf("SetMany: %v", err)
	}

	provider := NewEinoProvider(settingRepo)

	// 1. Global native Gemini streaming (model defaults from preset to gemini-4-hydrogen)
	ch, err := provider.StreamChat(ctx, domain.LLMConfig{}, "你是 Gemini 专家", []domain.LLMMessage{
		{Role: "user", Parts: []domain.Part{{Kind: "text", Text: "自我介绍"}}},
	})
	if err != nil {
		t.Fatalf("StreamChat native gemini failed: %v", err)
	}
	var got strings.Builder
	for chunk := range ch {
		if chunk.Err != nil {
			t.Fatalf("stream chunk error: %v", chunk.Err)
		}
		got.WriteString(chunk.Delta)
	}
	if got.String() != "你好，我是原生 Gemini" {
		t.Fatalf("unexpected native stream text: %q", got.String())
	}

	// 2. Global native Gemini non-streaming CompleteOnce (for memory/summary)
	summary, err := provider.CompleteOnce(ctx, "总结助手", "总结这段话")
	if err != nil {
		t.Fatalf("CompleteOnce native gemini failed: %v", err)
	}
	if summary != "原生摘要结果" {
		t.Fatalf("unexpected summary: %q", summary)
	}

	// 3. ToolCallingChatModel over native Gemini
	tools := []*schema.ToolInfo{
		{
			Name: "get_weather",
			Desc: "Get weather for a city",
			ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
				"city": {Type: schema.String, Desc: "City name", Required: true},
			}),
		},
	}
	cm, provName, err := provider.NewToolCallingModel(ctx, domain.LLMConfig{}, tools)
	if err != nil {
		t.Fatalf("NewToolCallingModel failed: %v", err)
	}
	if provName != "gemini" || cm == nil {
		t.Fatalf("unexpected tool calling model: provider=%q cm=%v", provName, cm)
	}
	toolResp, err := cm.Generate(ctx, []*schema.Message{schema.UserMessage("北京天气怎么样？")})
	if err != nil {
		t.Fatalf("cm.Generate failed: %v", err)
	}
	if len(toolResp.ToolCalls) != 1 || toolResp.ToolCalls[0].Function.Name != "get_weather" {
		t.Fatalf("expected get_weather tool call, got %+v", toolResp.ToolCalls)
	}

	// Stream via ToolCallingChatModel
	sr, err := cm.Stream(ctx, []*schema.Message{
		schema.SystemMessage("你是 Gemini 专家"),
		schema.UserMessage("流式测试"),
	})
	if err != nil {
		t.Fatalf("cm.Stream failed: %v", err)
	}
	defer sr.Close()
	var streamGot strings.Builder
	for {
		m, recvErr := sr.Recv()
		if recvErr == io.EOF {
			break
		}
		if recvErr != nil {
			t.Fatalf("sr.Recv failed: %v", recvErr)
		}
		streamGot.WriteString(m.Content)
	}
	if streamGot.String() != "你好，我是原生 Gemini" {
		t.Fatalf("unexpected cm.Stream text: %q", streamGot.String())
	}

	// 4. Per-agent Gemini OpenAI-compatible override
	compatCh, err := provider.StreamChat(ctx, domain.LLMConfig{
		Provider: "gemini-openai",
		BaseURL:  compatSrv.URL + "/v1beta/openai/",
		APIKey:   compatKey,
		Model:    "gemini-4-neon",
	}, "你是助手", []domain.LLMMessage{
		{Role: "user", Parts: []domain.Part{{Kind: "text", Text: "测试兼容层"}}},
	})
	if err != nil {
		t.Fatalf("StreamChat gemini-openai failed: %v", err)
	}
	var compatGot strings.Builder
	for chunk := range compatCh {
		if chunk.Err != nil {
			t.Fatalf("compat chunk error: %v", chunk.Err)
		}
		compatGot.WriteString(chunk.Delta)
	}
	if compatGot.String() != "来自 Gemini OpenAI 兼容层" {
		t.Fatalf("unexpected gemini-openai reply: %q", compatGot.String())
	}
}
