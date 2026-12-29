package handler

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

func registerHealth(v1 *gin.RouterGroup, deps Dependencies) {
	v1.GET("/health", func(c *gin.Context) {
		dbStatus := "ok"
		if deps.DB != nil {
			if sqlDB, err := deps.DB.DB(); err != nil {
				dbStatus = "error"
			} else {
				pingCtx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
				if sqlDB.PingContext(pingCtx) != nil {
					dbStatus = "error"
				}
				cancel()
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
}
