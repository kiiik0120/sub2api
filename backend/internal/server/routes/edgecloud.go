package routes

import (
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// This extension owns all EdgeCloud dispatch. Other suppliers retain their
// original handlers, including model-less Composite lookups for their tasks.
func edgeCloudPlatformScope(h *handler.OpenAIGatewayHandler) gin.HandlerFunc {
	return scopeEdgeCloudRoute(func(c *gin.Context) { c.Next() }, h)
}

func scopeEdgeCloudRoute(next gin.HandlerFunc, h *handler.OpenAIGatewayHandler) gin.HandlerFunc {
	// Match the existing platform-aware model dispatcher directly so aliases
	// retain their shared handler identity and established route behavior.
	return func(c *gin.Context) {
		if c.Request.Method == http.MethodGet && (c.FullPath() == "/v1/models" || c.FullPath() == "/models") {
			next(c)
			return
		}
		platform := getGroupPlatform(c)
		taskID := c.Param("task_id")
		if taskID == "" {
			taskID = c.Param("request_id")
		}
		if platform != service.PlatformEdgeCloud && !(platform == service.PlatformComposite && c.Request.Method == http.MethodGet && strings.HasPrefix(taskID, service.EdgeCloudVideoTaskPrefix)) {
			next(c)
			return
		}
		path := c.FullPath()
		if c.Request.Method == http.MethodGet && (path == "/v1/models" || path == "/models") && platform == service.PlatformEdgeCloud {
			h.EdgeCloudModels(c)
			c.Abort()
			return
		}
		videoPath := path == "/v1/videos" || path == "/v1/videos/generations" || path == "/videos" || path == "/videos/generations"
		lookupPath := path == "/v1/videos/:request_id" || path == "/v1/videos/:request_id/content" || path == "/videos/:request_id" || path == "/videos/:request_id/content"
		taskPath := path == "/v1/contents/generations/tasks" || path == "/api/v3/contents/generations/tasks"
		taskLookup := path == "/v1/contents/generations/tasks/:task_id" || path == "/api/v3/contents/generations/tasks/:task_id" || path == "/v1/contents/generations/tasks/:task_id/content" || path == "/api/v3/contents/generations/tasks/:task_id/content"
		if c.Request.Method == http.MethodPost && (videoPath || taskPath) || c.Request.Method == http.MethodGet && (lookupPath || taskLookup) {
			h.EdgeCloudVideos(c)
			c.Abort()
			return
		}
		c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": gin.H{"type": "not_found_error", "message": "EdgeCloud supports only video task creation, lookup, download and model discovery"}})
	}
}

func registerEdgeCloudRoutes(register func(string, string, gin.HandlerFunc, gin.HandlerFunc), limit gin.HandlerFunc, h *handler.OpenAIGatewayHandler) {
	for _, prefix := range []string{"/v1", "/api/v3"} {
		register(http.MethodGet, prefix+"/contents/generations/tasks/:task_id/content", limit, h.EdgeCloudVideos)
	}
}
