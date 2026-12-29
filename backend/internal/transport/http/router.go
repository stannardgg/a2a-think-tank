package http

import (
	"github.com/a2a-think-tank/backend/internal/transport/http/handler"
	"github.com/gin-gonic/gin"
)

// Dependencies bundles services injected into the HTTP transport layer.
// It aliases handler.Dependencies so callers keep using transporthttp.Dependencies.
type Dependencies = handler.Dependencies

// NewRouter constructs the Gin engine and mounts all domain handlers.
func NewRouter(deps Dependencies) *gin.Engine {
	return handler.NewRouter(deps)
}
