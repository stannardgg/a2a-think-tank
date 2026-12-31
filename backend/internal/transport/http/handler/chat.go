package handler

import (
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/gin-gonic/gin"
	"net/http"
	"strings"
)

func registerChat(v1 *gin.RouterGroup, deps Dependencies) {
	// Conversations & Messages
	if deps.ChatSvc != nil {
		v1.GET("/conversations", func(c *gin.Context) {
			convs, err := deps.ChatSvc.ListConversations(c.Request.Context())
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusOK, gin.H{"items": convs})
		})

		v1.POST("/conversations", func(c *gin.Context) {
			var in service.CreateGroupInput
			if err := c.ShouldBindJSON(&in); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
			conv, err := deps.ChatSvc.CreateGroupConversation(c.Request.Context(), in)
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusCreated, conv)
		})

		v1.PATCH("/conversations/:id", func(c *gin.Context) {
			var in service.UpdateGroupInput
			if err := c.ShouldBindJSON(&in); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
			conv, err := deps.ChatSvc.UpdateConversation(c.Request.Context(), c.Param("id"), in)
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusOK, conv)
		})

		v1.DELETE("/conversations/:id", func(c *gin.Context) {
			if err := deps.ChatSvc.DeleteConversation(c.Request.Context(), c.Param("id")); err != nil {
				writeServiceErr(c, err)
				return
			}
			c.Status(http.StatusNoContent)
		})

		v1.POST("/conversations/:id/branch", func(c *gin.Context) {
			var in service.BranchConversationInput
			if err := c.ShouldBindJSON(&in); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
			conv, err := deps.ChatSvc.BranchConversation(c.Request.Context(), c.Param("id"), in)
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusCreated, conv)
		})

		v1.POST("/conversations/direct", func(c *gin.Context) {
			var body struct {
				AgentID string `json:"agent_id"`
			}
			if err := c.ShouldBindJSON(&body); err != nil || strings.TrimSpace(body.AgentID) == "" {
				c.JSON(http.StatusBadRequest, gin.H{"error": "agent_id is required"})
				return
			}
			conv, err := deps.ChatSvc.GetOrCreateDirectConversation(c.Request.Context(), body.AgentID)
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusOK, conv)
		})

		v1.GET("/conversations/:id/runs", func(c *gin.Context) {
			limit, ok := parseLimitParam(c, defaultRunsLimit)
			if !ok {
				return
			}
			runs, err := deps.ChatSvc.ListTaskRuns(c.Request.Context(), c.Param("id"), limit)
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusOK, gin.H{"items": runs})
		})

		v1.GET("/conversations/:id/checkpoints", func(c *gin.Context) {
			items, err := deps.ChatSvc.ListActiveCheckpoints(c.Request.Context(), c.Param("id"))
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			if items == nil {
				items = []domain.TaskCheckpoint{}
			}
			c.JSON(http.StatusOK, gin.H{"items": items})
		})

		v1.GET("/messages/search", func(c *gin.Context) {
			q := strings.TrimSpace(c.Query("q"))
			if q == "" {
				c.JSON(http.StatusOK, gin.H{"items": []domain.MessageSearchHit{}, "total": 0})
				return
			}
			limit, offset, ok := parsePaginationParams(c, 30)
			if !ok {
				return
			}
			convID := strings.TrimSpace(c.Query("conversation_id"))
			hits, total, err := deps.ChatSvc.SearchMessages(c.Request.Context(), q, convID, limit, offset)
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusOK, gin.H{
				"items": hits,
				"total": total,
			})
		})

		v1.GET("/conversations/:id/messages", func(c *gin.Context) {
			limit, offset, ok := parsePaginationParams(c, defaultMessagesLimit)
			if !ok {
				return
			}
			aroundID := strings.TrimSpace(c.Query("around_message_id"))
			beforeID := strings.TrimSpace(c.Query("before_id"))
			afterID := strings.TrimSpace(c.Query("after_id"))
			latestRaw := strings.TrimSpace(strings.ToLower(c.Query("latest")))
			latest := latestRaw == "1" || latestRaw == "true"
			if latestRaw != "" && latestRaw != "0" && latestRaw != "false" && !latest {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid latest: must be true or false"})
				return
			}

			modeCount := 0
			if aroundID != "" {
				modeCount++
			}
			if beforeID != "" {
				modeCount++
			}
			if afterID != "" {
				modeCount++
			}
			if latest {
				modeCount++
			}
			if modeCount > 1 {
				c.JSON(http.StatusBadRequest, gin.H{"error": "latest, before_id, after_id, and around_message_id are mutually exclusive"})
				return
			}

			page, err := deps.ChatSvc.ListMessagesPage(c.Request.Context(), c.Param("id"), service.MessagePageQuery{
				Limit:           limit,
				Offset:          offset,
				Latest:          latest,
				BeforeID:        beforeID,
				AfterID:         afterID,
				AroundMessageID: aroundID,
			})
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusOK, page)
		})

		v1.POST("/conversations/:id/messages", func(c *gin.Context) {
			var body struct {
				Text            string   `json:"text"`
				AttachmentIDs   []string `json:"attachment_ids"`
				MentionAgentIDs []string `json:"mention_agent_ids"`
			}
			if err := c.ShouldBindJSON(&body); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
			if !validateMessageText(c, body.Text) {
				return
			}
			res, err := deps.ChatSvc.SendMessage(c.Request.Context(), c.Param("id"), body.Text, body.AttachmentIDs, body.MentionAgentIDs)
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusAccepted, res)
		})

		v1.POST("/tasks/:taskRunId/cancel", func(c *gin.Context) {
			if err := deps.ChatSvc.CancelTask(c.Request.Context(), c.Param("taskRunId")); err != nil {
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusOK, gin.H{"status": "canceled"})
		})

		v1.POST("/conversations/:id/cancel-all", func(c *gin.Context) {
			if err := deps.ChatSvc.CancelAllInConversation(c.Request.Context(), c.Param("id")); err != nil {
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusOK, gin.H{"status": "canceled"})
		})

		v1.DELETE("/conversations/:id/messages", func(c *gin.Context) {
			conv, err := deps.ChatSvc.ClearConversationContext(c.Request.Context(), c.Param("id"))
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusOK, conv)
		})

	}
}
