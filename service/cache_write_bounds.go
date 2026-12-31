package service

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// ValidateLegacyCacheWriteBounds enforces active Root token price bounds for
// cache-write items (cc, cc1h, cc12h) that are actually used on the legacy
// ratio pricing path. Default cache-creation multipliers may be used for
// calculation, but never to bypass missing or exceeded Root bounds.
func ValidateLegacyCacheWriteBounds(
	modelName string,
	modelRatio, groupRatio float64,
	cc5m, cc1h, cc12h bool,
	ratio5m, ratio1h, ratio12h float64,
) error {
	if !cc5m && !cc1h && !cc12h {
		return nil
	}
	if model.DB == nil || !model.DB.Migrator().HasTable(&model.ModelTokenPricePolicy{}) || strings.TrimSpace(modelName) == "" {
		return nil
	}
	base := modelRatio * 1_000_000 / float64(common.QuotaPerUnit) * groupRatio
	ranges := make(map[string]billingexpr.TokenPriceRange, 3)
	if cc5m {
		p := base * ratio5m
		ranges["cc"] = billingexpr.TokenPriceRange{Min: p, Max: p}
	}
	if cc1h {
		p := base * ratio1h
		ranges["cc1h"] = billingexpr.TokenPriceRange{Min: p, Max: p}
	}
	if cc12h {
		p := base * ratio12h
		ranges["cc12h"] = billingexpr.TokenPriceRange{Min: p, Max: p}
	}
	_, err := model.ValidateTokenPriceRanges(modelName, ranges, true)
	return err
}

func parseCacheControlTTL(raw json.RawMessage) (cc5m, cc1h bool) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return false, false
	}
	var obj struct {
		Type string `json:"type"`
		TTL  string `json:"ttl"`
	}
	if err := common.Unmarshal(raw, &obj); err != nil {
		return false, false
	}
	if strings.TrimSpace(obj.Type) == "" && strings.TrimSpace(obj.TTL) == "" {
		return false, false
	}
	switch strings.ToLower(strings.TrimSpace(obj.TTL)) {
	case "1h":
		return false, true
	default:
		return true, false
	}
}

func parsePromptCacheRetention(raw json.RawMessage) (cc5m, cc12h bool, err error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return false, false, nil
	}
	var val string
	if err := common.Unmarshal(raw, &val); err != nil {
		return false, false, nil
	}
	normalized := strings.ToLower(strings.TrimSpace(val))
	switch normalized {
	case "":
		return false, false, nil
	case "12h":
		return false, true, nil
	case "5m", "in_memory":
		return true, false, nil
	default:
		return false, false, fmt.Errorf("unsupported prompt_cache_retention TTL %q for legacy cache-write price bounds", val)
	}
}

// DetectRequestCacheWriteTTLs inspects a parsed relay request for explicit
// pre-call cache-write hints (e.g. Claude cache_control or OpenAI
// prompt_cache_retention) so missing/out-of-bounds cache-write policies can be
// rejected before invoking upstream.
func DetectRequestCacheWriteTTLs(req any) (cc5m, cc1h, cc12h bool, err error) {
	switch r := req.(type) {
	case *dto.ClaudeRequest:
		if r == nil {
			return false, false, false, nil
		}
		m5, m1h := parseCacheControlTTL(r.CacheControl)
		cc5m = cc5m || m5
		cc1h = cc1h || m1h
		for _, msg := range r.Messages {
			if raw, marshalErr := common.Marshal(msg.Content); marshalErr == nil && strings.Contains(string(raw), "cache_control") {
				var blocks []struct {
					CacheControl json.RawMessage `json:"cache_control"`
				}
				if common.Unmarshal(raw, &blocks) == nil {
					for _, b := range blocks {
						b5, b1h := parseCacheControlTTL(b.CacheControl)
						cc5m = cc5m || b5
						cc1h = cc1h || b1h
					}
				}
			}
		}
		if raw, marshalErr := common.Marshal(r.System); marshalErr == nil && strings.Contains(string(raw), "cache_control") {
			var blocks []struct {
				CacheControl json.RawMessage `json:"cache_control"`
			}
			if common.Unmarshal(raw, &blocks) == nil {
				for _, b := range blocks {
					b5, b1h := parseCacheControlTTL(b.CacheControl)
					cc5m = cc5m || b5
					cc1h = cc1h || b1h
				}
			}
		}
	case *dto.GeneralOpenAIRequest:
		if r == nil {
			return false, false, false, nil
		}
		m5, m12h, parseErr := parsePromptCacheRetention(r.PromptCacheRetention)
		if parseErr != nil {
			return false, false, false, parseErr
		}
		cc5m = cc5m || m5
		cc12h = cc12h || m12h
	case *dto.OpenAIResponsesRequest:
		if r == nil {
			return false, false, false, nil
		}
		m5, m12h, parseErr := parsePromptCacheRetention(r.PromptCacheRetention)
		if parseErr != nil {
			return false, false, false, parseErr
		}
		cc5m = cc5m || m5
		cc12h = cc12h || m12h
	case *dto.OpenAIResponsesCompactionRequest:
		if r == nil {
			return false, false, false, nil
		}
		m5, m12h, parseErr := parsePromptCacheRetention(r.PromptCacheRetention)
		if parseErr != nil {
			return false, false, false, parseErr
		}
		cc5m = cc5m || m5
		cc12h = cc12h || m12h
	}
	return cc5m, cc1h, cc12h, nil
}

// ValidateLegacyCacheWriteSummary validates actual cache-write token usage at
// final settlement on the legacy ratio path.
func ValidateLegacyCacheWriteSummary(relayInfo *relaycommon.RelayInfo, usage *dto.Usage, summary textQuotaSummary) error {
	if relayInfo == nil || relayInfo.PriceData.UsePrice {
		return nil
	}
	legacyClaudeDerived := isLegacyClaudeDerivedOpenAIUsage(relayInfo, usage)
	var cc5m, cc1h, cc12h bool
	ratio5m := summary.CacheCreationRatio
	ratio1h := summary.CacheCreationRatio1h
	ratio12h := summary.CacheCreationRatio12h

	if !summary.IsClaudeUsageSemantic && !legacyClaudeDerived {
		cc12h = summary.CacheCreationTokens12h > 0
		cc5m = summary.CacheCreationTokens > summary.CacheCreationTokens12h
	} else {
		remaining := max(summary.CacheCreationTokens-summary.CacheCreationTokens5m-summary.CacheCreationTokens1h, 0)
		cc5m = remaining > 0 || summary.CacheCreationTokens5m > 0
		cc1h = summary.CacheCreationTokens1h > 0
		if summary.CacheCreationTokens5m > 0 && summary.CacheCreationRatio5m > 0 {
			ratio5m = summary.CacheCreationRatio5m
		}
	}
	return ValidateLegacyCacheWriteBounds(
		summary.ModelName,
		summary.ModelRatio,
		summary.GroupRatio,
		cc5m,
		cc1h,
		cc12h,
		ratio5m,
		ratio1h,
		ratio12h,
	)
}
