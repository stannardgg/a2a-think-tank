package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/a2a-think-tank/backend/internal/domain"
	einoModel "github.com/cloudwego/eino/components/model"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var geminiVersionSuffixRe = regexp.MustCompile(`/v[0-9]+(?:alpha|beta)?$`)

const geminiThoughtSigExtraKey = "gemini_thought_signatures"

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

// geminiHTTPTransport is shared across all Gemini requests so TCP/TLS connections and
// idle connection goroutines are reused instead of leaking a fresh pool per call.
var geminiHTTPTransport = func() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 60 * time.Second
	return transport
}()

func newGeminiHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Transport: geminiHTTPTransport,
		Timeout:   timeout,
	}
}

func (p *EinoProvider) streamChatGeminiNative(
	ctx context.Context,
	provider, baseURL, apiKey, model, systemPrompt string,
	messages []domain.LLMMessage,
	attr domain.TokenUsageAttribution,
	estInput int64,
) (<-chan domain.LLMChunk, error) {
	endpoint, err := buildGeminiEndpointURL(baseURL, model, true)
	if err != nil {
		return nil, err
	}
	payload, err := buildGeminiRequest(systemPrompt, messages)
	if err != nil {
		return nil, err
	}
	return p.streamGeminiPayload(ctx, endpoint, apiKey, provider, model, payload, attr, estInput)
}

func (p *EinoProvider) streamGeminiPayload(
	ctx context.Context,
	endpoint, apiKey, provider, model string,
	payload *geminiGenerateRequest,
	attr domain.TokenUsageAttribution,
	estInput int64,
) (<-chan domain.LLMChunk, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal gemini request: %w", err)
	}

	// Retry transient upstream failures (429/5xx/529/connection resets) before the stream starts.
	var resp *http.Response
	if err := retryTransient(ctx, func() error {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if reqErr != nil {
			return fmt.Errorf("build gemini request: %w", reqErr)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		req.Header.Set("x-goog-api-key", apiKey)

		// Rely on ctx cancellation + ResponseHeaderTimeout so long streams are never cut off prematurely.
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

	if estInput > 0 {
		p.publishLiveUsage(attr, provider, model, NormalizeTokenUsage(estInput, 0, estInput, true))
	}

	out := make(chan domain.LLMChunk, 32)
	go func() {
		defer close(out)
		defer resp.Body.Close()

		reader := bufio.NewReader(resp.Body)
		var dataLines []string
		var fullText strings.Builder
		var outTokens TokenEstimator
		var lastUsage *domain.TokenUsage
		lastLivePush := time.Now()
		recorded := false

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
				sendLLMChunk(ctx, out, domain.LLMChunk{Err: fmt.Errorf("decode gemini stream chunk: %w", err)})
				return false
			}
			if u := extractGeminiTokenUsage(&chunkResp); u != nil {
				lastUsage = u
			}
			delta, err := extractGeminiResponseText(&chunkResp)
			if err != nil {
				sendLLMChunk(ctx, out, domain.LLMChunk{Err: err})
				return false
			}
			if delta != "" {
				fullText.WriteString(delta)
				outTokens.Add(delta)
				select {
				case out <- domain.LLMChunk{Delta: delta}:
				case <-ctx.Done():
					commitUsage()
					sendLLMChunk(ctx, out, domain.LLMChunk{Err: ctx.Err()})
					return false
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
					finalUsage := commitUsage()
					sendLLMChunk(ctx, out, domain.LLMChunk{Done: true, Usage: finalUsage})
					return
				}
				if ctx.Err() != nil {
					if fullText.Len() > 0 || lastUsage != nil {
						commitUsage()
					}
					sendLLMChunk(ctx, out, domain.LLMChunk{Err: ctx.Err()})
					return
				}
				if fullText.Len() > 0 || lastUsage != nil {
					commitUsage()
				}
				sendLLMChunk(ctx, out, domain.LLMChunk{Err: fmt.Errorf("read gemini stream: %w", readErr)})
				return
			}
		}
	}()

	return out, nil
}

func (p *EinoProvider) completeOnceGeminiNative(ctx context.Context, baseURL, apiKey, model, systemPrompt, userPrompt string) (string, *domain.TokenUsage, error) {
	endpoint, err := buildGeminiEndpointURL(baseURL, model, false)
	if err != nil {
		return "", nil, err
	}
	payload, err := buildGeminiRequest(systemPrompt, []domain.LLMMessage{
		{
			Role:  "user",
			Parts: []domain.Part{{Kind: "text", Text: userPrompt}},
		},
	})
	if err != nil {
		return "", nil, err
	}
	genResp, err := doGeminiGenerate(ctx, endpoint, apiKey, payload)
	if err != nil {
		return "", nil, err
	}
	text, err := extractGeminiResponseText(genResp)
	if err != nil {
		return "", nil, err
	}
	return strings.TrimSpace(text), extractGeminiTokenUsage(genResp), nil
}

func doGeminiGenerate(ctx context.Context, endpoint, apiKey string, payload *geminiGenerateRequest) (*geminiGenerateResponse, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal gemini request: %w", err)
	}

	var genResp *geminiGenerateResponse
	if err := retryTransient(ctx, func() error {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if reqErr != nil {
			return fmt.Errorf("build gemini request: %w", reqErr)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("x-goog-api-key", apiKey)

		resp, doErr := newGeminiHTTPClient(60 * time.Second).Do(req)
		if doErr != nil {
			return fmt.Errorf("gemini generate request: %w", doErr)
		}
		defer resp.Body.Close()

		respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
		if readErr != nil {
			return fmt.Errorf("read gemini response: %w", readErr)
		}
		if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusBadRequest {
			return formatGeminiHTTPError(resp.StatusCode, respBody)
		}

		var parsed geminiGenerateResponse
		if err := json.Unmarshal(respBody, &parsed); err != nil {
			return fmt.Errorf("decode gemini response: %w", err)
		}
		genResp = &parsed
		return nil
	}); err != nil {
		return nil, err
	}
	return genResp, nil
}

var _ einoModel.ToolCallingChatModel = (*geminiNativeChatModel)(nil)
