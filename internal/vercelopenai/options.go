// Copyright 2026 Alcova AI
// Licensed under the Apache License, Version 2.0.

// Package openai projects OpenAI-specific options onto Vercel's provider-
// neutral Language Model V4 request.
package openai

import (
	"fmt"

	adkmodels "github.com/Alcova-AI/adk-models-go"

	"github.com/Alcova-AI/adk-models-go/internal/protocol"
)

type Options struct {
	PromptCaching                   adkmodels.OpenAIPromptCachingConfig
	SystemInstructionCacheOptions   protocol.ProviderOptions
	ConversationHistoryCacheOptions protocol.ProviderOptions
}

func (o Options) Apply(request *protocol.CallOptions) error {
	if err := o.PromptCaching.Validate(); err != nil {
		return err
	}
	providerOptions := cloneOptions(request.ProviderOptions)
	namespaces := []string{"openai"}
	// An explicit Azure options object takes precedence over the OpenAI object.
	if providerOptions["azure"] != nil {
		namespaces = append(namespaces, "azure")
	}
	cache := o.PromptCaching
	for _, namespace := range namespaces {
		values := providerOptions[namespace]
		if values == nil {
			values = make(map[string]any)
		}
		if cache.Key != "" {
			if _, exists := values["promptCacheKey"]; exists {
				return fmt.Errorf("%s.promptCacheKey conflicts with typed caching", namespace)
			}
			values["promptCacheKey"] = cache.Key
		}
		if cache.Mode != adkmodels.OpenAIPromptCacheProviderDefault {
			if _, exists := values["promptCacheOptions"]; exists {
				return fmt.Errorf("%s.promptCacheOptions conflicts with typed caching", namespace)
			}
			values["promptCacheOptions"] = map[string]any{"mode": string(cache.Mode), "ttl": "30m"}
		}
		if len(values) > 0 {
			providerOptions[namespace] = values
		}
	}
	request.ProviderOptions = providerOptions
	if cache.Mode == adkmodels.OpenAIPromptCacheProviderDefault {
		if len(o.SystemInstructionCacheOptions) > 0 {
			markSystem(request, o.SystemInstructionCacheOptions)
		}
		if len(o.ConversationHistoryCacheOptions) > 0 {
			markHistory(request, 2, o.ConversationHistoryCacheOptions)
		}
		return nil
	}
	remaining := 4
	if cache.Mode == adkmodels.OpenAIPromptCacheImplicit {
		remaining--
	}
	if (cache.SystemInstruction != nil || cache.Tools != nil || len(o.SystemInstructionCacheOptions) > 0) && markSystem(request, o.SystemInstructionCacheOptions) {
		remaining--
	}
	if cache.ConversationHistory != nil || len(o.ConversationHistoryCacheOptions) > 0 {
		markHistory(request, remaining, o.ConversationHistoryCacheOptions)
	}
	return nil
}

func markSystem(request *protocol.CallOptions, options protocol.ProviderOptions) bool {
	for i := range request.Prompt {
		if request.Prompt[i].Role != "system" {
			continue
		}
		request.Prompt[i].ProviderOptions = mergeBreakpointOptions(request.Prompt[i].ProviderOptions, options)
		return true
	}
	return false
}

func markHistory(request *protocol.CallOptions, limit int, options protocol.ProviderOptions) int {
	marked := 0
	for i := len(request.Prompt) - 1; i >= 0 && marked < limit; i-- {
		message := &request.Prompt[i]
		if message.Role != "user" {
			continue
		}
		parts, ok := message.Content.([]protocol.Part)
		if !ok || hasFile(parts) {
			continue
		}
		for j := len(parts) - 1; j >= 0; j-- {
			if parts[j].Type != "text" {
				continue
			}
			parts[j].ProviderOptions = mergeBreakpointOptions(parts[j].ProviderOptions, options)
			message.Content = parts
			marked++
			break
		}
	}
	return marked
}

func hasFile(parts []protocol.Part) bool {
	for _, part := range parts {
		if part.Type == "file" {
			return true
		}
	}
	return false
}

func mergeBreakpointOptions(source, options protocol.ProviderOptions) protocol.ProviderOptions {
	if len(options) == 0 {
		options = protocol.OpenAIResponsesOptions(map[string]any{"promptCacheBreakpoint": map[string]any{"mode": "explicit"}})
	}
	result := cloneOptions(source)
	for namespace, values := range options {
		merged := cloneValues(result[namespace])
		for key, value := range values {
			merged[key] = value
		}
		result[namespace] = merged
	}
	return result
}

func cloneOptions(source protocol.ProviderOptions) protocol.ProviderOptions {
	result := make(protocol.ProviderOptions, len(source)+2)
	for key, values := range source {
		result[key] = cloneValues(values)
	}
	return result
}

func cloneValues(source map[string]any) map[string]any {
	result := make(map[string]any, len(source)+2)
	for key, value := range source {
		result[key] = value
	}
	return result
}
