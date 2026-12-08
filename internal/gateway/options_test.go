// Copyright 2026 Alcova AI
// Licensed under the Apache License, Version 2.0.

package gateway

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/Alcova-AI/adk-models-go/internal/family"
	"github.com/openai/openai-go/v3/shared"
	"google.golang.org/genai"

	adkmodels "github.com/Alcova-AI/adk-models-go"
)

func TestGatewayOptionsApplyAllNativeFields(t *testing.T) {

	options := adkmodels.VercelConfig{
		BYOK: map[string][]map[string]any{
			"azure": {{"apiKey": "secret"}},
		},
		Caching:                adkmodels.GatewayCachingAuto,
		DisallowPromptTraining: true,
		Has:                    []adkmodels.GatewayCapability{adkmodels.GatewayCapabilityImplicitCaching, adkmodels.GatewayCapabilityVision},
		IdempotencyKey:         "batch-1",
		Models:                 []string{"openai/gpt-5.6-sol"},
		Only:                   []string{"azure"},
		Order:                  []string{"azure", "openai"},
		ProviderTimeouts:       &adkmodels.GatewayProviderTimeouts{BYOK: map[string]int{"azure": 2_000}},
		QuotaEntityID:          "org-1",
		ServiceTier:            adkmodels.GatewayServiceTierPriority,
		Sort:                   adkmodels.GatewaySortTTFT,
		Tags:                   []string{"operator", "local"},
		User:                   "user-1",
		ZeroDataRetention:      true,
		GatewayOptions:         map[string]any{"futureOption": "preserved"},
	}
	encoded, err := gatewayOptions(options)
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}

	raw, err := json.Marshal(encoded)
	if err != nil {
		t.Fatalf("marshal gateway options: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal gateway options: %v", err)
	}
	for _, key := range []string{
		"byok", "caching", "disallowPromptTraining", "has", "idempotencyKey",
		"models", "only", "order", "providerTimeouts", "quotaEntityId",
		"serviceTier", "sort", "tags", "user", "zeroDataRetention", "futureOption",
	} {
		if _, ok := got[key]; !ok {
			t.Errorf("gateway option %q missing from %#v", key, got)
		}
	}
}

func TestGatewayOptionsRejectInvalidEnums(t *testing.T) {
	tests := []adkmodels.VercelConfig{
		{Caching: "manual"},
		{Has: []adkmodels.GatewayCapability{"audio"}},
		{ServiceTier: "standard"},
		{Sort: "latency"},
	}
	for _, options := range tests {
		if err := options.Validate(); err == nil {
			t.Errorf("Apply(%#v) succeeded, want error", options)
		}
	}
}

func TestGatewayOptionsExplicitlyAllowsRetentionByDefault(t *testing.T) {
	encoded, err := gatewayOptions(adkmodels.VercelConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if encoded["zeroDataRetention"] != false {
		t.Fatalf("default privacy option: %#v", encoded)
	}
}

func TestTypedOpenAIControlsReachGateway(t *testing.T) {
	options, err := Options(adkmodels.VercelConfig{}, family.OpenAI, genai.ThinkingLevelMinimal, true, adkmodels.OpenAIReasoningConfig{Context: shared.ReasoningContextAllTurns, Mode: shared.ReasoningModePro, Summary: shared.ReasoningSummaryDetailed})
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{"store": false, "reasoningEffort": "none", "reasoningContext": "all_turns", "reasoningMode": "pro", "reasoningSummary": "detailed"} {
		if options["openai"][key] != want {
			t.Errorf("%s: %v", key, options["openai"][key])
		}
	}
}

func TestAzureOptionsRetainTypedOpenAIDefaults(t *testing.T) {
	cfg := adkmodels.VercelConfig{ProviderOptions: map[string]map[string]any{
		"azure":  {"customOption": "azure-only"},
		"openai": {"serviceTier": "default"},
	}}
	options, err := Options(cfg, family.OpenAI, genai.ThinkingLevelLow, true, adkmodels.OpenAIReasoningConfig{})
	if err != nil {
		t.Fatal(err)
	}
	azure := options["azure"]
	if azure["store"] != false || azure["reasoningSummary"] != "auto" || azure["reasoningEffort"] != options["openai"]["reasoningEffort"] || azure["customOption"] != "azure-only" || azure["serviceTier"] != nil {
		t.Fatalf("Azure options = %v", azure)
	}
	if len(cfg.ProviderOptions["azure"]) != 1 {
		t.Fatalf("caller options mutated: %v", cfg.ProviderOptions)
	}
}

func TestOpenAIAndAzureRejectCallerOverridesOfTypedOptions(t *testing.T) {
	for _, namespace := range []string{"openai", "azure"} {
		for _, key := range []string{"store", "reasoningEffort", "reasoningSummary"} {
			t.Run(namespace+"."+key, func(t *testing.T) {
				cfg := adkmodels.VercelConfig{ProviderOptions: map[string]map[string]any{
					namespace: {key: nil},
				}}
				_, err := Options(cfg, family.OpenAI, genai.ThinkingLevelLow, true, adkmodels.OpenAIReasoningConfig{})
				if err == nil || !strings.Contains(err.Error(), namespace+"."+key+" conflicts") {
					t.Fatalf("expected rejection of %s.%s, got %v", namespace, key, err)
				}
			})
		}
	}
}

func TestVertexOptionsRetainTypedGeminiThinking(t *testing.T) {
	for _, namespace := range []string{"googleVertex", "vertex"} {
		t.Run(namespace, func(t *testing.T) {
			cfg := adkmodels.VercelConfig{ProviderOptions: map[string]map[string]any{
				namespace: {"labels": map[string]any{"source": "test"}},
				"google":  {"cachedContent": "cached-content"},
			}}
			options, err := Options(cfg, family.Gemini, genai.ThinkingLevelLow, true, adkmodels.OpenAIReasoningConfig{})
			if err != nil {
				t.Fatal(err)
			}
			vertex := options[namespace]
			wantThinking := map[string]any{"thinkingLevel": "low", "includeThoughts": true}
			if !reflect.DeepEqual(vertex["thinkingConfig"], wantThinking) || !reflect.DeepEqual(options["google"]["thinkingConfig"], wantThinking) {
				t.Fatalf("thinking settings = %v", options)
			}
			if vertex["labels"] == nil || vertex["cachedContent"] != nil || len(cfg.ProviderOptions[namespace]) != 1 {
				t.Fatalf("provider options mixed or caller options mutated: %v", options)
			}
			other := "vertex"
			if namespace == other {
				other = "googleVertex"
			}
			if _, exists := options[other]; exists {
				t.Errorf("unexpected %s options would affect provider fallback", other)
			}
		})
	}
}
