package handler

import (
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/harness"
	"github.com/a2a-think-tank/backend/internal/obs"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/security"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/a2a-think-tank/backend/internal/ws"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Dependencies bundles services injected into the HTTP transport layer.
type Dependencies struct {
	DB                *gorm.DB
	Hub               *ws.Hub
	AgentSvc          *service.AgentService
	ChatSvc           *service.ChatService
	FileSvc           *service.FileService
	MemorySvc         *service.MemoryService
	HarnessRunner     *harness.Runner
	QAGovernance      *service.QAGovernanceService
	StorageGCSvc      *service.StorageGCService
	ScheduledAgentSvc *service.ScheduledAgentService
	TokenUsageSvc     *service.TokenUsageService
	GlobalSkillSvc    *service.GlobalSkillService
	ConclusionCardSvc *service.ConclusionCardService
	ReplaySvc         *service.ConversationReplayService
	CatalogSvc        *service.CatalogService
	SettingRepo       *repository.SettingRepo
	SecretBox         *security.SecretBox
	AuthToken         string
	Debug             bool
	Version           string
}

// NewRouter constructs the Gin engine with all domain APIs registered.
func NewRouter(deps Dependencies) *gin.Engine {
	if !deps.Debug {
		gin.SetMode(gin.ReleaseMode)
	}

	r := gin.New()
	r.Use(requestContextMiddleware(), gin.Recovery(), corsMiddleware(), bodyLimitMiddleware(defaultJSONBodyLimit))

	v1 := r.Group("/api/v1")
	v1.Use(authMiddleware(deps.AuthToken))

	registerHealth(v1, deps)
	registerAgent(v1, deps)
	registerChat(v1, deps)
	registerAttachments(v1, deps)
	registerMemory(v1, deps)
	registerHarness(v1, deps)
	registerQA(v1, deps)
	registerStorageGC(v1, deps)
	registerScheduler(v1, deps)
	registerUsage(v1, deps)
	registerSkills(v1, deps)
	registerSettings(v1, deps)
	registerConclusionCards(v1, deps)
	registerCatalog(v1, deps)

	return r
}

// writeServiceErr maps domain.AppError kinds onto stable HTTP status codes.
// Internal errors are logged with correlation context and never expose their cause to clients.
func writeServiceErr(c *gin.Context, err error) {
	if err == nil {
		return
	}
	kind, ok := domain.AppErrorKind(err)
	if !ok {
		if errors.Is(err, repository.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "resource not found"})
			return
		}
		obs.Logger(c.Request.Context()).Error("unhandled service error",
			"error", err.Error(),
			"method", c.Request.Method,
			"path", c.Request.URL.Path,
		)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error"})
		return
	}
	appErr, _ := domain.AsAppError(err)
	if kind == domain.ErrorKindInternal {
		cause := ""
		if appErr != nil && appErr.Err != nil {
			cause = appErr.Err.Error()
		} else if appErr != nil {
			cause = appErr.Message
		}
		obs.Logger(c.Request.Context()).Error("internal service error",
			"error", cause,
			"method", c.Request.Method,
			"path", c.Request.URL.Path,
		)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error"})
		return
	}
	msg := "request failed"
	if appErr != nil {
		msg = appErr.Error()
	}
	c.JSON(kind.HTTPStatus(), gin.H{"error": msg})
}

// defaultJSONBodyLimit bounds JSON API request bodies; attachment uploads enforce their own
// (larger) streaming limit inside the attachments handler.
const defaultJSONBodyLimit = 8 << 20

// bodyLimitMiddleware wraps non-multipart request bodies with http.MaxBytesReader so oversized
// payloads cannot exhaust memory before binding/validation runs.
func bodyLimitMiddleware(limit int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Body != nil && !strings.HasPrefix(strings.ToLower(c.GetHeader("Content-Type")), "multipart/") {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		}
		c.Next()
	}
}

// requestContextMiddleware assigns a request correlation ID, stores it on the request context
// for downstream slog records, and emits one structured access log line per request.
func requestContextMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		rid := strings.TrimSpace(c.GetHeader("X-Request-ID"))
		if rid == "" {
			rid = domain.NewID("req_")
		}
		ctx := obs.WithRequestID(c.Request.Context(), rid)
		c.Request = c.Request.WithContext(ctx)
		c.Header("X-Request-ID", rid)
		start := time.Now()
		c.Next()
		obs.Logger(ctx).Info("http request",
			"method", c.Request.Method,
			"path", c.Request.URL.Path,
			"status", c.Writer.Status(),
			"latency_ms", time.Since(start).Milliseconds(),
			"client_ip", c.ClientIP(),
		)
	}
}

// sanitizedLogFormatter logs request paths without query strings so credentials such as ?token= never hit logs.
func sanitizedLogFormatter(p gin.LogFormatterParams) string {
	path := p.Path
	if idx := strings.IndexByte(path, '?'); idx >= 0 {
		path = path[:idx]
	}
	return fmt.Sprintf("[GIN] %v | %3d | %13v | %15s | %-7s %#v\n%s",
		p.TimeStamp.Format("2006/01/02 - 15:04:05"),
		p.StatusCode,
		p.Latency,
		p.ClientIP,
		p.Method,
		path,
		p.ErrorMessage,
	)
}

// isInlineSafeMime reports whether a MIME type may be rendered inline without same-origin script execution risk.
func isInlineSafeMime(m string) bool {
	lm := strings.ToLower(strings.TrimSpace(m))
	if strings.HasPrefix(lm, "audio/") {
		return true
	}
	switch lm {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "application/pdf",
		"text/plain", "text/markdown", "text/csv":
		return true
	}
	return false
}

// safeContentDisposition builds an escaped Content-Disposition header, forcing download for active content types.
func safeContentDisposition(fileName, mimeType string) string {
	disposition := "inline"
	if !isInlineSafeMime(mimeType) {
		disposition = "attachment"
	}
	if cd := mime.FormatMediaType(disposition, map[string]string{"filename": fileName}); cd != "" {
		return cd
	}
	return disposition
}

func corsMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		origin := strings.TrimSpace(c.GetHeader("Origin"))
		if origin != "" {
			if !isAllowedLoopbackOrigin(origin) {
				c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "cross-origin request blocked"})
				return
			}
			c.Header("Access-Control-Allow-Origin", origin)
			c.Header("Vary", "Origin")
			c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			c.Header("Access-Control-Allow-Headers", "Content-Type, Authorization, X-ThinkTank-Token")
		}
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}
