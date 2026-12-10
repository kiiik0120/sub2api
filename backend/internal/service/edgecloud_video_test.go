//go:build unit

package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const edgeCloudTestBody = `{"model":"magi-2","duration":30,"ratio":"9:16","content":[{"type":"text","text":"test video"}],"generate_audio":false,"enhance_prompt":true,"watermark":false,"seed":0}`

func edgeCloudTestAccount() *Account {
	return &Account{ID: 41, Type: AccountTypeAPIKey, Platform: PlatformEdgeCloud, Credentials: map[string]any{
		"api_key": "test-edgecloud-key", "base_url": DefaultEdgeCloudBaseURL,
		"model_mapping": map[string]any{"studio-video": EdgeCloudVideoModel, EdgeCloudVideoModel: EdgeCloudVideoModel},
	}}
}

func TestEdgeCloudRequestContract(t *testing.T) {
	for _, content := range []string{
		`[{"type":"text","text":"hello"}]`,
		`[{"type":"image_url","image_url":{"url":"https://media.test/a.png"}}]`,
		`[{"type":"image_url","role":"first_frame","image_url":{"url":"asset://first"}},{"type":"image_url","role":"last_frame","image_url":{"url":"https://media.test/last.png"}}]`,
		`[{"type":"image_url","role":"reference_image","image_url":{"url":"data:image/png;base64,AQ=="}},{"type":"video_url","role":"reference_video","video_url":{"url":"https://media.test/ref.mp4"}},{"type":"audio_url","role":"reference_audio","audio_url":{"url":"asset://audio"}}]`,
	} {
		body, err := sjson.SetRaw(edgeCloudTestBody, "content", content)
		require.NoError(t, err)
		require.NoError(t, ValidateEdgeCloudVideoRequest([]byte(body)), content)
	}
	for _, tc := range []struct{ path, raw string }{
		{"duration", `3`}, {"duration", `31`}, {"duration", `4.5`}, {"duration", `"5"`}, {"duration", `null`},
		{"ratio", `"2:1"`}, {"resolution", `"720p"`}, {"resolution", `1080`},
		{"seed", `4294967296`}, {"seed", `1.1`}, {"generate_audio", `"true"`}, {"stream", `true`},
		{"content", `[]`}, {"content", `[{"type":"text","text":" "}]`},
		{"content", `[{"type":"text","text":"one"},{"type":"text","text":"two"}]`},
		{"content", `[{"type":"video_url","video_url":{"url":"data:video/mp4;base64,AQ=="},"role":"reference_video"}]`},
		{"content", `[{"type":"image_url","image_url":{"url":"http://media.test/a.png"}}]`},
		{"content", `[{"type":"image_url","image_url":{"url":"https://media.test/a.png"}},{"type":"audio_url","role":"reference_audio","audio_url":{"url":"asset://audio"}}]`},
		{"content", `[{"type":"image_url","role":"last_frame","image_url":{"url":"asset://last"}}]`},
		{"content", `[{"type":"image_url","role":"first_frame","image_url":{"url":"asset://first"}},{"type":"image_url","role":"reference_image","image_url":{"url":"asset://ref"}}]`},
		{"content", `[{"type":"audio_url","role":"reference_video","audio_url":{"url":"asset://audio"}}]`},
	} {
		body, err := sjson.SetRaw(edgeCloudTestBody, tc.path, tc.raw)
		require.NoError(t, err)
		require.Error(t, ValidateEdgeCloudVideoRequest([]byte(body)), "%s=%s", tc.path, tc.raw)
	}
	for _, seconds := range []int{4, 15, 16, 30} {
		body, err := sjson.Set(edgeCloudTestBody, "duration", seconds)
		require.NoError(t, err)
		require.NoError(t, ValidateEdgeCloudVideoRequest([]byte(body)))
	}
}

func TestEdgeCloudForwardPreservesMultimodalFieldsAndMapsModel(t *testing.T) {
	body := []byte(`{"model":"studio-video","duration":30,"ratio":"9:16","content":[{"type":"image_url","role":"reference_image","image_url":{"url":"asset://image"}},{"type":"video_url","role":"reference_video","video_url":{"url":"https://media.test/video.mp4"}},{"type":"audio_url","role":"reference_audio","audio_url":{"url":"asset://audio"}}],"generate_audio":false,"seed":0,"enhance_prompt":true}`)
	u := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{"X-Request-Id": {"trace-1"}}, Body: io.NopCloser(strings.NewReader(`{"id":"task-1"}`))}}
	svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: u}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", bytes.NewReader(body))
	c.Request.Header.Set("Authorization", "Bearer client-key")
	raw, result, err := svc.ForwardEdgeCloudVideo(context.Background(), c, edgeCloudTestAccount(), "", body)
	require.NoError(t, err)
	require.JSONEq(t, `{"id":"task-1"}`, string(raw))
	require.Equal(t, DefaultEdgeCloudBaseURL+EdgeCloudVideoTaskPath, u.lastReq.URL.String())
	require.Equal(t, "Bearer test-edgecloud-key", u.lastReq.Header.Get("Authorization"))
	require.JSONEq(t, gjson.GetBytes(body, "content").Raw, gjson.GetBytes(u.lastBody, "content").Raw)
	require.Equal(t, EdgeCloudVideoModel, gjson.GetBytes(u.lastBody, "model").String())
	require.Equal(t, "1080p", gjson.GetBytes(u.lastBody, "resolution").String())
	require.Equal(t, int64(30), gjson.GetBytes(u.lastBody, "duration").Int())
	require.False(t, gjson.GetBytes(u.lastBody, "generate_audio").Bool())
	require.Equal(t, "edgecloud:task-1", result.ResponseID)
	require.Equal(t, "studio-video", result.Model)
	require.Equal(t, EdgeCloudVideoModel, result.BillingModel)
	require.Zero(t, result.VideoCount, "create is not billable")
	require.Zero(t, result.Usage.OutputTokens)
}

func TestEdgeCloudStatusRequiresSuccessfulNativeDuration(t *testing.T) {
	for _, tc := range []struct {
		raw            string
		count, seconds int
		bad            bool
	}{
		{raw: `{"id":"job","status":"queued"}`},
		{raw: `{"id":"job","status":"running"}`},
		{raw: `{"id":"job","status":"failed","error":{"code":"denied","message":"policy"}}`},
		{raw: `{"id":"job","status":"expired"}`},
		{raw: `{"id":"job","status":"cancelled"}`},
		{raw: `{"id":"job","status":"succeeded","duration":30,"resolution":"1080p","content":{"video_url":"https://cdn.test/video.mp4"}}`, count: 1, seconds: 30},
		{raw: `{"id":"job","status":"succeeded","content":{"video_url":"https://cdn.test/video.mp4"}}`, bad: true},
		{raw: `{"id":"job","status":"succeeded","duration":31,"content":{"video_url":"https://cdn.test/video.mp4"}}`, bad: true},
		{raw: `{"id":"job","status":"succeeded","duration":5}`, bad: true},
		{raw: `{"id":"other","status":"running"}`, bad: true},
	} {
		u := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(tc.raw))}}
		svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: u}
		_, result, err := svc.ForwardEdgeCloudVideo(context.Background(), nil, edgeCloudTestAccount(), "edgecloud:job", nil)
		if tc.bad {
			require.Error(t, err, tc.raw)
			require.Nil(t, result)
			continue
		}
		require.NoError(t, err, tc.raw)
		require.Equal(t, tc.count, result.VideoCount)
		require.Equal(t, tc.seconds, result.VideoDurationSeconds)
		require.Zero(t, result.Usage.OutputTokens)
		require.Equal(t, DefaultEdgeCloudBaseURL+EdgeCloudVideoTaskPath+"/job", u.lastReq.URL.String())
	}
}

func TestEdgeCloudRejectsOtherPlatformsAndWrongBaseBeforeUpstream(t *testing.T) {
	svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: &httpUpstreamRecorder{}}
	for _, platform := range []string{PlatformOpenAI, PlatformGrok, PlatformHeyGen, PlatformArkMultimodal, PlatformComposite} {
		a := edgeCloudTestAccount()
		a.Platform = platform
		_, _, err := svc.ForwardEdgeCloudVideo(context.Background(), nil, a, "", []byte(edgeCloudTestBody))
		require.Error(t, err)
	}
	for _, base := range []string{"http://api.edgecloudapp.com/v2/llm", "https://other.test/v2/llm", DefaultEdgeCloudBaseURL + "/doubao", DefaultEdgeCloudBaseURL + "?token=test"} {
		a := edgeCloudTestAccount()
		a.Credentials["base_url"] = base
		_, _, err := svc.ForwardEdgeCloudVideo(context.Background(), nil, a, "", []byte(edgeCloudTestBody))
		require.Error(t, err)
	}
	for _, id := range []string{"", "../job", "bad/job", "job?token=x", "job%2fsecret", "job:other"} {
		_, err := edgeCloudTaskID(id)
		require.Error(t, err, id)
	}
}

func TestEdgeCloudDownloadAuthAndRange(t *testing.T) {
	for _, host := range []string{"api.edgecloudapp.com", "cdn.test", "trusted.test"} {
		a := edgeCloudTestAccount()
		a.Credentials["edgecloud_download_auth_hosts"] = []any{"trusted.test"}
		u := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 206, Header: http.Header{"Content-Type": {"video/mp4"}, "Content-Range": {"bytes 0-3/4"}}, ContentLength: 4, Body: io.NopCloser(strings.NewReader("mp4!"))}}
		svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: u}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/v1/videos/edgecloud:job/content", nil)
		c.Request.Header.Set("Range", "bytes=0-3")
		err := svc.ProxyEdgeCloudVideoContent(context.Background(), c, a, []byte(`{"content":{"video_url":"https://`+host+`/video.mp4?sig=refresh"}}`))
		require.NoError(t, err)
		if host == "cdn.test" {
			require.Empty(t, u.lastReq.Header.Get("Authorization"))
		} else {
			require.Equal(t, "Bearer test-edgecloud-key", u.lastReq.Header.Get("Authorization"))
		}
		require.Equal(t, "bytes=0-3", u.lastReq.Header.Get("Range"))
		require.Equal(t, 206, w.Code)
		require.Equal(t, "mp4!", w.Body.String())
	}
	for _, raw := range []string{"http://cdn.test/v.mp4", "https://user:pass@cdn.test/v.mp4", "https://cdn.test:8443/v.mp4", "file:///video.mp4"} {
		_, _, err := edgeCloudContentURL(edgeCloudTestAccount(), raw)
		require.Error(t, err)
	}
}

func TestEdgeCloudFullDurationUsesExistingSettlementWithAliases(t *testing.T) {
	usageRepo := &openAIRecordUsageLogRepoStub{inserted: true}
	billingRepo := &openAIRecordUsageBillingRepoStub{result: &UsageBillingApplyResult{Applied: true}}
	svc := newOpenAIRecordUsageServiceWithBillingRepoForTest(usageRepo, billingRepo, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{}, nil)
	svc.resolver = NewModelPricingResolver(nil, svc.billingService)
	price := 0.05
	group := &Group{ID: 24, Platform: PlatformEdgeCloud, RateMultiplier: 2, ModelPricing: []ChannelModelPricing{{Models: []string{EdgeCloudVideoModel}, BillingMode: BillingModeVideo, PerRequestPrice: &price}}}
	user := &User{ID: 1}
	key := &APIKey{ID: 3, GroupID: &group.ID, Group: group, User: user, Quota: 100}
	err := svc.RecordUsage(context.Background(), &OpenAIRecordUsageInput{
		Result: &OpenAIForwardResult{Model: "studio-video", BillingModel: EdgeCloudVideoModel, UpstreamModel: EdgeCloudVideoModel, ResponseID: "edgecloud:job", RequestID: StableGrokVideoBillingRequestID("edgecloud:job"), VideoCount: 1, VideoResolution: "1080p", VideoDurationSeconds: 30},
		APIKey: key, User: user, Account: edgeCloudTestAccount(), APIKeyService: &openAIRecordUsageAPIKeyQuotaStub{}, QuotaPlatform: PlatformEdgeCloud,
	})
	require.NoError(t, err)
	require.Equal(t, 1, billingRepo.calls)
	require.InDelta(t, 3.0, billingRepo.lastCmd.BalanceCost, 1e-12)
	require.Equal(t, "video", billingRepo.lastCmd.BillingMode)
	require.Equal(t, 30, *usageRepo.lastLog.VideoDurationSeconds)
	require.Zero(t, usageRepo.lastLog.OutputTokens)
	require.Equal(t, 15, normalizeVideoBillingDurationForModel("grok-imagine-video", 30))
	require.Zero(t, normalizeVideoBillingDurationForModel(EdgeCloudVideoModel, 0))
}

func TestEdgeCloudRequiresOwnVideoPrice(t *testing.T) {
	price := 0.05
	for _, tc := range []struct {
		card ChannelModelPricing
		want bool
	}{
		{ChannelModelPricing{BillingMode: BillingModeVideo, PerRequestPrice: &price}, true},
		{ChannelModelPricing{BillingMode: BillingModeVideo, Intervals: []PricingInterval{{TierLabel: "1080p", PerRequestPrice: &price}}}, true},
		{ChannelModelPricing{BillingMode: BillingModeVideo, Intervals: []PricingInterval{{TierLabel: "720p", PerRequestPrice: &price}}}, false},
		{ChannelModelPricing{BillingMode: BillingModeToken, OutputPrice: &price}, false},
		{ChannelModelPricing{BillingMode: BillingModePerRequest, PerRequestPrice: &price}, false},
		{ChannelModelPricing{BillingMode: BillingModeVideo}, false},
	} {
		tc.card.Models = []string{EdgeCloudVideoModel}
		group := &Group{ID: 24, Platform: PlatformEdgeCloud, VideoPrice1080P: &price, ModelPricing: []ChannelModelPricing{tc.card}}
		billing := &BillingService{}
		svc := &OpenAIGatewayService{billingService: billing, resolver: NewModelPricingResolver(nil, billing)}
		_, err := svc.EdgeCloudVideoPrice(context.Background(), &APIKey{Group: group})
		require.Equal(t, tc.want, err == nil, "%+v", tc.card)
	}
}
