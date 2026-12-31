package handler

import (
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/gin-gonic/gin"
	"net/http"
	"strconv"
	"strings"
)

// contextSettingBounds maps context-window settings to their inclusive [min, max] ranges.
var contextSettingBounds = map[string][2]int{
	"context_max_tokens":         {domain.MinContextMaxTokens, domain.MaxContextMaxTokens},
	"context_summary_threshold":  {4, 1000},
	"context_char_threshold":     {2000, domain.MaxContextMaxTokens},
	"context_keep_recent_window": {2, 400},
}

func registerSettings(v1 *gin.RouterGroup, deps Dependencies) {
	// Settings (LLM provider configuration)
	if deps.SettingRepo != nil {
		v1.GET("/settings", func(c *gin.Context) {
			m, err := deps.SettingRepo.GetAll(c.Request.Context())
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			hasKey := m["llm_api_key"] != ""
			policy := service.ContextPolicy{
				MaxContextTokens:     domain.DefaultContextMaxTokens,
				SummaryThreshold:     160,
				SummaryCharThreshold: 500000,
				KeepRecentWindow:     40,
			}
			if deps.MemorySvc != nil {
				policy = deps.MemorySvc.EffectiveContextPolicy(c.Request.Context())
			}
			agentWaitTimeoutSec := domain.DefaultAgentWaitTimeoutSec
			if raw := strings.TrimSpace(m["agent_wait_timeout_sec"]); raw != "" {
				if parsed, convErr := strconv.Atoi(raw); convErr == nil {
					if parsed < domain.MinAgentWaitTimeoutSec {
						parsed = domain.MinAgentWaitTimeoutSec
					}
					if parsed > domain.MaxAgentWaitTimeoutSec {
						parsed = domain.MaxAgentWaitTimeoutSec
					}
					agentWaitTimeoutSec = parsed
				}
			}
			c.JSON(http.StatusOK, gin.H{
				"llm_provider":               m["llm_provider"],
				"llm_base_url":               m["llm_base_url"],
				"llm_model":                  m["llm_model"],
				"has_api_key":                hasKey,
				"context_max_tokens":         policy.MaxContextTokens,
				"context_summary_threshold":  policy.SummaryThreshold,
				"context_char_threshold":     policy.SummaryCharThreshold,
				"context_keep_recent_window": policy.KeepRecentWindow,
				"agent_wait_timeout_sec":     agentWaitTimeoutSec,
			})
		})

		v1.PUT("/settings", func(c *gin.Context) {
			var body map[string]string
			if err := c.ShouldBindJSON(&body); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
			allowed := map[string]bool{
				"llm_provider":               true,
				"llm_base_url":               true,
				"llm_api_key":                true,
				"llm_model":                  true,
				"context_max_tokens":         true,
				"context_summary_threshold":  true,
				"context_char_threshold":     true,
				"context_keep_recent_window": true,
				"agent_wait_timeout_sec":     true,
			}
			filtered := make(map[string]string)
			for k, v := range body {
				if allowed[k] {
					// Context window fields accept integers and are clamped to their valid ranges.
					if bounds, isCtx := contextSettingBounds[k]; isCtx {
						lo, hi := bounds[0], bounds[1]
						parsed, convErr := strconv.Atoi(strings.TrimSpace(v))
						if convErr != nil {
							c.JSON(http.StatusBadRequest, gin.H{"error": k + " must be an integer"})
							return
						}
						if parsed < lo {
							parsed = lo
						}
						if parsed > hi {
							parsed = hi
						}
						filtered[k] = strconv.Itoa(parsed)
						continue
					}
					if k == "agent_wait_timeout_sec" {
						parsed, convErr := strconv.Atoi(strings.TrimSpace(v))
						if convErr != nil {
							c.JSON(http.StatusBadRequest, gin.H{"error": "agent_wait_timeout_sec must be an integer"})
							return
						}
						if parsed < domain.MinAgentWaitTimeoutSec {
							parsed = domain.MinAgentWaitTimeoutSec
						}
						if parsed > domain.MaxAgentWaitTimeoutSec {
							parsed = domain.MaxAgentWaitTimeoutSec
						}
						filtered[k] = strconv.Itoa(parsed)
						continue
					}
					// Avoid clearing existing API key if UI leaves password box blank.
					if k == "llm_api_key" {
						trimmed := strings.TrimSpace(v)
						if trimmed == "" {
							continue
						}
						if deps.SecretBox != nil {
							enc, encErr := deps.SecretBox.EncryptSecret(trimmed)
							if encErr != nil {
								c.JSON(http.StatusInternalServerError, gin.H{"error": "encrypt setting failed"})
								return
							}
							filtered[k] = enc
							continue
						}
						filtered[k] = trimmed
						continue
					}
					filtered[k] = strings.TrimSpace(v)
				}
			}
			if err := deps.SettingRepo.SetMany(c.Request.Context(), filtered); err != nil {
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})
	}
}
