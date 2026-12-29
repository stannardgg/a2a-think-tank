package handler

import (
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/gin-gonic/gin"
	"net/http"
)

func registerAgent(v1 *gin.RouterGroup, deps Dependencies) {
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
				writeServiceErr(c, err)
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
				writeServiceErr(c, err)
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
				writeServiceErr(c, err)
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

	if deps.AgentSvc != nil {
		v1.POST("/harness/preset-agent", func(c *gin.Context) {
			agent, err := deps.AgentSvc.CreateMacOperatorPreset(c.Request.Context())
			if err != nil {
				writeServiceErr(c, err)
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
				writeServiceErr(c, err)
				return
			}
			c.JSON(http.StatusCreated, res)
		})
	}
}
