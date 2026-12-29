package http

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/harness"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/a2a-think-tank/backend/internal/ws"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Dependencies bundles services injected into the HTTP transport layer.
type Dependencies struct {
	DB            *gorm.DB
	Hub           *ws.Hub
	AgentSvc      *service.AgentService
	ChatSvc       *service.ChatService
	FileSvc       *service.FileService
	MemorySvc     *service.MemoryService
	HarnessRunner *harness.Runner
	QAGovernance  *service.QAGovernanceService
	SettingRepo   *repository.SettingRepo
	AuthToken     string
	Debug         bool
	Version       string
}

// NewRouter constructs the Gin engine with Phase 0 & Phase 1 APIs.
func NewRouter(deps Dependencies) *gin.Engine {
	if !deps.Debug {
		gin.SetMode(gin.ReleaseMode)
	}

	r := gin.New()
	r.Use(gin.Logger(), gin.Recovery(), corsMiddleware())

	v1 := r.Group("/api/v1")
	v1.Use(authMiddleware(deps.AuthToken))
	{
		v1.GET("/health", func(c *gin.Context) {
			dbStatus := "ok"
			if deps.DB != nil {
				sqlDB, err := deps.DB.DB()
				if err != nil || sqlDB.Ping() != nil {
					dbStatus = "error"
				}
			}
			c.JSON(http.StatusOK, gin.H{
				"status":    "ok",
				"service":   "a2a-think-tank",
				"version":   deps.Version,
				"database":  dbStatus,
				"timestamp": time.Now().UTC().Format(time.RFC3339),
			})
		})

		v1.GET("/ws", func(c *gin.Context) {
			deps.Hub.ServeHTTP(c.Writer, c.Request)
		})

		// Agent CRUD
		if deps.AgentSvc != nil {
			v1.GET("/agents", func(c *gin.Context) {
				var tPtr *domain.AgentType
				if v := c.Query("type"); v != "" {
					t := domain.AgentType(v)
					tPtr = &t
				}
				var sPtr *domain.AgentStatus
				if v := c.Query("status"); v != "" {
					st := domain.AgentStatus(v)
					sPtr = &st
				}
				agents, err := deps.AgentSvc.List(c.Request.Context(), tPtr, sPtr)
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}
				c.JSON(http.StatusOK, gin.H{"items": agents})
			})

			v1.POST("/agents", func(c *gin.Context) {
				var in service.CreateAgentInput
				if err := c.ShouldBindJSON(&in); err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
					return
				}
				agent, err := deps.AgentSvc.Create(c.Request.Context(), in)
				if err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
					return
				}
				c.JSON(http.StatusCreated, agent)
			})

			v1.POST("/agents/discover", func(c *gin.Context) {
				var body struct {
					EndpointURL string `json:"endpoint_url"`
					AuthHeader  string `json:"auth_header"`
				}
				if err := c.ShouldBindJSON(&body); err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
					return
				}
				res, err := deps.AgentSvc.DiscoverRemote(c.Request.Context(), body.EndpointURL, body.AuthHeader)
				if err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
					return
				}
				c.JSON(http.StatusOK, res)
			})

			v1.POST("/agents/:id/refresh-card", func(c *gin.Context) {
				agent, err := deps.AgentSvc.RefreshRemoteCard(c.Request.Context(), c.Param("id"))
				if err != nil {
					writeServiceErr(c, err)
					return
				}
				c.JSON(http.StatusOK, agent)
			})

			v1.GET("/agents/:id", func(c *gin.Context) {
				agent, err := deps.AgentSvc.GetByID(c.Request.Context(), c.Param("id"))
				if err != nil {
					writeServiceErr(c, err)
					return
				}
				c.JSON(http.StatusOK, agent)
			})

			v1.PUT("/agents/:id", func(c *gin.Context) {
				var in service.UpdateAgentInput
				if err := c.ShouldBindJSON(&in); err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
					return
				}
				agent, err := deps.AgentSvc.Update(c.Request.Context(), c.Param("id"), in)
				if err != nil {
					writeServiceErr(c, err)
					return
				}
				c.JSON(http.StatusOK, agent)
			})

			v1.DELETE("/agents/:id", func(c *gin.Context) {
				if err := deps.AgentSvc.Delete(c.Request.Context(), c.Param("id")); err != nil {
					writeServiceErr(c, err)
					return
				}
				c.Status(http.StatusNoContent)
			})
		}

		// Conversations & Messages
		if deps.ChatSvc != nil {
			v1.GET("/conversations", func(c *gin.Context) {
				convs, err := deps.ChatSvc.ListConversations(c.Request.Context())
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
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

			v1.GET("/conversations/:id/messages", func(c *gin.Context) {
				limit, offset, ok := parsePaginationParams(c, defaultMessagesLimit)
				if !ok {
					return
				}
				msgs, err := deps.ChatSvc.ListMessages(c.Request.Context(), c.Param("id"), limit, offset)
				if err != nil {
					writeServiceErr(c, err)
					return
				}
				c.JSON(http.StatusOK, gin.H{"items": msgs})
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
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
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

			if deps.MemorySvc != nil {
				v1.POST("/conversations/:id/compact", func(c *gin.Context) {
					res, err := deps.MemorySvc.ForceCompactContext(c.Request.Context(), c.Param("id"))
					if err != nil {
						writeServiceErr(c, err)
						return
					}
					c.JSON(http.StatusOK, res)
				})

				v1.DELETE("/conversations/:id/summary", func(c *gin.Context) {
					conv, err := deps.MemorySvc.ClearRollingSummary(c.Request.Context(), c.Param("id"))
					if err != nil {
						writeServiceErr(c, err)
						return
					}
					c.JSON(http.StatusOK, conv)
				})
			}
		}

		// Multimodal Attachments
		if deps.FileSvc != nil {
			v1.POST("/attachments", func(c *gin.Context) {
				fh, err := c.FormFile("file")
				if err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": "file field is required"})
					return
				}
				f, err := fh.Open()
				if err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
					return
				}
				defer f.Close()

				mimeType := fh.Header.Get("Content-Type")
				att, err := deps.FileSvc.Upload(c.Request.Context(), fh.Filename, mimeType, f)
				if err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
					return
				}
				c.JSON(http.StatusCreated, att)
			})

			v1.GET("/attachments/:id/content", func(c *gin.Context) {
				att, rc, err := deps.FileSvc.OpenContent(c.Request.Context(), c.Param("id"))
				if err != nil {
					writeServiceErr(c, err)
					return
				}
				defer rc.Close()
				c.Header("X-Content-Type-Options", "nosniff")
				c.Header("Content-Disposition", fmt.Sprintf(`inline; filename="%s"`, att.FileName))
				c.Header("Content-Type", att.MimeType)
				c.Status(http.StatusOK)
				_, _ = io.Copy(c.Writer, rc)
			})
		}

		// Long-Term Memory CRUD
		if deps.MemorySvc != nil {
			v1.GET("/memories", func(c *gin.Context) {
				var scopePtr *domain.MemoryScope
				if v := c.Query("scope"); v != "" {
					sc := domain.MemoryScope(v)
					scopePtr = &sc
				}
				var agentPtr *string
				if v := c.Query("agent_id"); v != "" {
					agentPtr = &v
				}
				limit, ok := parseLimitParam(c, defaultMemoriesLimit)
				if !ok {
					return
				}
				items, err := deps.MemorySvc.List(c.Request.Context(), scopePtr, agentPtr, c.Query("q"), limit)
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}
				c.JSON(http.StatusOK, gin.H{"items": items})
			})

			v1.POST("/memories", func(c *gin.Context) {
				var in service.CreateMemoryInput
				if err := c.ShouldBindJSON(&in); err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
					return
				}
				mem, err := deps.MemorySvc.Create(c.Request.Context(), in)
				if err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
					return
				}
				c.JSON(http.StatusCreated, mem)
			})

			v1.PUT("/memories/:id", func(c *gin.Context) {
				var in service.UpdateMemoryInput
				if err := c.ShouldBindJSON(&in); err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
					return
				}
				mem, err := deps.MemorySvc.Update(c.Request.Context(), c.Param("id"), in)
				if err != nil {
					writeServiceErr(c, err)
					return
				}
				c.JSON(http.StatusOK, mem)
			})

			v1.DELETE("/memories/:id", func(c *gin.Context) {
				if err := deps.MemorySvc.Delete(c.Request.Context(), c.Param("id")); err != nil {
					writeServiceErr(c, err)
					return
				}
				c.Status(http.StatusNoContent)
			})
		}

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
					c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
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
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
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

		if deps.AgentSvc != nil {
			v1.POST("/harness/preset-agent", func(c *gin.Context) {
				agent, err := deps.AgentSvc.CreateMacOperatorPreset(c.Request.Context())
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}
				c.JSON(http.StatusCreated, agent)
			})

			v1.GET("/presets/qa-suite", func(c *gin.Context) {
				c.JSON(http.StatusOK, gin.H{"items": service.ListQAPresets()})
			})

			v1.POST("/presets/qa-suite", func(c *gin.Context) {
				var opts service.EnsureQASuiteOptions
				if c.Request.Body != nil && c.Request.ContentLength != 0 {
					if err := c.ShouldBindJSON(&opts); err != nil {
						c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
						return
					}
				}
				res, err := deps.AgentSvc.EnsureQATestingSuite(c.Request.Context(), deps.ChatSvc, opts)
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}
				c.JSON(http.StatusCreated, res)
			})
		}

		// QA Governance: Execution Isolation, Evidence Chain & Safety Boundaries (Scope Whitelist + 5xx Circuit Breaker)
		if deps.QAGovernance != nil {
			v1.GET("/qa/guardrails", func(c *gin.Context) {
				policy := deps.QAGovernance.GetGuardrailPolicy(c.Request.Context())
				c.JSON(http.StatusOK, policy)
			})

			v1.PUT("/qa/guardrails", func(c *gin.Context) {
				var in domain.QAGuardrailPolicy
				if err := c.ShouldBindJSON(&in); err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
					return
				}
				updated, err := deps.QAGovernance.UpdateGuardrailPolicy(c.Request.Context(), in)
				if err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
					return
				}
				c.JSON(http.StatusOK, updated)
			})

			v1.POST("/qa/scope/check", func(c *gin.Context) {
				var body struct {
					URL string `json:"url"`
				}
				if err := c.ShouldBindJSON(&body); err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
					return
				}
				err := deps.QAGovernance.ValidateScopeURL(c.Request.Context(), body.URL)
				if err != nil {
					c.JSON(http.StatusOK, gin.H{
						"allowed": false,
						"url":     body.URL,
						"reason":  err.Error(),
					})
					return
				}
				c.JSON(http.StatusOK, gin.H{
					"allowed": true,
					"url":     body.URL,
					"reason":  "命中已授权 Scope 白名单",
				})
			})

			v1.GET("/qa/runs", func(c *gin.Context) {
				limit, ok := parseLimitParam(c, defaultQARunsLimit)
				if !ok {
					return
				}
				items, err := deps.QAGovernance.ListRuns(c.Request.Context(), c.Query("conversation_id"), limit)
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}
				c.JSON(http.StatusOK, gin.H{"items": items})
			})

			v1.POST("/qa/runs", func(c *gin.Context) {
				var req harness.StagedQAPlanRequest
				if err := c.ShouldBindJSON(&req); err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
					return
				}
				run, err := deps.QAGovernance.RunStagedQAPlan(c.Request.Context(), req, nil, nil, nil)
				if err != nil && run == nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
					return
				}
				c.JSON(http.StatusCreated, run)
			})

			v1.GET("/qa/runs/:id", func(c *gin.Context) {
				run, err := deps.QAGovernance.GetRun(c.Request.Context(), c.Param("id"))
				if err != nil {
					writeServiceErr(c, err)
					return
				}
				c.JSON(http.StatusOK, run)
			})

			v1.POST("/qa/runs/:id/abort", func(c *gin.Context) {
				var body struct {
					Reason string `json:"reason"`
				}
				_ = c.ShouldBindJSON(&body)
				st, err := deps.QAGovernance.AbortRun(c.Request.Context(), c.Param("id"), body.Reason)
				if err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
					return
				}
				c.JSON(http.StatusOK, gin.H{
					"status":          "aborted_circuit_breaker",
					"circuit_breaker": st,
				})
			})
		}

		// Settings (LLM provider configuration)
		if deps.SettingRepo != nil {
			v1.GET("/settings", func(c *gin.Context) {
				m, err := deps.SettingRepo.GetAll(c.Request.Context())
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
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
						if k == "llm_api_key" && strings.TrimSpace(v) == "" {
							continue
						}
						filtered[k] = strings.TrimSpace(v)
					}
				}
				if err := deps.SettingRepo.SetMany(c.Request.Context(), filtered); err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}
				c.JSON(http.StatusOK, gin.H{"status": "ok"})
			})
		}
	}

	return r
}

func writeServiceErr(c *gin.Context, err error) {
	if errors.Is(err, repository.ErrNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
}

func corsMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		origin := strings.TrimSpace(c.GetHeader("Origin"))
		if origin != "" {
			if !isAllowedLoopbackOrigin(origin) {
				c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "cross-origin request blocked"})
				return
			}
			c.Header("Access-Control-Allow-Origin", origin)
			c.Header("Vary", "Origin")
			c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			c.Header("Access-Control-Allow-Headers", "Content-Type, Authorization, X-ThinkTank-Token")
		}
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}
