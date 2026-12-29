package handler

import (
	"github.com/gin-gonic/gin"
	"net/http"
	"time"
)

func registerHealth(v1 *gin.RouterGroup, deps Dependencies) {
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
}
