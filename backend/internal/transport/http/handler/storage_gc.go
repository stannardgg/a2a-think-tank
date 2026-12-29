package handler

import (
	"errors"
	"io"
	"net/http"

	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/gin-gonic/gin"
)

func registerStorageGC(v1 *gin.RouterGroup, deps Dependencies) {
	if deps.StorageGCSvc == nil {
		return
	}

	v1.GET("/storage/gc/status", func(c *gin.Context) {
		status := deps.StorageGCSvc.Status(c.Request.Context())
		c.JSON(http.StatusOK, status)
	})

	v1.GET("/storage/gc/policy", func(c *gin.Context) {
		policy := deps.StorageGCSvc.GetPolicy(c.Request.Context())
		c.JSON(http.StatusOK, policy)
	})

	v1.PUT("/storage/gc/policy", func(c *gin.Context) {
		var in service.StorageGCPolicy
		if err := c.ShouldBindJSON(&in); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		updated, err := deps.StorageGCSvc.UpdatePolicy(c.Request.Context(), in)
		if err != nil {
			writeServiceErr(c, err)
			return
		}
		c.JSON(http.StatusOK, updated)
	})

	v1.POST("/storage/gc/run", func(c *gin.Context) {
		var req service.StorageGCRunRequest
		if c.Request.Body != nil && c.Request.ContentLength != 0 {
			if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
		}
		stats, usage, err := deps.StorageGCSvc.RunNow(c.Request.Context(), req)
		if err != nil {
			writeServiceErr(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"stats": stats,
			"usage": usage,
		})
	})
}
