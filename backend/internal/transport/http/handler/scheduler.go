package handler

import (
	"net/http"

	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/gin-gonic/gin"
)

func registerScheduler(v1 *gin.RouterGroup, deps Dependencies) {
	if deps.ScheduledAgentSvc == nil {
		return
	}

	v1.GET("/scheduled-agents", func(c *gin.Context) {
		tasks, err := deps.ScheduledAgentSvc.ListTasks(c.Request.Context())
		if err != nil {
			writeServiceErr(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"items":       tasks,
			"running_ids": deps.ScheduledAgentSvc.RunningTaskIDs(),
		})
	})

	v1.POST("/scheduled-agents", func(c *gin.Context) {
		var in service.CreateScheduledTaskInput
		if err := c.ShouldBindJSON(&in); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		task, err := deps.ScheduledAgentSvc.CreateTask(c.Request.Context(), in)
		if err != nil {
			writeServiceErr(c, err)
			return
		}
		c.JSON(http.StatusCreated, task)
	})

	v1.POST("/scheduled-agents/ensure-sandbox-cleaner", func(c *gin.Context) {
		res, err := deps.ScheduledAgentSvc.EnsureSandboxCleanupScheduledAgent(c.Request.Context())
		if err != nil {
			writeServiceErr(c, err)
			return
		}
		c.JSON(http.StatusCreated, res)
	})

	v1.GET("/scheduled-agents/runs", func(c *gin.Context) {
		limit, ok := parseLimitParam(c, 40)
		if !ok {
			return
		}
		runs, err := deps.ScheduledAgentSvc.ListRuns(c.Request.Context(), c.Query("task_id"), limit)
		if err != nil {
			writeServiceErr(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"items": runs})
	})

	v1.PUT("/scheduled-agents/:id", func(c *gin.Context) {
		var in service.UpdateScheduledTaskInput
		if err := c.ShouldBindJSON(&in); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		task, err := deps.ScheduledAgentSvc.UpdateTask(c.Request.Context(), c.Param("id"), in)
		if err != nil {
			writeServiceErr(c, err)
			return
		}
		c.JSON(http.StatusOK, task)
	})

	v1.DELETE("/scheduled-agents/:id", func(c *gin.Context) {
		if err := deps.ScheduledAgentSvc.DeleteTask(c.Request.Context(), c.Param("id")); err != nil {
			writeServiceErr(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	})

	v1.POST("/scheduled-agents/:id/run", func(c *gin.Context) {
		task, run, err := deps.ScheduledAgentSvc.RunTaskNow(c.Request.Context(), c.Param("id"))
		if err != nil {
			writeServiceErr(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"task": task,
			"run":  run,
		})
	})

	v1.GET("/scheduled-agents/:id/runs", func(c *gin.Context) {
		limit, ok := parseLimitParam(c, 40)
		if !ok {
			return
		}
		runs, err := deps.ScheduledAgentSvc.ListRuns(c.Request.Context(), c.Param("id"), limit)
		if err != nil {
			writeServiceErr(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"items": runs})
	})
}
