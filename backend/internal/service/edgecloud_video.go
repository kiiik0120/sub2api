package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	PlatformEdgeCloud        = domain.PlatformEdgeCloud
	EdgeCloudVideoModel      = "magi-2"
	DefaultEdgeCloudBaseURL  = "https://api.edgecloudapp.com/v2/llm"
	EdgeCloudVideoTaskPath   = "/doubao/contents/generations/tasks"
	EdgeCloudVideoTaskPrefix = "edgecloud:"
)

// EdgeCloudVideoTaskKey separates routing and settlement keys from every other
// provider. Clients use this opaque ID for both status and protected downloads.
func EdgeCloudVideoTaskKey(id string) string {
	return EdgeCloudVideoTaskPrefix + strings.TrimPrefix(strings.TrimSpace(id), EdgeCloudVideoTaskPrefix)
}

func edgeCloudTaskID(taskKey string) (string, error) {
	id := strings.TrimPrefix(strings.TrimSpace(taskKey), EdgeCloudVideoTaskPrefix)
	if id == "" || validateUpstreamPathSegment("EdgeCloud task ID", id) != nil || strings.ContainsAny(id, ":%") {
		return "", fmt.Errorf("invalid EdgeCloud task ID")
	}
	return id, nil
}

// ValidateEdgeCloudVideoRequest validates the documented MAGI contract without
// fetching reference media. Media dimensions, codecs and organization-owned
// asset:// references remain the provider's responsibility.
func ValidateEdgeCloudVideoRequest(body []byte) error {
	if !gjson.ValidBytes(body) || !gjson.ParseBytes(body).IsObject() {
		return fmt.Errorf("request body must be a JSON object")
	}
	if model := gjson.GetBytes(body, "model"); model.Type != gjson.String || strings.TrimSpace(model.String()) == "" {
		return fmt.Errorf("model is required")
	}
	duration := gjson.GetBytes(body, "duration")
	if duration.Type != gjson.Number || duration.Float() != math.Trunc(duration.Float()) || duration.Int() < 4 || duration.Int() > 30 {
		return fmt.Errorf("MAGI duration must be an integer between 4 and 30 seconds")
	}
	switch gjson.GetBytes(body, "ratio").String() {
	case "21:9", "16:9", "4:3", "1:1", "3:4", "9:16":
	default:
		return fmt.Errorf("MAGI ratio must be 21:9, 16:9, 4:3, 1:1, 3:4 or 9:16")
	}
	resolution := gjson.GetBytes(body, "resolution")
	if resolution.Exists() && resolution.Type != gjson.Null && (resolution.Type != gjson.String || (resolution.String() != "" && resolution.String() != "1080p")) {
		return fmt.Errorf("MAGI supports only 1080p resolution")
	}
	for _, field := range []string{"generate_audio", "watermark", "enhance_prompt"} {
		v := gjson.GetBytes(body, field)
		if v.Exists() && !(field == "enhance_prompt" && v.Type == gjson.Null) && v.Type != gjson.True && v.Type != gjson.False {
			return fmt.Errorf("%s must be a boolean", field)
		}
	}
	if seed := gjson.GetBytes(body, "seed"); seed.Exists() && (seed.Type != gjson.Number || seed.Float() != math.Trunc(seed.Float()) || seed.Float() < -1 || seed.Float() > 4294967295) {
		return fmt.Errorf("seed must be an integer between -1 and 4294967295")
	}
	if kind := gjson.GetBytes(body, "omni_reference_task_type"); kind.Exists() && kind.String() != "auto" {
		return fmt.Errorf("omni_reference_task_type must be auto")
	}
	if stream := gjson.GetBytes(body, "stream"); stream.Exists() && stream.Type != gjson.False {
		return fmt.Errorf("EdgeCloud video tasks do not support streaming")
	}
	content := gjson.GetBytes(body, "content")
	if !content.IsArray() || len(content.Array()) == 0 || len(content.Array()) > 21 {
		return fmt.Errorf("content must contain between 1 and 21 items")
	}
	texts, media, first, last, refs, implicit := 0, 0, 0, 0, 0, 0
	for _, item := range content.Array() {
		if !item.IsObject() {
			return fmt.Errorf("each content item must be an object")
		}
		kind, role := item.Get("type").String(), item.Get("role")
		for _, other := range []string{"text", "image_url", "video_url", "audio_url"} {
			if other != kind && item.Get(other).Exists() {
				return fmt.Errorf("a %s item cannot contain %s", kind, other)
			}
		}
		if kind == "text" {
			texts++
			text := item.Get("text")
			if text.Type != gjson.String || strings.TrimSpace(text.String()) == "" || utf8.RuneCountInString(text.String()) > 15000 || (role.Exists() && role.Type != gjson.Null) {
				return fmt.Errorf("text must be nonblank, at most 15000 Unicode characters, with no role")
			}
			continue
		}
		media++
		if kind != "image_url" && kind != "video_url" && kind != "audio_url" {
			return fmt.Errorf("unsupported content type %q", kind)
		}
		ref := item.Get(kind + ".url")
		if ref.Type != gjson.String || !edgeCloudMediaReferenceAllowed(ref.String(), kind) {
			return fmt.Errorf("%s.url must be a supported HTTPS, asset or image/audio base64 reference", kind)
		}
		switch role.String() {
		case "first_frame":
			if kind != "image_url" {
				return fmt.Errorf("first_frame requires image_url")
			}
			first++
		case "last_frame":
			if kind != "image_url" {
				return fmt.Errorf("last_frame requires image_url")
			}
			last++
		case "reference_image", "reference_video", "reference_audio":
			if role.String() != "reference_"+strings.TrimSuffix(kind, "_url") {
				return fmt.Errorf("reference role does not match %s", kind)
			}
			refs++
		case "":
			if kind != "image_url" || (role.Exists() && role.Type != gjson.Null) {
				return fmt.Errorf("media references require a matching role")
			}
			implicit++
		default:
			return fmt.Errorf("unsupported content role %q", role.String())
		}
	}
	if texts > 1 || (texts == 0 && media == 0) {
		return fmt.Errorf("content accepts at most one text item and requires text or media")
	}
	if implicit > 0 {
		if implicit != 1 || media != 1 {
			return fmt.Errorf("only a single image without other media may omit its role")
		}
		first++
	}
	if first > 1 || last > 1 || (last > 0 && first == 0) || ((first > 0 || last > 0) && refs > 0) {
		return fmt.Errorf("use one first frame, optionally one last frame, without other reference media")
	}
	return nil
}

func edgeCloudMediaReferenceAllowed(raw, kind string) bool {
	if strings.HasPrefix(raw, "data:") {
		parts := strings.SplitN(raw, ";base64,", 2)
		if len(parts) != 2 || parts[1] == "" {
			return false
		}
		mime := strings.TrimPrefix(parts[0], "data:")
		if kind == "audio_url" {
			return (mime == "audio/mpeg" || mime == "audio/wav") && edgeCloudInlineDataWithinLimit(parts[1], 15_000_000)
		}
		if kind == "image_url" {
			switch mime {
			case "image/jpeg", "image/png", "image/webp", "image/gif", "image/bmp", "image/tiff", "image/heic", "image/heif":
				return edgeCloudInlineDataWithinLimit(parts[1], 30_000_000)
			}
		}
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && len(raw) <= 8192 && u.User == nil && u.Host != "" && (u.Scheme == "https" || u.Scheme == "asset")
}

func edgeCloudInlineDataWithinLimit(encoded string, limit int) bool {
	decodedLen := base64.StdEncoding.DecodedLen(len(encoded))
	if decodedLen > limit+2 || len(encoded) > base64.StdEncoding.EncodedLen(limit+2) {
		return false
	}
	decoded, err := base64.StdEncoding.Strict().DecodeString(encoded)
	return err == nil && len(decoded) <= limit
}

func edgeCloudBaseURL(account *Account) (string, error) {
	if account == nil || account.Platform != PlatformEdgeCloud || account.Type != AccountTypeAPIKey {
		return "", fmt.Errorf("EdgeCloud requires an API-key account on the EdgeCloud platform")
	}
	raw := strings.TrimRight(strings.TrimSpace(account.GetCredential("base_url")), "/")
	if raw == "" {
		raw = DefaultEdgeCloudBaseURL
	}
	if raw != DefaultEdgeCloudBaseURL {
		return "", fmt.Errorf("EdgeCloud base URL must be %s", DefaultEdgeCloudBaseURL)
	}
	return raw, nil
}

// EdgeCloudVideoPrice requires an explicit video card for the concrete model.
// It never borrows another vendor's fallback tariff or manufactures token usage.
func (s *OpenAIGatewayService) EdgeCloudVideoPrice(ctx context.Context, key *APIKey) (float64, error) {
	if s != nil && key != nil && key.Group != nil {
		p := s.resolveOpenAIChannelPricing(ctx, EdgeCloudVideoModel, key)
		if p != nil && p.Mode == BillingModeVideo && p.channelPricing != nil {
			value := p.channelPricing.PerRequestPrice
			for _, tier := range p.RequestTiers {
				if tier.TierLabel == VideoBillingResolution1080P && tier.PerRequestPrice != nil {
					value = tier.PerRequestPrice
					break
				}
			}
			if value != nil && !math.IsNaN(*value) && !math.IsInf(*value, 0) && *value >= 0 {
				return *value, nil
			}
		}
	}
	return 0, fmt.Errorf("configure magi-2 with video pricing and a default or 1080p price (USD per output second)")
}

// ForwardEdgeCloudVideo preserves the native content array and top-level options.
// Asynchronous creates are sent once; an ambiguous failure must not create a
// second paid job on another account.
func (s *OpenAIGatewayService) ForwardEdgeCloudVideo(ctx context.Context, c *gin.Context, account *Account, taskKey string, body []byte) ([]byte, *OpenAIForwardResult, error) {
	base, err := edgeCloudBaseURL(account)
	if err != nil {
		return nil, nil, err
	}
	if s == nil || s.httpUpstream == nil {
		return nil, nil, fmt.Errorf("EdgeCloud upstream is unavailable")
	}
	method, path, model := http.MethodGet, EdgeCloudVideoTaskPath, ""
	if taskKey == "" {
		if err := ValidateEdgeCloudVideoRequest(body); err != nil {
			return nil, nil, err
		}
		model = strings.TrimSpace(gjson.GetBytes(body, "model").String())
		if account.GetMappedModel(model) != EdgeCloudVideoModel {
			return nil, nil, fmt.Errorf("EdgeCloud model must map to magi-2")
		}
		body, err = sjson.SetBytes(body, "model", EdgeCloudVideoModel)
		if err == nil {
			body, err = sjson.SetBytes(body, "resolution", VideoBillingResolution1080P)
		}
		if err != nil {
			return nil, nil, err
		}
		method = http.MethodPost
	} else {
		id, err := edgeCloudTaskID(taskKey)
		if err != nil {
			return nil, nil, err
		}
		path += "/" + url.PathEscape(id)
	}
	upstreamCtx, release := detachUpstreamContext(ctx)
	defer release()
	req, err := http.NewRequestWithContext(WithHTTPUpstreamRedirectsDisabled(upstreamCtx), method, base+path, bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	started := time.Now()
	resp, err := s.doEdgeCloudVideoRequest(c, account, req, true)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := ReadUpstreamResponseBody(resp.Body, s.cfg, c, openAITooLargeError)
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, fmt.Errorf("EdgeCloud returned HTTP %d: %s", resp.StatusCode, sanitizeUpstreamErrorMessage(extractUpstreamErrorMessage(raw)))
	}
	if !gjson.ValidBytes(raw) || !gjson.ParseBytes(raw).IsObject() {
		return nil, nil, fmt.Errorf("EdgeCloud returned invalid JSON")
	}
	id := gjson.GetBytes(raw, "id").String()
	if id == "" && method == http.MethodGet {
		id = strings.TrimPrefix(taskKey, EdgeCloudVideoTaskPrefix)
	}
	if _, err := edgeCloudTaskID(id); err != nil {
		return nil, nil, fmt.Errorf("EdgeCloud response is missing a valid task ID")
	}
	if taskKey != "" && EdgeCloudVideoTaskKey(id) != EdgeCloudVideoTaskKey(taskKey) {
		return nil, nil, fmt.Errorf("EdgeCloud returned a different task ID")
	}
	key := EdgeCloudVideoTaskKey(id)
	result := &OpenAIForwardResult{
		Model: model, BillingModel: EdgeCloudVideoModel, UpstreamModel: EdgeCloudVideoModel,
		RequestID: resp.Header.Get("x-request-id"), ResponseID: key,
		UpstreamHeaders: resp.Header.Clone(), ResponseHeaders: resp.Header.Clone(), Duration: time.Since(started),
		VideoResolution: VideoBillingResolution1080P,
	}
	if c != nil {
		SetActualOpenAIUpstreamEndpoint(c, path)
		SetOpsUpstreamModel(c, EdgeCloudVideoModel)
	}
	if method == http.MethodGet {
		if responseModel := gjson.GetBytes(raw, "model"); responseModel.Exists() && responseModel.String() != EdgeCloudVideoModel {
			return nil, nil, fmt.Errorf("EdgeCloud returned an unexpected task model")
		}
		status := gjson.GetBytes(raw, "status").String()
		switch status {
		case "queued", "running", "failed", "expired", "cancelled":
		case "succeeded":
			seconds := gjson.GetBytes(raw, "duration")
			if seconds.Type != gjson.Number || seconds.Float() != math.Trunc(seconds.Float()) || NormalizeEdgeCloudVideoDuration(int(seconds.Int())) == 0 {
				return nil, nil, fmt.Errorf("completed MAGI task is missing a valid 4-30 second duration")
			}
			if resolution := gjson.GetBytes(raw, "resolution").String(); resolution != "" && resolution != VideoBillingResolution1080P {
				return nil, nil, fmt.Errorf("completed MAGI task has an unsupported resolution")
			}
			if _, _, err := edgeCloudContentURL(account, gjson.GetBytes(raw, "content.video_url").String()); err != nil {
				return nil, nil, err
			}
			result.VideoCount, result.VideoDurationSeconds = 1, int(seconds.Int())
		default:
			return nil, nil, fmt.Errorf("EdgeCloud returned an unsupported task status")
		}
	}
	return raw, result, nil
}

func NormalizeEdgeCloudVideoDuration(seconds int) int {
	if seconds < 4 || seconds > 30 {
		return 0
	}
	return seconds
}

func (s *OpenAIGatewayService) doEdgeCloudVideoRequest(c *gin.Context, account *Account, req *http.Request, authenticated bool) (*http.Response, error) {
	if authenticated {
		token := strings.TrimSpace(account.GetCredential("api_key"))
		if token == "" {
			return nil, fmt.Errorf("EdgeCloud account is missing api_key")
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "application/json")
	}
	if req.Method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	proxy := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxy = account.Proxy.URL()
	}
	started := time.Now()
	resp, err := s.httpUpstream.Do(req, proxy, account.ID, account.Concurrency)
	if c != nil {
		SetOpsLatencyMs(c, OpsUpstreamLatencyMsKey, time.Since(started).Milliseconds())
	}
	if err != nil {
		return nil, fmt.Errorf("EdgeCloud request failed: %s", sanitizeUpstreamErrorMessage(err.Error()))
	}
	return resp, nil
}

// Credential forwarding is limited to the API origin or exact administrator-
// configured download hosts. External signed CDN URLs otherwise receive no key;
// redirects are disabled on every hop.
func edgeCloudContentURL(account *Account, raw string) (string, bool, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" || (u.Port() != "" && u.Port() != "443") {
		return "", false, fmt.Errorf("EdgeCloud returned an unsupported video URL")
	}
	base, err := edgeCloudBaseURL(account)
	if err != nil {
		return "", false, err
	}
	api, _ := url.Parse(base)
	authenticated := strings.EqualFold(u.Hostname(), api.Hostname())
	if hosts, ok := account.Credentials["edgecloud_download_auth_hosts"].([]any); ok {
		for _, host := range hosts {
			if name, ok := host.(string); ok && strings.EqualFold(u.Hostname(), strings.TrimSpace(name)) {
				authenticated = true
			}
		}
	}
	return u.String(), authenticated, nil
}

// ProxyEdgeCloudVideoContent always refreshes task status before downloading;
// the provider's one-hour link therefore need not be stored in our task cache.
func (s *OpenAIGatewayService) ProxyEdgeCloudVideoContent(ctx context.Context, c *gin.Context, account *Account, statusBody []byte) error {
	contentURL, authenticated, err := edgeCloudContentURL(account, gjson.GetBytes(statusBody, "content.video_url").String())
	if err != nil {
		return err
	}
	upstreamCtx, release := detachUpstreamContext(WithHTTPUpstreamPublicHostsOnly(ctx))
	defer release()
	req, err := http.NewRequestWithContext(WithHTTPUpstreamRedirectsDisabled(upstreamCtx), http.MethodGet, contentURL, nil)
	if err != nil {
		return err
	}
	if value := c.GetHeader("Range"); value != "" {
		req.Header.Set("Range", value)
	}
	req.Header.Set("Accept", "video/mp4, application/octet-stream")
	resp, err := s.doEdgeCloudVideoRequest(c, account, req, authenticated)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		return fmt.Errorf("EdgeCloud video download returned HTTP %d", resp.StatusCode)
	}
	return writeGrokMediaContentResponse(c, resp)
}
