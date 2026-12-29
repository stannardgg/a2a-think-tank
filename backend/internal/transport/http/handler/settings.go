package handler

import (
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/gin-gonic/gin"
	"net/http"
	"strings"
)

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
				SummaryThreshold:     32,
				SummaryCharThreshold: 48000,
				KeepRecentWindow:     12,
			}
			if deps.MemorySvc != nil {
				policy = deps.MemorySvc.EffectiveContextPolicy(c.Request.Context())
			}
			c.JSON(http.StatusOK, gin.H{
				"llm_provider":               m["llm_provider"],
				"llm_base_url":               m["llm_base_url"],
				"llm_model":                  m["llm_model"],
				"has_api_key":                hasKey,
				"context_summary_threshold":  policy.SummaryThreshold,
				"context_char_threshold":     policy.SummaryCharThreshold,
				"context_keep_recent_window": policy.KeepRecentWindow,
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
				"context_summary_threshold":  true,
				"context_char_threshold":     true,
				"context_keep_recent_window": true,
			}
			filtered := make(map[string]string)
			for k, v := range body {
				if allowed[k] {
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
