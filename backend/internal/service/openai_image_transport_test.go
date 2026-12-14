package service

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func imageTransportTestAccount(host string) *Account {
	return &Account{ID: 29, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"base_url": "https://" + host + "/v1", "api_key": "fixture"}, Extra: map[string]any{}}
}

func TestOpenAIImageTransportPolicy(t *testing.T) {
	account := imageTransportTestAccount("API.MOLDEX.AI:443")
	require.Equal(t, OpenAITransportPolicy{Protocol: "http1", Pool: "image_edit"}, openAITransportPolicy(account, openAIImagesEditsEndpoint))
	require.Equal(t, OpenAITransportPolicy{Protocol: "http1", Pool: "image_generation"}, openAITransportPolicy(account, openAIImagesGenerationsEndpoint))
	require.Empty(t, openAITransportPolicy(account, ""))
	require.Empty(t, openAITransportPolicy(imageTransportTestAccount("api.moldex.ai.example.org"), openAIImagesEditsEndpoint))
	account.Extra = map[string]any{"openai_image_pool": "shared", "openai_image_protocol": "inherit"}
	require.Empty(t, openAITransportPolicy(account, openAIImagesEditsEndpoint))
	account.Extra["openai_http_protocol"] = "http2"
	require.Equal(t, "http2", openAITransportPolicy(account, openAIImagesEditsEndpoint).Protocol)
	account.Credentials["base_url"] = "https://tokenhub.tencentmaas.com"
	require.Empty(t, openAITransportPolicy(account, openAIImagesEditsEndpoint))
	account.Type = AccountTypeOAuth
	require.Empty(t, openAITransportPolicy(account, ""))
}

func TestOpenAIImageTransportForward(t *testing.T) {
	for _, edit := range []bool{false, true} {
		path := openAIImagesGenerationsEndpoint
		body := bytes.NewBufferString(`{"model":"gpt-image-2","prompt":"cat","response_format":"b64_json"}`)
		contentType := "application/json"
		if edit {
			path = openAIImagesEditsEndpoint
			body.Reset()
			w := multipart.NewWriter(body)
			require.NoError(t, w.WriteField("model", "gpt-image-2"))
			require.NoError(t, w.WriteField("prompt", "cat"))
			part, err := w.CreateFormFile("image", "image.png")
			require.NoError(t, err)
			_, err = part.Write([]byte("test-file"))
			require.NoError(t, err)
			require.NoError(t, w.Close())
			contentType = w.FormDataContentType()
		}
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body.Bytes()))
		req.Header.Set("Content-Type", contentType)
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = req
		upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"data":[{"b64_json":"aGVsbG8="}]}`))}}
		svc := &OpenAIGatewayService{cfg: &config.Config{}, httpUpstream: upstream}
		account := imageTransportTestAccount("api.moldex.ai")
		account.Extra["openai_image_response_format"] = "url"
		account.Extra["openai_image_max_concurrency"] = float64(1)
		parsed, err := svc.ParseOpenAIImagesRequest(c, body.Bytes())
		require.NoError(t, err)
		_, err = svc.ForwardImages(context.Background(), c, account, body.Bytes(), parsed, "")
		require.NoError(t, err)
		require.Empty(t, svc.imageLimits.active)
		policy := OpenAITransportFromContext(upstream.lastReq.Context())
		require.Equal(t, "http1", policy.Protocol)
		require.Equal(t, HTTPUpstreamProfileOpenAI, HTTPUpstreamProfileFromContext(upstream.lastReq.Context()))
		if edit {
			require.Equal(t, "image_edit", policy.Pool)
			r := httptest.NewRequest("POST", path, bytes.NewReader(upstream.lastBody))
			r.Header.Set("Content-Type", upstream.lastReq.Header.Get("Content-Type"))
			require.NoError(t, r.ParseMultipartForm(1<<20))
			require.Equal(t, []string{"url"}, r.MultipartForm.Value["response_format"])
			f, _, err := r.FormFile("image")
			require.NoError(t, err)
			data, err := io.ReadAll(f)
			require.NoError(t, err)
			require.NoError(t, f.Close())
			require.Equal(t, "test-file", string(data))
		} else {
			require.Equal(t, "image_generation", policy.Pool)
			require.Equal(t, "b64_json", gjson.GetBytes(upstream.lastBody, "response_format").String())
		}
	}
}

func TestOpenAIImageTransportConcurrency(t *testing.T) {
	svc := &OpenAIGatewayService{}
	a := imageTransportTestAccount("api.moldex.ai")
	a.Extra["openai_image_max_concurrency"] = 1
	release, ok := svc.imageLimits.acquire(a)
	require.True(t, ok)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest("POST", openAIImagesGenerationsEndpoint, nil)
	_, err := svc.ForwardImages(context.Background(), c, a, nil, &OpenAIImagesRequest{Model: "gpt-image-2"}, "")
	require.Error(t, err)
	require.Equal(t, 429, rec.Code)
	require.Contains(t, rec.Body.String(), "image_concurrency_limit")
	release()
	require.Empty(t, svc.imageLimits.active)
}
