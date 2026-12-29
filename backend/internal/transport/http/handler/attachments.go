package handler

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/gin-gonic/gin"
)

const (
	// maxAttachmentUploadBytes bounds the whole multipart upload request (file + part headers).
	maxAttachmentUploadBytes = service.MaxAttachmentSizeBytes + 1<<20
	// attachmentCacheControl lets the native client cache immutable attachment bytes.
	attachmentCacheControl = "private, max-age=86400, immutable"
)

func registerAttachments(v1 *gin.RouterGroup, deps Dependencies) {
	// Multimodal Attachments
	if deps.FileSvc != nil {
		v1.POST("/attachments", func(c *gin.Context) {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxAttachmentUploadBytes)
			mediaType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
			if err != nil || !strings.HasPrefix(strings.ToLower(mediaType), "multipart/") {
				c.JSON(http.StatusBadRequest, gin.H{"error": "multipart/form-data request required"})
				return
			}
			reader, err := c.Request.MultipartReader()
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}

			// Stream the "file" part straight into storage instead of buffering the whole upload in memory.
			for {
				part, nextErr := reader.NextPart()
				if errors.Is(nextErr, io.EOF) {
					c.JSON(http.StatusBadRequest, gin.H{"error": "file field is required"})
					return
				}
				if nextErr != nil {
					var maxErr *http.MaxBytesError
					if errors.As(nextErr, &maxErr) {
						c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "文件超过 20MB 上限"})
						return
					}
					c.JSON(http.StatusBadRequest, gin.H{"error": nextErr.Error()})
					return
				}
				if part.FormName() != "file" {
					_ = part.Close()
					continue
				}
				att, uploadErr := deps.FileSvc.Upload(c.Request.Context(), part.FileName(), part.Header.Get("Content-Type"), part)
				_ = part.Close()
				if uploadErr != nil {
					var maxErr *http.MaxBytesError
					if errors.As(uploadErr, &maxErr) {
						c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "文件超过 20MB 上限"})
						return
					}
					writeServiceErr(c, uploadErr)
					return
				}
				c.JSON(http.StatusCreated, att)
				return
			}
		})

		v1.GET("/attachments/:id/content", func(c *gin.Context) {
			att, rc, err := deps.FileSvc.OpenContent(c.Request.Context(), c.Param("id"))
			if err != nil {
				writeServiceErr(c, err)
				return
			}
			defer rc.Close()

			etag := attachmentETag(att)
			c.Header("ETag", etag)
			c.Header("Cache-Control", attachmentCacheControl)
			c.Header("X-Content-Type-Options", "nosniff")
			c.Header("Content-Disposition", safeContentDisposition(att.FileName, att.MimeType))
			c.Header("Content-Type", att.MimeType)

			if matchesETag(c.GetHeader("If-None-Match"), etag) {
				c.Status(http.StatusNotModified)
				return
			}

			seeker, ok := rc.(io.ReadSeeker)
			if !ok {
				c.Status(http.StatusOK)
				_, _ = io.Copy(c.Writer, rc)
				return
			}
			// ServeContent handles Range / If-Modified-Since / conditional requests for us.
			http.ServeContent(c.Writer, c.Request, att.FileName, att.CreatedAt.UTC(), seeker)
		})
	}
}

// attachmentETag derives a strong validator from the stored SHA-256 (falling back to metadata).
func attachmentETag(att *domain.Attachment) string {
	if att.SHA256 != "" {
		return `"` + att.SHA256 + `"`
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%d", att.ID, att.SizeBytes, att.CreatedAt.UnixNano())))
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

func matchesETag(header, etag string) bool {
	if strings.TrimSpace(header) == "" {
		return false
	}
	for _, candidate := range strings.Split(header, ",") {
		c := strings.TrimSpace(candidate)
		if c == "*" || c == etag || strings.TrimPrefix(c, "W/") == etag {
			return true
		}
	}
	return false
}
