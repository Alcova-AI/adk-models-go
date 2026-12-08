// Copyright 2026 Alcova AI
// Licensed under the Apache License, Version 2.0.

package openai

import (
	"reflect"
	"strings"
	"testing"

	adkmodels "github.com/Alcova-AI/adk-models-go"

	"github.com/Alcova-AI/adk-models-go/internal/protocol"
)

func TestExplicitCachingKeepsRollingConversationBoundaries(t *testing.T) {
	request := protocol.CallOptions{Prompt: []protocol.Message{
		{Role: "system", Content: "prompt"},
		textMessage("user", "message A"),
		textMessage("assistant", "response B"),
		textMessage("user", "message C"),
		textMessage("assistant", "response D"),
		textMessage("user", "message E"),
		{Role: "user", Content: []protocol.Part{
			{Type: "text", Text: "runtime files"},
			{Type: "file", MediaType: "application/pdf", Data: &protocol.FileData{Type: "data", Data: "cGRm"}},
		}},
	}, ProviderOptions: protocol.ProviderOptions{"openai": {
		"store": false, "reasoningSummary": "auto",
	}, "azure": {"parallelToolCalls": false}}}
	options := Options{
		PromptCaching: adkmodels.OpenAIPromptCachingConfig{
			Mode: adkmodels.OpenAIPromptCacheExplicit, Key: "session-agent",
			SystemInstruction: &adkmodels.OpenAICacheBreakpoint{}, ConversationHistory: &adkmodels.OpenAICacheBreakpoint{},
		},
	}
	if err := options.Apply(&request); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	for _, provider := range []string{"openai", "azure"} {
		values := request.ProviderOptions[provider]
		if values["promptCacheKey"] != "session-agent" || !reflect.DeepEqual(values["promptCacheOptions"], map[string]any{"mode": "explicit", "ttl": "30m"}) {
			t.Fatalf("%s cache settings = %v", provider, values)
		}
		for _, options := range []protocol.ProviderOptions{
			request.Prompt[0].ProviderOptions,
			request.Prompt[1].Content.([]protocol.Part)[0].ProviderOptions,
			request.Prompt[3].Content.([]protocol.Part)[0].ProviderOptions,
			request.Prompt[5].Content.([]protocol.Part)[0].ProviderOptions,
		} {
			if !reflect.DeepEqual(options[provider]["promptCacheBreakpoint"], map[string]any{"mode": "explicit"}) {
				t.Errorf("%s breakpoint missing: %v", provider, options)
			}
		}
	}
	if options := request.ProviderOptions["openai"]; options["store"] != false || options["reasoningSummary"] != "auto" {
		t.Fatalf("OpenAI reasoning and storage settings changed: %v", options)
	}
	if request.ProviderOptions["azure"]["parallelToolCalls"] != false {
		t.Fatal("Azure-specific options changed")
	}
	if request.Prompt[6].Content.([]protocol.Part)[0].ProviderOptions != nil {
		t.Fatal("runtime file message was marked")
	}
}

func TestImplicitCachingLeavesThreeExplicitSlots(t *testing.T) {
	request := protocol.CallOptions{Prompt: []protocol.Message{
		textMessage("user", "A"), textMessage("user", "B"), textMessage("user", "C"), textMessage("user", "D"),
	}}
	err := (Options{PromptCaching: adkmodels.OpenAIPromptCachingConfig{Mode: adkmodels.OpenAIPromptCacheImplicit, ConversationHistory: &adkmodels.OpenAICacheBreakpoint{}}}).Apply(&request)
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if _, exists := request.ProviderOptions["azure"]; exists {
		t.Fatal("typed caching masked the OpenAI fallback with a new Azure options object")
	}
	for i, message := range request.Prompt {
		part := message.Content.([]protocol.Part)[0]
		for _, provider := range []string{"openai", "azure"} {
			if _, marked := part.ProviderOptions[provider]["promptCacheBreakpoint"]; marked != (i > 0) {
				t.Errorf("%s history message %d marked = %t", provider, i, marked)
			}
		}
	}
}

func textMessage(role, text string) protocol.Message {
	return protocol.Message{Role: role, Content: []protocol.Part{{Type: "text", Text: text}}}
}

func TestTypedCacheSettingsConflictWithRawOptions(t *testing.T) {
	for _, tt := range []struct {
		key   string
		cache adkmodels.OpenAIPromptCachingConfig
	}{
		{"promptCacheKey", adkmodels.OpenAIPromptCachingConfig{Key: "typed"}},
		{"promptCacheOptions", adkmodels.OpenAIPromptCachingConfig{Mode: adkmodels.OpenAIPromptCacheExplicit}},
	} {
		for _, provider := range []string{"openai", "azure"} {
			t.Run(provider+"."+tt.key, func(t *testing.T) {
				req := protocol.CallOptions{ProviderOptions: protocol.ProviderOptions{provider: {tt.key: "raw"}}}
				err := (Options{PromptCaching: tt.cache}).Apply(&req)
				if err == nil || !strings.Contains(err.Error(), provider+"."+tt.key) {
					t.Fatalf("expected conflict for %s.%s, got %v", provider, tt.key, err)
				}
				if len(req.ProviderOptions) != 1 || req.ProviderOptions[provider][tt.key] != "raw" {
					t.Fatalf("failed cache settings update changed provider options: %v", req.ProviderOptions)
				}
			})
		}
	}
}
