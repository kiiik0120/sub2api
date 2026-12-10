package handler

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"go.uber.org/zap"
)

// EdgeCloudVideos derives its lifecycle from the local HeyGen extension, while
// owning MAGI validation, native task responses and authenticated downloads.
// Settlement is delegated unchanged to the existing gateway RecordUsage path.
func (h *OpenAIGatewayHandler) EdgeCloudVideos(c *gin.Context) {
	c.Set(ctxKeyInboundEndpoint, "/v1/edgecloud/videos")
	key, ok := middleware.GetAPIKeyFromContext(c)
	if !ok || !admitMediaPlatform(c, key, service.PlatformEdgeCloud) {
		h.errorResponse(c, http.StatusForbidden, "permission_error", "An EdgeCloud group or composite route to EdgeCloud is required")
		return
	}
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}
	if h.gatewayService == nil || h.billingCacheService == nil {
		h.errorResponse(c, http.StatusServiceUnavailable, "api_error", "EdgeCloud gateway is unavailable")
		return
	}
	c.Request = c.Request.WithContext(service.WithOpenAIProfitControlSuppressed(c.Request.Context()))
	ctx := c.Request.Context()
	subscription, _ := middleware.GetSubscriptionFromContext(c)
	reqLog := requestLogger(c, "handler.edgecloud_video", zap.Int64("user_id", subject.UserID), zap.Int64("api_key_id", key.ID))
	var body []byte
	var err error
	model, taskID := service.EdgeCloudVideoModel, ""
	if c.Request.Method == http.MethodPost {
		mediaType := strings.Split(c.GetHeader("Content-Type"), ";")[0]
		if mediaType != "application/json" {
			h.errorResponse(c, http.StatusUnsupportedMediaType, "invalid_request_error", "EdgeCloud requires application/json")
			return
		}
		body, err = pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
		if err != nil {
			if maxErr, ok := extractMaxBytesError(err); ok {
				h.errorResponse(c, http.StatusRequestEntityTooLarge, "invalid_request_error", buildBodyTooLargeMessage(maxErr.Limit))
			} else {
				h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "Failed to read request body")
			}
			return
		}
		if err := service.ValidateEdgeCloudVideoRequest(body); err != nil {
			h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", err.Error())
			return
		}
		model = strings.TrimSpace(gjson.GetBytes(body, "model").String())
		info, _ := service.ParseSeedanceRequest(body)
		if moderationBody := info.ModerationBody(); len(moderationBody) > 0 {
			if decision := h.checkSecurityAudit(c, reqLog, key, subject, service.ContentModerationProtocolOpenAIImages, model, moderationBody); decision != nil && !decision.AllowNextStage {
				h.openAISecurityAuditError(c, decision)
				return
			}
		}
		if _, err := h.gatewayService.EdgeCloudVideoPrice(ctx, key); err != nil {
			h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", err.Error())
			return
		}
		if err := h.billingCacheService.CheckBillingEligibility(ctx, key.User, key, key.Group, subscription, service.QuotaPlatform(ctx, key)); err != nil {
			status, code, message, retryAfter := billingErrorDetails(err)
			if retryAfter > 0 {
				c.Header("Retry-After", strconv.Itoa(retryAfter))
			}
			h.errorResponse(c, status, code, message)
			return
		}
		done, err := reserveInflightBalance(c, h.billingCacheService, h.gatewayService, key, subscription, service.InflightEstimateRequest{
			Model: service.EdgeCloudVideoModel, Kind: service.InflightEstimateVideo,
			VideoResolution: service.VideoBillingResolution1080P, VideoDurationSeconds: int(gjson.GetBytes(body, "duration").Int()), Units: 1,
		})
		if err != nil {
			status, code, message, _ := billingErrorDetails(err)
			h.errorResponse(c, status, code, message)
			return
		}
		defer done()
	} else if c.Request.Method == http.MethodGet {
		taskID = firstNonEmptyString(c.Param("task_id"), c.Param("request_id"))
		if !strings.HasPrefix(taskID, service.EdgeCloudVideoTaskPrefix) {
			h.errorResponse(c, http.StatusNotFound, "not_found_error", "EdgeCloud video task not found")
			return
		}
	} else {
		c.Header("Allow", "GET, POST")
		h.errorResponse(c, http.StatusMethodNotAllowed, "invalid_request_error", "Method not allowed")
		return
	}
	var started bool
	userRelease, acquired := h.acquireResponsesUserSlot(c, subject.UserID, subject.Concurrency, false, &started, reqLog)
	if !acquired {
		return
	}
	if userRelease != nil {
		defer userRelease()
	}
	ctx = c.Request.Context()
	var selection *service.AccountSelectionResult
	if taskID == "" {
		selection, _, err = h.gatewayService.SelectAccountWithSchedulerForCapability(ctx, key.GroupID, "", "", model, nil, service.OpenAIUpstreamTransportHTTPSSE, "", false, false, false, service.PlatformEdgeCloud)
	} else {
		accountID, ownerErr := h.gatewayService.ResolveGrokMediaVideoRequestAccount(ctx, key.GroupID, taskID, subject.UserID, key.ID)
		if ownerErr != nil || accountID <= 0 {
			h.errorResponse(c, http.StatusNotFound, "not_found_error", "EdgeCloud video task not found")
			return
		}
		selection, _, err = h.gatewayService.SelectMediaVideoRequestAccount(ctx, key.GroupID, service.GrokMediaVideoRequestSessionHash(taskID, subject.UserID, key.ID), accountID, service.EdgeCloudVideoModel, service.PlatformEdgeCloud)
	}
	if err != nil || selection == nil || selection.Account == nil {
		h.errorResponse(c, http.StatusServiceUnavailable, "api_error", "No available EdgeCloud account for this task")
		return
	}
	account := selection.Account
	setOpsSelectedAccount(c, account.ID, account.Platform)
	setOpsRequestContext(c, model, false)
	accountRelease, slot := h.acquireResponsesAccountSlot(c, key.GroupID, "", selection, false, &started, reqLog)
	if slot != openAISlotAcquireOK {
		return
	}
	if accountRelease != nil {
		defer accountRelease()
	}
	if taskID == "" && account.GetMappedModel(model) != service.EdgeCloudVideoModel {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "EdgeCloud model must map to magi-2")
		return
	}
	createdAt := service.GrokVideoPendingCreatedAtNow()
	raw, result, err := h.gatewayService.ForwardEdgeCloudVideo(ctx, c, account, taskID, body)
	if err != nil {
		reqLog.Warn("edgecloud_video.forward_failed", zap.Int64("account_id", account.ID), zap.Error(err))
		h.errorResponse(c, http.StatusBadGateway, "upstream_error", err.Error())
		return
	}
	if taskID == "" {
		// Only model/resolution are snapshots here: MAGI bills the completed
		// duration, avoiding the legacy Grok snapshot's 15-second normalization.
		pending := service.GrokVideoPendingBilling{Model: model, BillingModel: service.EdgeCloudVideoModel, UpstreamModel: service.EdgeCloudVideoModel, OriginalModel: clientRequestedModel(c, model), VideoResolution: service.VideoBillingResolution1080P, CreatedAt: createdAt}
		bindErr := h.gatewayService.BindGrokMediaVideoRequestAccount(ctx, key.GroupID, result.ResponseID, subject.UserID, key.ID, account.ID)
		storeErr := h.gatewayService.StoreGrokVideoPendingBilling(ctx, result.ResponseID, subject.UserID, key.ID, pending)
		if bindErr != nil || storeErr != nil {
			reqLog.Error("edgecloud_video.persist_task_failed", zap.String("task_id", result.ResponseID), zap.Error(bindErr), zap.NamedError("billing_snapshot_error", storeErr))
			// Return the accepted task ID so a caller never mistakes this for a
			// rejected create and blindly submits a second paid job.
			c.Header("X-EdgeCloud-Task-Persistence", "failed")
		}
	} else if result.VideoCount > 0 {
		pending, loadErr := h.gatewayService.LoadGrokVideoPendingBilling(ctx, taskID, subject.UserID, key.ID)
		if loadErr != nil || pending == nil {
			h.errorResponse(c, http.StatusServiceUnavailable, "api_error", "EdgeCloud task billing snapshot is unavailable")
			return
		}
		claimed, claimErr := h.gatewayService.ClaimGrokVideoBilling(ctx, taskID, subject.UserID, key.ID)
		if claimErr != nil {
			h.errorResponse(c, http.StatusServiceUnavailable, "api_error", "Could not check EdgeCloud task settlement")
			return
		}
		if claimed {
			result.Model, result.BillingModel = pending.Model, service.EdgeCloudVideoModel
			result.RequestID = service.StableGrokVideoBillingRequestID(taskID)
			result.Duration = service.GrokVideoE2EDuration(pending.CreatedAt, time.Now())
			recordGrokMediaUsage(c, h, reqLog, key, subject, subscription, account, result, pending.Model, nil, taskID)
		}
	}
	if strings.HasSuffix(c.Request.URL.Path, "/content") {
		if result.VideoCount == 0 {
			h.errorResponse(c, http.StatusConflict, "invalid_request_error", "EdgeCloud video is not ready")
			return
		}
		if err := h.gatewayService.ProxyEdgeCloudVideoContent(ctx, c, account, raw); err != nil {
			reqLog.Warn("edgecloud_video.download_failed", zap.String("task_id", taskID), zap.Error(err))
			if !service.IsResponseCommitted(c) {
				h.errorResponse(c, http.StatusBadGateway, "upstream_error", err.Error())
			}
		}
		return
	}
	raw, _ = sjson.SetBytes(raw, "id", result.ResponseID)
	if result.VideoCount > 0 {
		raw, _ = sjson.SetBytes(raw, "content.video_url", "/v1/videos/"+url.PathEscape(result.ResponseID)+"/content")
	}
	c.Data(http.StatusOK, "application/json", raw)
}

func (h *OpenAIGatewayHandler) EdgeCloudModels(c *gin.Context) {
	key, ok := middleware.GetAPIKeyFromContext(c)
	if !ok || key.Group == nil || key.Group.Platform != service.PlatformEdgeCloud {
		h.errorResponse(c, http.StatusForbidden, "permission_error", "An EdgeCloud group is required")
		return
	}
	c.JSON(http.StatusOK, gin.H{"object": "list", "data": []gin.H{{"id": service.EdgeCloudVideoModel, "object": "model", "created": 0, "owned_by": service.PlatformEdgeCloud}}})
}
