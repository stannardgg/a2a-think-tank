package handler

import (
	"errors"
	"io"
	"net/http"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/gin-gonic/gin"
)

func registerCatalog(v1 *gin.RouterGroup, deps Dependencies) {
	if deps.CatalogSvc == nil {
		return
	}

	v1.GET("/catalog/sources", func(c *gin.Context) {
		sources, err := deps.CatalogSvc.ListSources(c.Request.Context(), c.Query("workspace_id"))
		if err != nil {
			writeServiceErr(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"items": sources})
	})

	v1.POST("/catalog/sources", func(c *gin.Context) {
		var in service.CreateCatalogSourceInput
		if err := c.ShouldBindJSON(&in); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		src, err := deps.CatalogSvc.CreateSource(c.Request.Context(), in)
		if err != nil {
			writeServiceErr(c, err)
			return
		}
		c.JSON(http.StatusCreated, src)
	})

	v1.DELETE("/catalog/sources/:id", func(c *gin.Context) {
		if err := deps.CatalogSvc.DeleteSource(c.Request.Context(), c.Param("id")); err != nil {
			writeServiceErr(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	})

	v1.POST("/catalog/sources/:id/sync", func(c *gin.Context) {
		res, err := deps.CatalogSvc.SyncSource(c.Request.Context(), c.Param("id"))
		if err != nil {
			writeServiceErr(c, err)
			return
		}
		c.JSON(http.StatusOK, res)
	})

	v1.GET("/catalog/entries", func(c *gin.Context) {
		limit, ok := parseLimitParam(c, 100)
		if !ok {
			return
		}
		entries, err := deps.CatalogSvc.ListEntries(c.Request.Context(), domain.CatalogEntryFilter{
			WorkspaceID: c.Query("workspace_id"),
			Q:           c.Query("q"),
			Category:    c.Query("category"),
			Tag:         c.Query("tag"),
			TrustLevel:  c.Query("trust_level"),
			Health:      c.Query("health"),
			SourceID:    c.Query("source_id"),
			Limit:       limit,
		})
		if err != nil {
			writeServiceErr(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"items": entries})
	})

	v1.POST("/catalog/entries/:id/probe", func(c *gin.Context) {
		var in service.ProbeEntryInput
		if !bindOptionalJSON(c, &in) {
			return
		}
		res, err := deps.CatalogSvc.ProbeEntry(c.Request.Context(), c.Param("id"), in)
		if err != nil {
			writeServiceErr(c, err)
			return
		}
		c.JSON(http.StatusOK, res)
	})

	v1.POST("/catalog/entries/:id/install", func(c *gin.Context) {
		var in service.InstallEntryInput
		if !bindOptionalJSON(c, &in) {
			return
		}
		res, err := deps.CatalogSvc.InstallEntry(c.Request.Context(), c.Param("id"), in)
		if err != nil {
			writeServiceErr(c, err)
			return
		}
		status := http.StatusCreated
		if res.Reused {
			status = http.StatusOK
		}
		c.JSON(status, res)
	})

	v1.POST("/catalog/quick-connect", func(c *gin.Context) {
		var in service.QuickConnectInput
		if err := c.ShouldBindJSON(&in); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		res, err := deps.CatalogSvc.QuickConnect(c.Request.Context(), in)
		if err != nil {
			writeServiceErr(c, err)
			return
		}
		status := http.StatusCreated
		if res.Reused {
			status = http.StatusOK
		}
		c.JSON(status, res)
	})

	v1.POST("/agents/:id/publish-catalog", func(c *gin.Context) {
		var in service.PublishCatalogInput
		if !bindOptionalJSON(c, &in) {
			return
		}
		res, err := deps.CatalogSvc.PublishAgentToCatalog(c.Request.Context(), c.Param("id"), in)
		if err != nil {
			writeServiceErr(c, err)
			return
		}
		c.JSON(http.StatusCreated, res)
	})
}

// bindOptionalJSON decodes a JSON body into dst, treating an empty body as valid.
// It writes a 400 response and returns false when the body is present but malformed.
func bindOptionalJSON(c *gin.Context, dst any) bool {
	if err := c.ShouldBindJSON(dst); err != nil && !errors.Is(err, io.EOF) {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return false
	}
	return true
}
