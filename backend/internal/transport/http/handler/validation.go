package handler

import (
	"crypto/subtle"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/gin-gonic/gin"
)

const (
	defaultMessagesLimit   = 100
	defaultRunsLimit       = 50
	defaultMemoriesLimit   = 100
	defaultExecutionsLimit = 50
	defaultQARunsLimit     = 30
	defaultUsageDays       = 30
	maxUsageDays           = 365
)

// parseDaysParam strictly validates an optional ?days= query parameter in [1, 365].
func parseDaysParam(c *gin.Context, defaultDays int) (int, bool) {
	raw, exists := c.GetQuery("days")
	if !exists {
		return defaultDays, true
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": fmt.Sprintf("invalid days: must be an integer between 1 and %d", maxUsageDays),
		})
		return 0, false
	}
	val, err := strconv.Atoi(trimmed)
	if err != nil || val < 1 || val > maxUsageDays {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": fmt.Sprintf("invalid days: must be an integer between 1 and %d", maxUsageDays),
		})
		return 0, false
	}
	return val, true
}

// parseLimitParam strictly validates an optional ?limit= query parameter.
// Valid values are integers in [1, domain.MaxPageLimit]. Invalid values respond with 400 Bad Request.
func parseLimitParam(c *gin.Context, defaultLimit int) (int, bool) {
	raw, exists := c.GetQuery("limit")
	if !exists {
		return defaultLimit, true
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": fmt.Sprintf("invalid limit: must be an integer between 1 and %d", domain.MaxPageLimit),
		})
		return 0, false
	}
	val, err := strconv.Atoi(trimmed)
	if err != nil || val < 1 || val > domain.MaxPageLimit {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": fmt.Sprintf("invalid limit: must be an integer between 1 and %d", domain.MaxPageLimit),
		})
		return 0, false
	}
	return val, true
}

// parseOffsetParam strictly validates an optional ?offset= query parameter.
// Valid values are non-negative integers (>= 0). Invalid values respond with 400 Bad Request.
func parseOffsetParam(c *gin.Context) (int, bool) {
	raw, exists := c.GetQuery("offset")
	if !exists {
		return 0, true
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "invalid offset: must be a non-negative integer",
		})
		return 0, false
	}
	val, err := strconv.Atoi(trimmed)
	if err != nil || val < 0 {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "invalid offset: must be a non-negative integer",
		})
		return 0, false
	}
	return val, true
}

// parsePaginationParams strictly validates both ?limit= and ?offset= query parameters.
func parsePaginationParams(c *gin.Context, defaultLimit int) (limit int, offset int, ok bool) {
	limit, ok = parseLimitParam(c, defaultLimit)
	if !ok {
		return 0, 0, false
	}
	offset, ok = parseOffsetParam(c)
	if !ok {
		return 0, 0, false
	}
	return limit, offset, true
}

// validateMessageText rejects message payloads exceeding domain.MaxMessageTextRunes with 400 Bad Request.
func validateMessageText(c *gin.Context, text string) bool {
	if utf8.RuneCountInString(strings.TrimSpace(text)) > domain.MaxMessageTextRunes {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": fmt.Sprintf("message text exceeds maximum length of %d characters", domain.MaxMessageTextRunes),
		})
		return false
	}
	return true
}

// ensureConversationExists verifies a conversation ID exists, responding 404 Not Found otherwise.
func ensureConversationExists(c *gin.Context, chatSvc *service.ChatService, conversationID string) bool {
	if chatSvc == nil {
		return true
	}
	if err := chatSvc.EnsureConversationExists(c.Request.Context(), conversationID); err != nil {
		writeServiceErr(c, err)
		return false
	}
	return true
}

// isAllowedLoopbackOrigin permits only local loopback browser origins (localhost / 127.0.0.1 / [::1]).
func isAllowedLoopbackOrigin(origin string) bool {
	u, err := url.Parse(strings.TrimSpace(origin))
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

// authMiddleware enforces local Bearer token authentication on /api/v1 endpoints when authToken is configured.
// Health checks and CORS preflight OPTIONS are exempt.
func authMiddleware(authToken string) gin.HandlerFunc {
	expected := strings.TrimSpace(authToken)
	return func(c *gin.Context) {
		if expected == "" {
			c.Next()
			return
		}
		if c.Request.Method == http.MethodOptions || c.Request.URL.Path == "/api/v1/health" {
			c.Next()
			return
		}

		provided := ""
		if authHeader := strings.TrimSpace(c.GetHeader("Authorization")); len(authHeader) > 7 && strings.EqualFold(authHeader[:7], "Bearer ") {
			provided = strings.TrimSpace(authHeader[7:])
		} else if headerToken := strings.TrimSpace(c.GetHeader("X-ThinkTank-Token")); headerToken != "" {
			provided = headerToken
		} else if c.Request.URL.Path == "/api/v1/ws" {
			// Query-string tokens are only accepted for the WebSocket upgrade endpoint (browsers cannot
			// set custom headers there) and are redacted from request logs.
			if queryToken := strings.TrimSpace(c.Query("token")); queryToken != "" {
				provided = queryToken
			}
		}

		if subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized: missing or invalid local auth token"})
			return
		}
		c.Next()
	}
}
