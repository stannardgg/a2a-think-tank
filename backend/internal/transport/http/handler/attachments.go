package handler

import (
	"github.com/gin-gonic/gin"
	"io"
	"net/http"
)

func registerAttachments(v1 *gin.RouterGroup, deps Dependencies) {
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
				writeServiceErr(c, err)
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
			c.Header("Content-Disposition", safeContentDisposition(att.FileName, att.MimeType))
			c.Header("Content-Type", att.MimeType)
			c.Status(http.StatusOK)
			_, _ = io.Copy(c.Writer, rc)
		})
	}
}
