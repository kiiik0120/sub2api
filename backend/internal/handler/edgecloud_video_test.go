//go:build unit

package handler

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestEdgeCloudHandlerLifecycleOwnershipAndFullDuration(t *testing.T) {
	for _, platform := range []string{service.PlatformEdgeCloud, service.PlatformComposite} {
		t.Run(platform, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			accounts := []service.Account{{ID: 1, Platform: service.PlatformOpenAI}, {ID: 2, Platform: service.PlatformEdgeCloud}}
			for i := range accounts {
				accounts[i].Type, accounts[i].Status, accounts[i].Schedulable = service.AccountTypeAPIKey, service.StatusActive, true
				accounts[i].Concurrency, accounts[i].GroupIDs = 10, []int64{24}
				accounts[i].Credentials = map[string]any{"api_key": "test-edgecloud-key", "base_url": service.DefaultEdgeCloudBaseURL, "model_mapping": map[string]any{"public-video": service.EdgeCloudVideoModel, service.EdgeCloudVideoModel: service.EdgeCloudVideoModel}}
			}
			repo := openAIImagesFailoverAccountRepo{accounts: accounts}
			slots := &grokMediaSlotsCache{accounts: map[string]int64{}, users: map[string]int64{}}
			concurrency := service.NewConcurrencyService(slots)
			bindings := &compositeMediaBindings{owners: map[string]int64{}}
			usage := &compositeMediaUsageRepo{logs: map[string]*service.UsageLog{}}
			providerStatus := "succeeded"
			upstream := &grokMediaSlotUpstream{call: func(req *http.Request, id int64) (*http.Response, error) {
				require.Equal(t, int64(2), id)
				var raw string
				if req.Method == http.MethodPost {
					require.Equal(t, "/v2/llm/doubao/contents/generations/tasks", req.URL.Path)
					body, err := io.ReadAll(req.Body)
					require.NoError(t, err)
					require.Equal(t, int64(30), gjson.GetBytes(body, "duration").Int())
					require.Equal(t, service.EdgeCloudVideoModel, gjson.GetBytes(body, "model").String())
					raw = `{"id":"native-job"}`
				} else if req.URL.Host == "media.test" {
					require.Empty(t, req.Header.Get("Authorization"))
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"video/mp4"}}, ContentLength: 4, Body: io.NopCloser(strings.NewReader("mp4!"))}, nil
				} else {
					require.Equal(t, "/v2/llm/doubao/contents/generations/tasks/native-job", req.URL.Path)
					raw = `{"id":"native-job","model":"magi-2","status":"` + providerStatus + `","duration":30,"resolution":"1080p","content":{"video_url":"https://media.test/video.mp4"}}`
				}
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(raw))}, nil
			}}
			cfg := &config.Config{RunMode: config.RunModeSimple}
			pricing := &service.BillingService{}
			gateway := service.NewOpenAIGatewayService(repo, usage, nil, nil, nil, nil, bindings, cfg, nil, concurrency, pricing, nil, nil, upstream, service.NewDeferredService(repo, nil, time.Hour), nil, nil, service.NewModelPricingResolver(nil, pricing), nil, nil, nil, nil)
			billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(billing.Stop)
			h := NewOpenAIGatewayHandler(gateway, concurrency, billing, nil, nil, nil, nil, nil, cfg)
			sequence := 0
			newContext := func(method, path, body string) (*gin.Context, *httptest.ResponseRecorder) {
				c, w := grokMediaSlotContext(context.Background(), method == http.MethodPost)
				sequence++
				c.Request = httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(context.WithValue(context.Background(), ctxkey.ClientRequestID, fmt.Sprintf("poll-%d", sequence)))
				c.Request.Header.Set("Content-Type", "application/json")
				if method == http.MethodPost {
					c.Request = c.Request.WithContext(service.WithResolvedTargetPlatform(c.Request.Context(), service.PlatformEdgeCloud))
				}
				c.Params = gin.Params{{Key: "task_id", Value: "edgecloud:native-job"}}
				key, _ := middleware.GetAPIKeyFromContext(c)
				key.Group.Platform, key.Group.RateMultiplier = platform, 2
				price := 0.05
				key.Group.ModelPricing = []service.ChannelModelPricing{{Models: []string{service.EdgeCloudVideoModel}, BillingMode: service.BillingModeVideo, PerRequestPrice: &price}}
				return c, w
			}
			body := `{"model":"public-video","duration":30,"ratio":"9:16","content":[{"type":"text","text":"a short film"}]}`
			c, w := newContext(http.MethodPost, "/v1/videos", body)
			h.EdgeCloudVideos(c)
			require.Equal(t, 200, w.Code, w.Body.String())
			require.Equal(t, "edgecloud:native-job", gjson.Get(w.Body.String(), "id").String())
			require.Empty(t, usage.logs)
			slots.assertReleased(t)
			for _, state := range []string{"queued", "running", "failed", "expired", "cancelled"} {
				providerStatus = state
				c, w = newContext(http.MethodGet, "/v1/videos/edgecloud:native-job", "")
				h.EdgeCloudVideos(c)
				require.Equal(t, 200, w.Code, w.Body.String())
				require.Empty(t, usage.logs)
			}
			providerStatus = "succeeded"
			for range 3 {
				c, w = newContext(http.MethodGet, "/v1/videos/edgecloud:native-job", "")
				h.EdgeCloudVideos(c)
				require.Equal(t, 200, w.Code, w.Body.String())
				require.Equal(t, "/v1/videos/edgecloud:native-job/content", gjson.Get(w.Body.String(), "content.video_url").String())
			}
			c, w = newContext(http.MethodGet, "/v1/videos/edgecloud:native-job/content", "")
			h.EdgeCloudVideos(c)
			require.Equal(t, 200, w.Code, w.Body.String())
			require.Equal(t, "mp4!", w.Body.String())
			require.Len(t, usage.logs, 1)
			for _, log := range usage.logs {
				require.Equal(t, 30, *log.VideoDurationSeconds)
				require.Equal(t, int64(2), log.AccountID)
				require.InDelta(t, 3.0, log.ActualCost, 1e-12)
				require.Zero(t, log.OutputTokens)
			}
			for _, changed := range []string{"user", "key", "group", "task"} {
				c, w = newContext(http.MethodGet, "/v1/videos/edgecloud:native-job/content", "")
				key, _ := middleware.GetAPIKeyFromContext(c)
				switch changed {
				case "user":
					c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 11})
				case "key":
					key.ID = 21
				case "group":
					other := int64(25)
					key.GroupID = &other
				case "task":
					c.Params[0].Value = "edgecloud:other-job"
				}
				before := upstream.calls
				h.EdgeCloudVideos(c)
				require.Equal(t, 404, w.Code, w.Body.String())
				require.Equal(t, before, upstream.calls)
			}
			// Account deactivation prevents further upstream status/download calls.
			repo.accounts[1].Status, repo.accounts[1].Schedulable = service.StatusDisabled, false
			c, w = newContext(http.MethodGet, "/v1/videos/edgecloud:native-job", "")
			before := upstream.calls
			h.EdgeCloudVideos(c)
			require.Equal(t, 503, w.Code, w.Body.String())
			require.Equal(t, before, upstream.calls)
			slots.assertReleased(t)
		})
	}
}
