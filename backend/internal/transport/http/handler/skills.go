package handler

import (
	"errors"
	"io"
	"net/http"
	"os"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/gin-gonic/gin"
)

func buildGlobalSkillsPayload(svc *service.GlobalSkillService, skillsDir string, items []domain.GlobalSkill) gin.H {
	agDir := service.DefaultAntigravitySkillsDir()
	agAvailable := false
	if agDir != "" {
		if info, err := os.Stat(agDir); err == nil && info.IsDir() {
			agAvailable = true
		}
	}
	if items == nil {
		items = []domain.GlobalSkill{}
	}
	return gin.H{
		"skills_dir":            skillsDir,
		"default_skills_dir":    svc.DefaultDir(),
		"antigravity_skills_dir": agDir,
		"antigravity_available": agAvailable,
		"count":                 len(items),
		"items":                 items,
	}
}

func registerSkills(v1 *gin.RouterGroup, deps Dependencies) {
	if deps.GlobalSkillSvc == nil {
		return
	}

	v1.GET("/skills", func(c *gin.Context) {
		ctx := c.Request.Context()
		items, err := deps.GlobalSkillSvc.List(ctx)
		if err != nil {
			writeServiceErr(c, err)
			return
		}
		c.JSON(http.StatusOK, buildGlobalSkillsPayload(deps.GlobalSkillSvc, deps.GlobalSkillSvc.EffectiveDir(ctx), items))
	})

	v1.GET("/skills/:id", func(c *gin.Context) {
		detail, err := deps.GlobalSkillSvc.GetDetail(c.Request.Context(), c.Param("id"))
		if err != nil {
			writeServiceErr(c, err)
			return
		}
		c.JSON(http.StatusOK, detail)
	})

	v1.POST("/skills/refresh", func(c *gin.Context) {
		ctx := c.Request.Context()
		items, err := deps.GlobalSkillSvc.Refresh(ctx)
		if err != nil {
			writeServiceErr(c, err)
			return
		}
		c.JSON(http.StatusOK, buildGlobalSkillsPayload(deps.GlobalSkillSvc, deps.GlobalSkillSvc.EffectiveDir(ctx), items))
	})

	v1.PUT("/skills/config", func(c *gin.Context) {
		var body struct {
			SkillsDir string `json:"skills_dir"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		ctx := c.Request.Context()
		updatedDir, err := deps.GlobalSkillSvc.SetDir(ctx, body.SkillsDir)
		if err != nil {
			writeServiceErr(c, err)
			return
		}
		items, err := deps.GlobalSkillSvc.List(ctx)
		if err != nil {
			writeServiceErr(c, err)
			return
		}
		c.JSON(http.StatusOK, buildGlobalSkillsPayload(deps.GlobalSkillSvc, updatedDir, items))
	})

	v1.POST("/skills/sync", func(c *gin.Context) {
		var body struct {
			SourceDir string   `json:"source_dir"`
			Overwrite bool     `json:"overwrite"`
			Exclude   []string `json:"exclude"`
		}
		if c.Request.Body != nil && c.Request.ContentLength != 0 {
			if err := c.ShouldBindJSON(&body); err != nil && !errors.Is(err, io.EOF) {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
		}
		ctx := c.Request.Context()
		res, err := deps.GlobalSkillSvc.SyncFromDirectory(ctx, body.SourceDir, body.Overwrite, body.Exclude)
		if err != nil {
			writeServiceErr(c, err)
			return
		}
		items, err := deps.GlobalSkillSvc.List(ctx)
		if err != nil {
			writeServiceErr(c, err)
			return
		}
		payload := buildGlobalSkillsPayload(deps.GlobalSkillSvc, deps.GlobalSkillSvc.EffectiveDir(ctx), items)
		payload["result"] = res
		c.JSON(http.StatusOK, payload)
	})
}
