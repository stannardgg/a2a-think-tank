package handler

import (
	"github.com/gin-gonic/gin"
	"net/http"
)

func registerUsage(v1 *gin.RouterGroup, deps Dependencies) {
	// Token Usage Analytics (Per-Conversation & Daily Consumption)
	if deps.TokenUsageSvc != nil {
		v1.GET("/usage/overview", func(c *gin.Context) {
			days, ok := parseDaysParam(c, defaultUsageDays)
			if !ok {
				return
			}
			overview, err := deps.TokenUsageSvc.GetOverview(c.Request.Context(), days)
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusOK, overview)
		})

		v1.GET("/usage/daily", func(c *gin.Context) {
			days, ok := parseDaysParam(c, defaultUsageDays)
			if !ok {
				return
			}
			daily, today, err := deps.TokenUsageSvc.ListDailyStats(c.Request.Context(), days)
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusOK, gin.H{
				"today": today,
				"items": daily,
			})
		})

		v1.GET("/usage/conversations/:id", func(c *gin.Context) {
			convID := c.Param("id")
			if !ensureConversationExists(c, deps.ChatSvc, convID) {
				return
			}
			stats, err := deps.TokenUsageSvc.GetConversationStats(c.Request.Context(), convID)
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusOK, stats)
		})

		v1.GET("/usage/records", func(c *gin.Context) {
			limit, ok := parseLimitParam(c, defaultRunsLimit)
			if !ok {
				return
			}
			items, err := deps.TokenUsageSvc.ListRecords(c.Request.Context(), c.Query("conversation_id"), limit)
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusOK, gin.H{"items": items})
		})
	}
}
