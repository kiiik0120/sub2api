package routes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestEdgeCloudRoutesAreIsolatedAndUseNativeVideoHandlers(t *testing.T) {
	body := `{"model":"magi-2","duration":30,"ratio":"16:9","content":[{"type":"text","text":"hello"}]}`
	router := newGatewayRoutesTestRouter(service.PlatformEdgeCloud)
	for _, path := range []string{"/v1/videos", "/v1/videos/generations", "/v1/contents/generations/tasks", "/api/v3/contents/generations/tasks"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
		require.Equal(t, 401, w.Code, "%s: %s", path, w.Body.String())
	}
	for _, path := range []string{"/v1/videos/edgecloud:job", "/v1/videos/edgecloud:job/content", "/api/v3/contents/generations/tasks/edgecloud:job/content"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, 401, w.Code, "%s: %s", path, w.Body.String())
	}
	for _, path := range []string{"/v1/chat/completions", "/v1/embeddings", "/v1/responses", "/v1/images/generations", "/v1/videos/edits", "/v1/videos/extensions", "/backend-api/codex/responses"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
		require.Equal(t, 404, w.Code, "%s: %s", path, w.Body.String())
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/v1/contents/generations/tasks/edgecloud:job", nil))
	require.Equal(t, 404, w.Code)
	for _, path := range []string{"/v1/models", "/models"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, 200, w.Code)
		require.Contains(t, w.Body.String(), `"id":"magi-2"`)
	}
}

func TestEdgeCloudScopeRejectsAuthenticatedGeminiAndPassesOtherPlatforms(t *testing.T) {
	for _, platform := range []string{service.PlatformEdgeCloud, service.PlatformOpenAI, service.PlatformHeyGen, service.PlatformGrok, service.PlatformArkMultimodal, service.PlatformGemini, service.PlatformComposite} {
		router := gin.New()
		called := false
		router.Use(func(c *gin.Context) { c.Set("api_key", &service.APIKey{Group: &service.Group{Platform: platform}}) })
		router.Use(edgeCloudPlatformScope(nil))
		router.POST("/v1beta/models/*modelAction", func(c *gin.Context) { called = true; c.Status(204) })
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini:generateContent", strings.NewReader(`{"contents":[]}`)))
		if platform == service.PlatformEdgeCloud {
			require.Equal(t, 404, w.Code)
			require.False(t, called)
		} else {
			require.Equal(t, 204, w.Code)
			require.True(t, called)
		}
	}
}

func TestEdgeCloudCompositeNativeRoutesResolveModelAndOpaqueTask(t *testing.T) {
	router := newGatewayRoutesTestRouter(service.PlatformComposite)
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/v1/videos", `{"model":"magi-2","duration":30,"ratio":"16:9","content":[{"type":"text","text":"hello"}]}`},
		{http.MethodPost, "/v1/contents/generations/tasks", `{"model":"magi-2","duration":30,"ratio":"16:9","content":[{"type":"text","text":"hello"}]}`},
		{http.MethodGet, "/v1/videos/edgecloud:job", ""},
		{http.MethodGet, "/v1/videos/edgecloud:job/content", ""},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)
		require.Equal(t, 401, w.Code, "%s: %s", tc.path, w.Body.String())
	}
}
