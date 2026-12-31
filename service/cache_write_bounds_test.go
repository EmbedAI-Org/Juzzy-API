package service

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

func seedModelBoundsForCacheWriteTest(t *testing.T, modelName string, items []model.ModelTokenPricePolicyInput) {
	t.Helper()
	if _, err := model.ReplaceModelTokenPricePolicies(modelName, items); err != nil {
		t.Fatalf("ReplaceModelTokenPricePolicies(%s) error: %v", modelName, err)
	}
}

func TestLegacyCacheWriteBounds_MissingBoundRejected_ValidAllowed(t *testing.T) {
	db := setupTenantPricingTestDB(t)
	_ = db

	const modelName = "cache-write-bound-model"
	// Only p and c bounds configured; cc, cc1h, cc12h intentionally omitted.
	seedModelBoundsForCacheWriteTest(t, modelName, []model.ModelTokenPricePolicyInput{
		{PriceItem: "p", MinPrice: "1", MaxPrice: "10", Status: "active"},
		{PriceItem: "c", MinPrice: "1", MaxPrice: "20", Status: "active"},
	})

	// 1. Pre-call request hint detection + rejection when bounds are missing.
	claude5mReq := &dto.ClaudeRequest{
		Model:        modelName,
		CacheControl: json.RawMessage(`{"type":"ephemeral"}`),
	}
	cc5m, cc1h, cc12h, detectErr := DetectRequestCacheWriteTTLs(claude5mReq)
	if detectErr != nil || !cc5m || cc1h || cc12h {
		t.Fatalf("expected (true,false,false,nil) for claude 5m cache_control, got (%v,%v,%v,%v)", cc5m, cc1h, cc12h, detectErr)
	}
	err := ValidateLegacyCacheWriteBounds(modelName, 4.5, 1.0, cc5m, cc1h, cc12h, 1.25, 2.0, 2.5)
	if !errors.Is(err, model.ErrModelPricePolicyOutOfBounds) {
		t.Fatalf("expected ErrModelPricePolicyOutOfBounds for missing cc bound, got %v", err)
	}

	claude1hReq := &dto.ClaudeRequest{
		Model:        modelName,
		CacheControl: json.RawMessage(`{"type":"ephemeral","ttl":"1h"}`),
	}
	cc5m, cc1h, cc12h, detectErr = DetectRequestCacheWriteTTLs(claude1hReq)
	if detectErr != nil || cc5m || !cc1h || cc12h {
		t.Fatalf("expected (false,true,false,nil) for claude 1h cache_control, got (%v,%v,%v,%v)", cc5m, cc1h, cc12h, detectErr)
	}
	err = ValidateLegacyCacheWriteBounds(modelName, 4.5, 1.0, cc5m, cc1h, cc12h, 1.25, 2.0, 2.5)
	if !errors.Is(err, model.ErrModelPricePolicyOutOfBounds) {
		t.Fatalf("expected ErrModelPricePolicyOutOfBounds for missing cc1h bound, got %v", err)
	}

	openai12hReq := &dto.GeneralOpenAIRequest{
		Model:                modelName,
		PromptCacheRetention: json.RawMessage(`"12h"`),
	}
	cc5m, cc1h, cc12h, detectErr = DetectRequestCacheWriteTTLs(openai12hReq)
	if detectErr != nil || cc5m || cc1h || !cc12h {
		t.Fatalf("expected (false,false,true,nil) for openai 12h prompt_cache_retention, got (%v,%v,%v,%v)", cc5m, cc1h, cc12h, detectErr)
	}
	err = ValidateLegacyCacheWriteBounds(modelName, 4.5, 1.0, cc5m, cc1h, cc12h, 1.25, 2.0, 2.5)
	if !errors.Is(err, model.ErrModelPricePolicyOutOfBounds) {
		t.Fatalf("expected ErrModelPricePolicyOutOfBounds for missing cc12h bound, got %v", err)
	}

	// Unsupported TTL (e.g. 24h) must be rejected explicitly rather than mapped to cc12h.
	openai24hReq := &dto.GeneralOpenAIRequest{
		Model:                modelName,
		PromptCacheRetention: json.RawMessage(`"24h"`),
	}
	if _, _, _, detectErr = DetectRequestCacheWriteTTLs(openai24hReq); detectErr == nil {
		t.Fatalf("expected unsupported prompt_cache_retention 24h to be rejected")
	}

	// 2. Final settlement: plain prompt+completion allowed, actual cc/cc1h/cc12h rejected.
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)

	relayInfo := &relaycommon.RelayInfo{
		OriginModelName:  modelName,
		BillingModelName: modelName,
		RelayFormat:      types.RelayFormatClaude,
		PriceData: hosttypes.PriceData{
			ModelRatio:            4.5, // p = 9.0 CNY/1M (near p upper bound 10.0)
			CompletionRatio:       1.5, // c = 13.5 CNY/1M
			CacheCreationRatio:    1.25,
			CacheCreation5mRatio:  1.25,
			CacheCreation1hRatio:  2.0,
			CacheCreation12hRatio: 2.5,
			GroupRatioInfo:        hosttypes.GroupRatioInfo{GroupRatio: 1.0},
		},
	}

	plainUsage := &dto.Usage{PromptTokens: 1000, CompletionTokens: 500, TotalTokens: 1500}
	plainSummary := calculateTextQuotaSummary(ctx, relayInfo, plainUsage)
	if err := ValidateLegacyCacheWriteSummary(relayInfo, plainUsage, plainSummary); err != nil {
		t.Fatalf("expected plain usage without cache-write to pass, got %v", err)
	}

	cc5mUsage := &dto.Usage{
		PromptTokens:                1000,
		CompletionTokens:            200,
		TotalTokens:                 1200,
		ClaudeCacheCreation5mTokens: 500,
	}
	cc5mSummary := calculateTextQuotaSummary(ctx, relayInfo, cc5mUsage)
	if err := ValidateLegacyCacheWriteSummary(relayInfo, cc5mUsage, cc5mSummary); !errors.Is(err, model.ErrModelPricePolicyOutOfBounds) {
		t.Fatalf("expected 5m cache-write settlement to be rejected when cc bound missing, got %v", err)
	}

	cc1hUsage := &dto.Usage{
		PromptTokens:                1000,
		CompletionTokens:            200,
		TotalTokens:                 1200,
		ClaudeCacheCreation1hTokens: 500,
	}
	cc1hSummary := calculateTextQuotaSummary(ctx, relayInfo, cc1hUsage)
	if err := ValidateLegacyCacheWriteSummary(relayInfo, cc1hUsage, cc1hSummary); !errors.Is(err, model.ErrModelPricePolicyOutOfBounds) {
		t.Fatalf("expected 1h cache-write settlement to be rejected when cc1h bound missing, got %v", err)
	}

	openaiRelayInfo := *relayInfo
	openaiRelayInfo.RelayFormat = types.RelayFormatOpenAI
	cc12hUsage := &dto.Usage{
		PromptTokens:     1000,
		CompletionTokens: 200,
		TotalTokens:      1200,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedCreationTokens: 400,
			CacheWriteTokensDetails: &dto.CacheWriteTokenDetails{
				TTL12hTokens: 400,
			},
		},
	}
	cc12hSummary := calculateTextQuotaSummary(ctx, &openaiRelayInfo, cc12hUsage)
	if err := ValidateLegacyCacheWriteSummary(&openaiRelayInfo, cc12hUsage, cc12hSummary); !errors.Is(err, model.ErrModelPricePolicyOutOfBounds) {
		t.Fatalf("expected 12h cache-write settlement to be rejected when cc12h bound missing, got %v", err)
	}

	// 3. p near upper bound (p=9.0, cc=11.25): cc max=10.0 must reject out-of-bounds.
	seedModelBoundsForCacheWriteTest(t, modelName, []model.ModelTokenPricePolicyInput{
		{PriceItem: "p", MinPrice: "1", MaxPrice: "10", Status: "active"},
		{PriceItem: "c", MinPrice: "1", MaxPrice: "20", Status: "active"},
		{PriceItem: "cc", MinPrice: "1", MaxPrice: "10", Status: "active"},
	})
	if err := ValidateLegacyCacheWriteSummary(relayInfo, cc5mUsage, cc5mSummary); !errors.Is(err, model.ErrModelPricePolicyOutOfBounds) {
		t.Fatalf("expected p=9.0 * 1.25 = 11.25 > cc max 10.0 to be rejected, got %v", err)
	}

	// 4. PostTextConsumeQuota must reject and record admin reject reason without panicking/booking.
	PostTextConsumeQuota(ctx, relayInfo, cc5mUsage, nil)
	if reason := common.GetContextKeyString(ctx, constant.ContextKeyAdminRejectReason); reason == "" {
		t.Fatalf("expected PostTextConsumeQuota to set ContextKeyAdminRejectReason on cache-write bound violation")
	}

	// 5. Valid bounds covering cc (11.25), cc1h (18.0), cc12h (22.5) must pass.
	seedModelBoundsForCacheWriteTest(t, modelName, []model.ModelTokenPricePolicyInput{
		{PriceItem: "p", MinPrice: "1", MaxPrice: "10", Status: "active"},
		{PriceItem: "c", MinPrice: "1", MaxPrice: "20", Status: "active"},
		{PriceItem: "cc", MinPrice: "1", MaxPrice: "12", Status: "active"},
		{PriceItem: "cc1h", MinPrice: "1", MaxPrice: "20", Status: "active"},
		{PriceItem: "cc12h", MinPrice: "1", MaxPrice: "25", Status: "active"},
	})
	if err := ValidateLegacyCacheWriteSummary(relayInfo, cc5mUsage, cc5mSummary); err != nil {
		t.Fatalf("expected 5m cache-write within bounds to pass, got %v", err)
	}
	if err := ValidateLegacyCacheWriteSummary(relayInfo, cc1hUsage, cc1hSummary); err != nil {
		t.Fatalf("expected 1h cache-write within bounds to pass, got %v", err)
	}
	if err := ValidateLegacyCacheWriteSummary(&openaiRelayInfo, cc12hUsage, cc12hSummary); err != nil {
		t.Fatalf("expected 12h cache-write within bounds to pass, got %v", err)
	}
}
