// Copyright 2026 Alcova AI
// Licensed under the Apache License, Version 2.0.

package adkvercel

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	adkmodels "github.com/Alcova-AI/adk-models-go"
	"github.com/Alcova-AI/adk-models-go/internal/protocol"
	"github.com/Alcova-AI/adk-models-go/tooldiscovery"
	"github.com/anthropics/anthropic-sdk-go"
	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"
)

func TestNewModelValidatesAnthropicPromptCaching(t *testing.T) {
	_, err := NewModel(Config{
		APIKey: "test",
		Model: adkmodels.ModelConfig{
			CanonicalModel: "claude-opus-5.5",
			RequestModel:   "anthropic/claude-opus-5.5",
			PromptCaching: adkmodels.PromptCachingConfig{
				Anthropic: adkmodels.AnthropicPromptCachingConfig{
					SystemInstruction: &adkmodels.AnthropicCacheBreakpoint{},
				},
			},
		},
	})
	if err == nil {
		t.Fatal("expected validation error for Anthropic cache breakpoints outside manual mode")
	}
}

func TestAnthropicPromptCachingBreakpointsWire(t *testing.T) {
	var captured map[string]any
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
			t.Fatal(err)
		}
		return jsonResponse(r, `{"content":[{"type":"text","text":"OK"}],"finishReason":{"unified":"stop"}}`), nil
	})

	llm, err := NewModel(Config{
		APIKey:     "test",
		HTTPClient: &http.Client{Transport: transport},
		Model: adkmodels.ModelConfig{
			CanonicalModel: "claude-opus-5.5",
			RequestModel:   "anthropic/claude-opus-5.5",
			PromptCaching: adkmodels.PromptCachingConfig{
				Anthropic: adkmodels.AnthropicPromptCachingConfig{
					Mode:                adkmodels.AnthropicPromptCacheManual,
					Tools:               &adkmodels.AnthropicCacheBreakpoint{TTL: anthropic.CacheControlEphemeralTTLTTL1h},
					SystemInstruction:   &adkmodels.AnthropicCacheBreakpoint{TTL: anthropic.CacheControlEphemeralTTLTTL1h},
					ConversationHistory: &adkmodels.AnthropicCacheBreakpoint{},
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	req := &model.LLMRequest{
		Contents: []*genai.Content{
			genai.NewContentFromText("first question", genai.RoleUser),
			{
				Role: genai.RoleModel,
				Parts: []*genai.Part{
					{FunctionCall: &genai.FunctionCall{ID: "call_1", Name: "lookup", Args: map[string]any{"q": "a"}}},
				},
			},
			{
				Role: genai.RoleUser,
				Parts: []*genai.Part{
					{FunctionResponse: &genai.FunctionResponse{ID: "call_1", Name: "lookup", Response: map[string]any{"ok": true}}},
				},
			},
		},
		Config: &genai.GenerateContentConfig{
			SystemInstruction: genai.NewContentFromText("system instructions", genai.RoleUser),
			Tools: []*genai.Tool{{
				FunctionDeclarations: []*genai.FunctionDeclaration{
					{Name: "alpha", Description: "first"},
					{Name: "lookup", Description: "second"},
				},
			}},
		},
	}

	for _, err := range llm.GenerateContent(t.Context(), req, false) {
		if err != nil {
			t.Fatal(err)
		}
	}

	want1h := map[string]any{"anthropic": map[string]any{"cacheControl": map[string]any{"type": "ephemeral", "ttl": "1h"}}}
	want5m := map[string]any{"anthropic": map[string]any{"cacheControl": map[string]any{"type": "ephemeral"}}}

	// 1. Last function tool gets 1h breakpoint; earlier tool untouched.
	tools := captured["tools"].([]any)
	if tools[0].(map[string]any)["providerOptions"] != nil {
		t.Fatalf("first tool unexpectedly marked: %#v", tools[0])
	}
	if got := tools[1].(map[string]any)["providerOptions"]; !reflect.DeepEqual(got, want1h) {
		t.Fatalf("last tool providerOptions = %#v, want %#v", got, want1h)
	}

	// 2. System message gets 1h breakpoint.
	prompt := captured["prompt"].([]any)
	if got := prompt[0].(map[string]any)["providerOptions"]; !reflect.DeepEqual(got, want1h) {
		t.Fatalf("system providerOptions = %#v, want %#v", got, want1h)
	}

	// 3. Penultimate non-system message (assistant tool-call at index 2) gets 5m breakpoint; final tool message untouched.
	assistantParts := prompt[2].(map[string]any)["content"].([]any)
	if got := assistantParts[0].(map[string]any)["providerOptions"]; !reflect.DeepEqual(got, want5m) {
		t.Fatalf("penultimate assistant part providerOptions = %#v, want %#v", got, want5m)
	}
	toolParts := prompt[3].(map[string]any)["content"].([]any)
	if toolParts[0].(map[string]any)["providerOptions"] != nil {
		t.Fatalf("final tool message unexpectedly marked: %#v", toolParts[0])
	}
}

func TestAnthropicPromptCachingToolResultPenultimateAndReasoningSkip(t *testing.T) {
	req := &protocol.CallOptions{
		Prompt: []protocol.Message{
			{Role: "system", Content: "sys"},
			{Role: "user", Content: []protocol.Part{{Type: "text", Text: "start"}}},
			{Role: "assistant", Content: []protocol.Part{{Type: "tool-call", ToolCallID: "c1", ToolName: "t", Input: map[string]any{}}}},
			{Role: "tool", Content: []protocol.Part{{Type: "tool-result", ToolCallID: "c1", ToolName: "t", Output: &protocol.ToolResultOutput{Type: "json", Value: map[string]any{}}}}},
			{Role: "assistant", Content: []protocol.Part{{Type: "reasoning", Text: "thinking"}}},
			{Role: "user", Content: []protocol.Part{{Type: "text", Text: "follow-up"}}},
		},
	}

	applyAnthropicPromptCaching(req, adkmodels.AnthropicPromptCachingConfig{
		Mode:                adkmodels.AnthropicPromptCacheManual,
		ConversationHistory: &adkmodels.AnthropicCacheBreakpoint{},
	}, false, nil, nil)

	// Penultimate non-system message (index 4) is reasoning-only, so marker steps back to tool-result (index 3).
	reasoningParts := req.Prompt[4].Content.([]protocol.Part)
	if reasoningParts[0].ProviderOptions != nil {
		t.Fatalf("reasoning part must not receive cacheControl: %#v", reasoningParts[0].ProviderOptions)
	}
	toolParts := req.Prompt[3].Content.([]protocol.Part)
	want := protocol.ProviderOptions{"anthropic": {"cacheControl": map[string]any{"type": "ephemeral"}}}
	if !reflect.DeepEqual(toolParts[0].ProviderOptions, want) {
		t.Fatalf("tool-result providerOptions = %#v, want %#v", toolParts[0].ProviderOptions, want)
	}
}

func TestAnthropicPromptCachingSkipsDeferredToolsAndMarksSystemBoundary(t *testing.T) {
	index := 0
	var captured map[string]any
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
			t.Fatal(err)
		}
		return jsonResponse(r, `{"content":[{"type":"text","text":"OK"}],"finishReason":{"unified":"stop"}}`), nil
	})

	llm, err := NewModel(Config{
		APIKey:     "test",
		HTTPClient: &http.Client{Transport: transport},
		Model: adkmodels.ModelConfig{
			CanonicalModel: "claude-opus-5.5",
			RequestModel:   "anthropic/claude-opus-5.5",
			ToolDiscovery:  tooldiscovery.Native,
			PromptCaching: adkmodels.PromptCachingConfig{
				SystemInstructionPartIndex: &index,
				Anthropic: adkmodels.AnthropicPromptCachingConfig{
					Mode:              adkmodels.AnthropicPromptCacheManual,
					Tools:             &adkmodels.AnthropicCacheBreakpoint{TTL: anthropic.CacheControlEphemeralTTLTTL1h},
					SystemInstruction: &adkmodels.AnthropicCacheBreakpoint{TTL: anthropic.CacheControlEphemeralTTLTTL1h},
					Auto:              &adkmodels.AnthropicCacheBreakpoint{},
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := tooldiscovery.WithCatalog(t.Context(), tooldiscovery.Catalog{
		SearchTool:    "find_tools",
		AlwaysLoaded:  []string{"find_tools"},
		ResolveResult: func(map[string]any) ([]string, error) { return []string{"z_deferred_tool"}, nil },
	})
	req := &model.LLMRequest{
		Contents: []*genai.Content{genai.NewContentFromText("hello", genai.RoleUser)},
		Config: &genai.GenerateContentConfig{
			SystemInstruction: &genai.Content{Parts: []*genai.Part{{Text: "static prefix"}, {Text: "dynamic suffix"}}},
			Tools: []*genai.Tool{{
				FunctionDeclarations: []*genai.FunctionDeclaration{
					{Name: "find_tools", Description: "search"},
					{Name: "z_deferred_tool", Description: "deferred"},
				},
			}},
		},
	}

	for _, err := range llm.GenerateContent(ctx, req, false) {
		if err != nil {
			t.Fatal(err)
		}
	}

	want1h := map[string]any{"anthropic": map[string]any{"cacheControl": map[string]any{"type": "ephemeral", "ttl": "1h"}}}

	// Non-deferred tool gets cacheControl; trailing deferred tool keeps only deferLoading.
	toolsByName := map[string]map[string]any{}
	for _, raw := range captured["tools"].([]any) {
		tool := raw.(map[string]any)
		toolsByName[tool["name"].(string)] = tool
	}
	if got := toolsByName["find_tools"]["providerOptions"]; !reflect.DeepEqual(got, want1h) {
		t.Fatalf("always-loaded tool providerOptions = %#v, want %#v", got, want1h)
	}
	if got := toolsByName["z_deferred_tool"]["providerOptions"]; !reflect.DeepEqual(got, map[string]any{"anthropic": map[string]any{"deferLoading": true}}) {
		t.Fatalf("deferred tool providerOptions = %#v, want deferLoading only", got)
	}

	// System boundary marks first system block only.
	prompt := captured["prompt"].([]any)
	if got := prompt[0].(map[string]any)["providerOptions"]; !reflect.DeepEqual(got, want1h) {
		t.Fatalf("static system prefix providerOptions = %#v, want %#v", got, want1h)
	}
	if prompt[1].(map[string]any)["providerOptions"] != nil {
		t.Fatalf("dynamic system suffix unexpectedly marked: %#v", prompt[1])
	}

	// Auto sets top-level providerOptions.anthropic.cacheControl.
	anthOpts := captured["providerOptions"].(map[string]any)["anthropic"].(map[string]any)
	if got := anthOpts["cacheControl"]; !reflect.DeepEqual(got, map[string]any{"type": "ephemeral"}) {
		t.Fatalf("top-level anthropic.cacheControl = %#v", got)
	}
}

func TestAnthropicPromptCachingRejectsConflictingRawAutoCacheControl(t *testing.T) {
	_, err := NewModel(Config{
		APIKey: "key",
		Model: adkmodels.ModelConfig{
			CanonicalModel: "claude-opus-5-5",
			RequestModel:   "anthropic/claude-opus-5.5",
			Vercel: &adkmodels.VercelConfig{
				ProviderOptions: map[string]map[string]any{
					"anthropic": {"cacheControl": map[string]any{"type": "ephemeral"}},
				},
			},
			PromptCaching: adkmodels.PromptCachingConfig{
				Anthropic: adkmodels.AnthropicPromptCachingConfig{
					Mode: adkmodels.AnthropicPromptCacheManual,
					Auto: &adkmodels.AnthropicCacheBreakpoint{},
				},
			},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "anthropic.cacheControl conflicts") {
		t.Fatalf("NewModel() err = %v, want anthropic.cacheControl conflict", err)
	}
}

func TestAnthropicPromptCachingClonesConfigBreakpoints(t *testing.T) {
	var captured map[string]any
	transport := roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if err := json.NewDecoder(request.Body).Decode(&captured); err != nil {
			t.Fatal(err)
		}
		return jsonResponse(request, `{"content":[{"type":"text","text":"ok"}],"finishReason":{"unified":"stop"}}`), nil
	})
	sysBP := &adkmodels.AnthropicCacheBreakpoint{TTL: anthropic.CacheControlEphemeralTTLTTL1h}
	llm, err := NewModel(Config{
		APIKey:     "key",
		HTTPClient: &http.Client{Transport: transport},
		Model: adkmodels.ModelConfig{
			CanonicalModel: "claude-opus-5-5",
			RequestModel:   "anthropic/claude-opus-5.5",
			PromptCaching: adkmodels.PromptCachingConfig{
				Anthropic: adkmodels.AnthropicPromptCachingConfig{
					Mode:              adkmodels.AnthropicPromptCacheManual,
					SystemInstruction: sysBP,
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("NewModel() error = %v", err)
	}
	// Mutate caller's breakpoint after NewModel; cached model config must remain isolated.
	sysBP.TTL = ""
	req := &model.LLMRequest{
		Contents: []*genai.Content{genai.NewContentFromText("hello", genai.RoleUser)},
		Config:   &genai.GenerateContentConfig{SystemInstruction: genai.NewContentFromText("sys", genai.RoleUser)},
	}
	for _, err := range llm.GenerateContent(t.Context(), req, false) {
		if err != nil {
			t.Fatal(err)
		}
	}
	want1h := map[string]any{"anthropic": map[string]any{"cacheControl": map[string]any{"type": "ephemeral", "ttl": "1h"}}}
	prompt := captured["prompt"].([]any)
	if got := prompt[0].(map[string]any)["providerOptions"]; !reflect.DeepEqual(got, want1h) {
		t.Fatalf("system providerOptions = %#v, want %#v", got, want1h)
	}
}
