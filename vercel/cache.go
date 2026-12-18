// Copyright 2026 Alcova AI
// Licensed under the Apache License, Version 2.0.

package adkvercel

import (
	"fmt"
	"maps"

	adkmodels "github.com/Alcova-AI/adk-models-go"
	"github.com/Alcova-AI/adk-models-go/internal/protocol"
)

func cloneAnthropicPromptCaching(cfg adkmodels.AnthropicPromptCachingConfig) adkmodels.AnthropicPromptCachingConfig {
	cloneBP := func(bp *adkmodels.AnthropicCacheBreakpoint) *adkmodels.AnthropicCacheBreakpoint {
		if bp == nil {
			return nil
		}
		return new(*bp)
	}
	cfg.Auto = cloneBP(cfg.Auto)
	cfg.SystemInstruction = cloneBP(cfg.SystemInstruction)
	cfg.Tools = cloneBP(cfg.Tools)
	cfg.ConversationHistory = cloneBP(cfg.ConversationHistory)
	return cfg
}

// applyAnthropicPromptCaching projects AnthropicPromptCachingConfig onto a
// Language Model V4 request after tool discovery has run.
//
// Anthropic evaluates cache prefixes in order: tools → system → messages.
// Explicit VercelConfig cache option maps replace the generated markers when
// non-empty.
func applyAnthropicPromptCaching(
	request *protocol.CallOptions,
	cfg adkmodels.AnthropicPromptCachingConfig,
	hasSystemBoundary bool,
	systemOverride protocol.ProviderOptions,
	historyOverride protocol.ProviderOptions,
) error {
	if cfg.Mode != adkmodels.AnthropicPromptCacheManual {
		return nil
	}

	// 1. Tools — last non-deferred function tool (Anthropic forbids cache_control
	// on defer_loading tools, mirroring internal/discovery.Plan.AnthropicWire).
	if cfg.Tools != nil {
		for i := len(request.Tools) - 1; i >= 0; i-- {
			tool := &request.Tools[i]
			if tool.Type != "function" || isDeferredAnthropicTool(*tool) {
				continue
			}
			tool.ProviderOptions = mergeAnthropicCacheControl(tool.ProviderOptions, anthropicCacheControl(cfg.Tools))
			break
		}
	}

	// 2. System — first system message when SystemInstructionPartIndex split the
	// prompt into [prefix, suffix], otherwise the last system message.
	if len(systemOverride) > 0 {
		markAnthropicSystem(request, hasSystemBoundary, systemOverride)
	} else if cfg.SystemInstruction != nil {
		markAnthropicSystem(request, hasSystemBoundary, anthropicCacheOptions(cfg.SystemInstruction))
	}

	// 3. Conversation history — last cacheable part of the penultimate non-system
	// message, stepping backward only if a message contains no cacheable parts
	// (e.g. reasoning-only assistant turns).
	if len(historyOverride) > 0 {
		markAnthropicHistory(request, historyOverride)
	} else if cfg.ConversationHistory != nil {
		markAnthropicHistory(request, anthropicCacheOptions(cfg.ConversationHistory))
	}

	// 4. Auto — top-level providerOptions.anthropic.cacheControl.
	if cfg.Auto != nil {
		if _, exists := request.ProviderOptions["anthropic"]["cacheControl"]; exists {
			return fmt.Errorf("provider option anthropic.cacheControl conflicts with typed caching")
		}
		request.ProviderOptions = mergeAnthropicCacheControl(request.ProviderOptions, anthropicCacheControl(cfg.Auto))
	}
	return nil
}

func isDeferredAnthropicTool(tool protocol.FunctionTool) bool {
	anth, ok := tool.ProviderOptions["anthropic"]
	if !ok {
		return false
	}
	deferred, _ := anth["deferLoading"].(bool)
	return deferred
}

func markAnthropicSystem(request *protocol.CallOptions, first bool, options protocol.ProviderOptions) {
	target := -1
	for i := range request.Prompt {
		if request.Prompt[i].Role != "system" {
			continue
		}
		target = i
		if first {
			break
		}
	}
	if target >= 0 {
		request.Prompt[target].ProviderOptions = mergeProviderOptions(request.Prompt[target].ProviderOptions, options)
	}
}

func markAnthropicHistory(request *protocol.CallOptions, options protocol.ProviderOptions) {
	nonSystem := make([]int, 0, len(request.Prompt))
	for i := range request.Prompt {
		if request.Prompt[i].Role != "system" {
			nonSystem = append(nonSystem, i)
		}
	}
	if len(nonSystem) < 2 {
		return
	}
	for idx := len(nonSystem) - 2; idx >= 0; idx-- {
		message := &request.Prompt[nonSystem[idx]]
		parts, ok := message.Content.([]protocol.Part)
		if !ok {
			continue
		}
		for j := len(parts) - 1; j >= 0; j-- {
			if !isAnthropicCacheablePart(parts[j]) {
				continue
			}
			parts[j].ProviderOptions = mergeProviderOptions(parts[j].ProviderOptions, options)
			message.Content = parts
			return
		}
	}
}

func isAnthropicCacheablePart(part protocol.Part) bool {
	switch part.Type {
	case "text":
		return part.Text != ""
	case "tool-call", "tool-result", "file":
		return true
	default:
		return false
	}
}

func anthropicCacheControl(bp *adkmodels.AnthropicCacheBreakpoint) map[string]any {
	cc := map[string]any{"type": "ephemeral"}
	if bp != nil && bp.TTL != "" {
		cc["ttl"] = string(bp.TTL)
	}
	return cc
}

func anthropicCacheOptions(bp *adkmodels.AnthropicCacheBreakpoint) protocol.ProviderOptions {
	return protocol.ProviderOptions{
		"anthropic": {"cacheControl": anthropicCacheControl(bp)},
	}
}

func mergeAnthropicCacheControl(existing protocol.ProviderOptions, cc map[string]any) protocol.ProviderOptions {
	return mergeProviderOptions(existing, protocol.ProviderOptions{
		"anthropic": {"cacheControl": cc},
	})
}

func mergeProviderOptions(existing, additions protocol.ProviderOptions) protocol.ProviderOptions {
	if len(additions) == 0 {
		return existing
	}
	result := make(protocol.ProviderOptions)
	for ns, values := range existing {
		result[ns] = maps.Clone(values)
	}
	for ns, values := range additions {
		merged := result[ns]
		if merged == nil {
			merged = make(map[string]any, len(values))
		}
		for k, v := range values {
			if inner, ok := v.(map[string]any); ok {
				merged[k] = maps.Clone(inner)
			} else {
				merged[k] = v
			}
		}
		result[ns] = merged
	}
	return result
}
