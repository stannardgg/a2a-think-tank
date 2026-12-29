package http

import (
	"fmt"
	"net/http"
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
)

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
