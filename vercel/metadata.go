// Copyright 2026 Alcova AI
// Licensed under the Apache License, Version 2.0.
package adkvercel

import (
	"encoding/json"
	"math"

	adkmodels "github.com/Alcova-AI/adk-models-go"
	"github.com/Alcova-AI/adk-models-go/internal/metadata"
	"github.com/Alcova-AI/adk-models-go/internal/protocol"
)

func responseMetadata(providers map[string]any, usage protocol.Usage) (adkmodels.Metadata, bool) {
	result := metadata.FromProviders(providers)
	result.CacheWriteInputTokens = valueOrZero(usage.InputTokens.CacheWrite)
	result.CacheCreation5mInputTokens, result.CacheCreation1hInputTokens = rawAnthropicCacheCreation(usage.Raw)
	if detailed := result.CacheCreation5mInputTokens + result.CacheCreation1hInputTokens; detailed > result.CacheWriteInputTokens {
		result.CacheWriteInputTokens = detailed
	}
	return result, len(providers) > 0 || result.CacheWriteInputTokens != 0
}

// rawAnthropicCacheCreation extracts Anthropic's 5-minute and 1-hour cache-write
// token breakdown from Vercel's pass-through usage.raw.cache_creation object.
func rawAnthropicCacheCreation(raw map[string]any) (int64, int64) {
	cacheCreation, ok := raw["cache_creation"].(map[string]any)
	if !ok {
		return 0, 0
	}
	return nonNegativeInt64(cacheCreation["ephemeral_5m_input_tokens"]),
		nonNegativeInt64(cacheCreation["ephemeral_1h_input_tokens"])
}

func nonNegativeInt64(value any) int64 {
	var parsed int64
	switch typed := value.(type) {
	case int:
		parsed = int64(typed)
	case int64:
		parsed = typed
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) || math.Trunc(typed) != typed || typed > math.MaxInt64 || typed < 0 {
			return 0
		}
		parsed = int64(typed)
	case json.Number:
		n, err := typed.Int64()
		if err != nil {
			return 0
		}
		parsed = n
	default:
		return 0
	}
	if parsed < 0 {
		return 0
	}
	return parsed
}
