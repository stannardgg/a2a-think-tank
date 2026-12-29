package handler

import (
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/gin-gonic/gin"
	"net/http"
)

func registerMemory(v1 *gin.RouterGroup, deps Dependencies) {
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
				writeServiceErr(c, err)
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
				writeServiceErr(c, err)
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
