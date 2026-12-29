package handler

import (
	"github.com/a2a-think-tank/backend/internal/harness"
	"github.com/gin-gonic/gin"
	"net/http"
	"os"
	"strings"
)

func registerHarness(v1 *gin.RouterGroup, deps Dependencies) {
	// Harness (Local macOS Laptop Operation Engine)
	if deps.HarnessRunner != nil {
		v1.GET("/harness/status", func(c *gin.Context) {
			homeDir, _ := os.UserHomeDir()
			c.JSON(http.StatusOK, gin.H{
				"permissions":         harness.CheckMacPermissions(),
				"default_working_dir": homeDir,
				"tools":               deps.HarnessRunner.Registry().Catalog(),
			})
		})

		v1.GET("/harness/approvals", func(c *gin.Context) {
			items := deps.HarnessRunner.Approvals().ListPending(c.Query("conversation_id"))
			c.JSON(http.StatusOK, gin.H{"items": items})
		})

		v1.POST("/harness/approvals/:id", func(c *gin.Context) {
			var body struct {
				Decision string `json:"decision"`
				Reason   string `json:"reason"`
			}
			if err := c.ShouldBindJSON(&body); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
			info, err := deps.HarnessRunner.Approvals().Resolve(
				c.Param("id"),
				harness.ApprovalDecision(strings.TrimSpace(body.Decision)),
				body.Reason,
			)
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusOK, gin.H{
				"status":   "resolved",
				"approval": info,
				"decision": body.Decision,
			})
		})

		v1.GET("/harness/executions", func(c *gin.Context) {
			limit, ok := parseLimitParam(c, defaultExecutionsLimit)
			if !ok {
				return
			}
			items, err := deps.HarnessRunner.ListExecutions(c.Request.Context(), c.Query("conversation_id"), limit)
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusOK, gin.H{"items": items})
		})

		v1.GET("/conversations/:id/harness-mode", func(c *gin.Context) {
			convID := c.Param("id")
			if !ensureConversationExists(c, deps.ChatSvc, convID) {
				return
			}
			c.JSON(http.StatusOK, gin.H{
				"conversation_id":      convID,
				"session_auto_approve": deps.HarnessRunner.Approvals().IsSessionAutoApprove(convID),
			})
		})

		v1.PUT("/conversations/:id/harness-mode", func(c *gin.Context) {
			convID := c.Param("id")
			if !ensureConversationExists(c, deps.ChatSvc, convID) {
				return
			}
			var body struct {
				SessionAutoApprove bool `json:"session_auto_approve"`
			}
			if err := c.ShouldBindJSON(&body); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
			deps.HarnessRunner.Approvals().SetSessionAutoApprove(convID, body.SessionAutoApprove)
			c.JSON(http.StatusOK, gin.H{
				"conversation_id":      convID,
				"session_auto_approve": body.SessionAutoApprove,
			})
		})
	}
}
