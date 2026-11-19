package stats

import (
	"strings"

	"agy-stats/internal/model"
)

// ModelPrice defines official standard API token prices in USD per 1 million tokens (no promotional discounts).
type ModelPrice struct {
	InputPerM      float64
	OutputPerM     float64
	CacheReadPerM  float64
	CacheWritePerM float64
}

// CostBreakdown holds the calculated USD cost components for a request or aggregate.
type CostBreakdown struct {
	InputUSD      float64
	CacheInputUSD float64
	OutputUSD     float64
	TotalUSD      float64
}

const longContextThreshold = int64(200_000)

// LookupModelPrice returns official standard API list pricing (USD per 1M tokens) for a base model.
func LookupModelPrice(modelBase string, totalInput int64) (ModelPrice, bool) {
	key := strings.ToLower(strings.TrimSpace(modelBase))
	if key == "" {
		return ModelPrice{}, false
	}

	switch {
	// Google Gemini 4 family (standard official API list rates, without introductory discounts)
	case strings.HasPrefix(key, "gemini-4-hydrogen"):
		return ModelPrice{InputPerM: 1.50, OutputPerM: 7.50, CacheReadPerM: 0.075, CacheWritePerM: 1.50}, true
	case strings.HasPrefix(key, "gemini-4-neon"):
		return ModelPrice{InputPerM: 3.00, OutputPerM: 15.00, CacheReadPerM: 0.15, CacheWritePerM: 3.00}, true
	case strings.HasPrefix(key, "gemini-4-carbon"), strings.HasPrefix(key, "gemini-4-argon"):
		return ModelPrice{InputPerM: 4.00, OutputPerM: 20.00, CacheReadPerM: 0.20, CacheWritePerM: 4.00}, true

	// Google Gemini 3.x family (standard list rates)
	case strings.HasPrefix(key, "gemini-3.8-flash"):
		return ModelPrice{InputPerM: 1.50, OutputPerM: 7.50, CacheReadPerM: 0.15, CacheWritePerM: 1.50}, true
	case strings.HasPrefix(key, "gemini-3.5-flash-lite"), strings.HasPrefix(key, "gemini-3.1-flash-lite"), strings.HasPrefix(key, "gemini-3-flash-lite"):
		return ModelPrice{InputPerM: 0.25, OutputPerM: 1.50, CacheReadPerM: 0.025, CacheWritePerM: 0.25}, true
	case strings.HasPrefix(key, "gemini-3.1-pro"), strings.HasPrefix(key, "gemini-3-pro"):
		if totalInput > longContextThreshold {
			return ModelPrice{InputPerM: 4.00, OutputPerM: 18.00, CacheReadPerM: 0.40, CacheWritePerM: 4.00}, true
		}
		return ModelPrice{InputPerM: 2.00, OutputPerM: 12.00, CacheReadPerM: 0.20, CacheWritePerM: 2.00}, true

	// Google Gemini 2.5 family
	case strings.HasPrefix(key, "gemini-2.5-flash-lite"):
		return ModelPrice{InputPerM: 0.10, OutputPerM: 0.40, CacheReadPerM: 0.01, CacheWritePerM: 0.10}, true
	case strings.HasPrefix(key, "gemini-2.5-flash"):
		return ModelPrice{InputPerM: 0.30, OutputPerM: 2.50, CacheReadPerM: 0.03, CacheWritePerM: 0.30}, true
	case strings.HasPrefix(key, "gemini-2.5-pro"):
		if totalInput > longContextThreshold {
			return ModelPrice{InputPerM: 2.50, OutputPerM: 15.00, CacheReadPerM: 0.25, CacheWritePerM: 2.50}, true
		}
		return ModelPrice{InputPerM: 1.25, OutputPerM: 10.00, CacheReadPerM: 0.125, CacheWritePerM: 1.25}, true

	// Anthropic Claude 4.x family
	case strings.HasPrefix(key, "claude-opus-4-6"), strings.HasPrefix(key, "claude-opus-4.6"),
		strings.HasPrefix(key, "claude-opus-4-5"), strings.HasPrefix(key, "claude-opus-4.5"):
		return ModelPrice{InputPerM: 5.00, OutputPerM: 25.00, CacheReadPerM: 0.50, CacheWritePerM: 6.25}, true
	case strings.HasPrefix(key, "claude-opus-4"):
		return ModelPrice{InputPerM: 15.00, OutputPerM: 75.00, CacheReadPerM: 1.50, CacheWritePerM: 18.75}, true
	case strings.HasPrefix(key, "claude-sonnet-4"):
		return ModelPrice{InputPerM: 3.00, OutputPerM: 15.00, CacheReadPerM: 0.30, CacheWritePerM: 3.75}, true
	case strings.HasPrefix(key, "claude-haiku-4"):
		return ModelPrice{InputPerM: 1.00, OutputPerM: 5.00, CacheReadPerM: 0.10, CacheWritePerM: 1.25}, true
	}

	return ModelPrice{}, false
}

// ComputeRecordCost computes API USD cost for a single request record.
func ComputeRecordCost(r model.RequestRecord) (CostBreakdown, bool) {
	p, ok := LookupModelPrice(r.ModelBase, r.TotalInput())
	if !ok {
		return CostBreakdown{}, false
	}
	const perM = 1_000_000.0
	inputUSD := float64(r.InputUncached) / perM * p.InputPerM
	cacheUSD := float64(r.CacheRead)/perM*p.CacheReadPerM + float64(r.CacheCreation)/perM*p.CacheWritePerM
	outputUSD := float64(r.OutputTokens) / perM * p.OutputPerM
	return CostBreakdown{
		InputUSD:      inputUSD,
		CacheInputUSD: cacheUSD,
		OutputUSD:     outputUSD,
		TotalUSD:      inputUSD + cacheUSD + outputUSD,
	}, true
}
