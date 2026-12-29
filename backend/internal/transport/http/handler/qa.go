package handler

import (
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/harness"
	"github.com/gin-gonic/gin"
	"net/http"
)

func registerQA(v1 *gin.RouterGroup, deps Dependencies) {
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
				writeServiceErr(c, err)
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
				writeServiceErr(c, err)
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
			// Multi-stage QA plans run for minutes: create the run record and execute it in
			// the background, responding 202 Accepted with the run_id immediately. Clients poll
			// GET /qa/runs/:id (or watch qa.governance WebSocket events) for progress.
			run, err := deps.QAGovernance.RunStagedQAPlanAsync(req)
			if err != nil && run == nil {
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusAccepted, gin.H{
				"run_id": run.ID,
				"status": run.Status,
				"run":    run,
			})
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
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusOK, gin.H{
				"status":          "aborted_circuit_breaker",
				"circuit_breaker": st,
			})
		})
	}
}
