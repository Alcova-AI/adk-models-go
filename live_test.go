// Copyright 2026 Alcova AI
// Licensed under the Apache License, Version 2.0.
package adkmodels_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"

	adkmodels "github.com/Alcova-AI/adk-models-go"
	adkanthropic "github.com/Alcova-AI/adk-models-go/anthropic"
	adkopenai "github.com/Alcova-AI/adk-models-go/openai"
	adkvercel "github.com/Alcova-AI/adk-models-go/vercel"
	"github.com/anthropics/anthropic-sdk-go"
	anthropicoption "github.com/anthropics/anthropic-sdk-go/option"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"
)

// Run explicitly with AI_GATEWAY_API_KEY and ADK_MODELS_LIVE=1. These synthetic
// requests verify remote acceptance of the Luna workaround replacement.
func TestLunaMinimalLive(t *testing.T) {
	key := os.Getenv("AI_GATEWAY_API_KEY")
	if key == "" || os.Getenv("ADK_MODELS_LIVE") != "1" {
		t.Skip("explicit live integration settings are not set")
	}
	cfg := adkmodels.ModelConfig{CanonicalModel: "gpt-5.6-luna", RequestModel: "openai/gpt-5.6-luna", Vercel: &adkmodels.VercelConfig{}}
	sdk := openai.NewClient(option.WithAPIKey(key), option.WithBaseURL("https://ai-gateway.vercel.sh/v1"))
	responses, err := adkopenai.NewModel(adkopenai.Config{Client: sdk, Model: cfg})
	if err != nil {
		t.Fatal(err)
	}
	native, err := adkvercel.NewModel(adkvercel.Config{APIKey: key, Model: cfg})
	if err != nil {
		t.Fatal(err)
	}
	for name, llm := range map[string]model.LLM{"responses": responses, "native": native} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%t", name, stream), func(t *testing.T) {
				request := &model.LLMRequest{Contents: []*genai.Content{genai.NewContentFromText("Reply with exactly OK.", genai.RoleUser)}, Config: &genai.GenerateContentConfig{MaxOutputTokens: 64, ThinkingConfig: &genai.ThinkingConfig{ThinkingLevel: genai.ThinkingLevelMinimal}}}
				complete := false
				for response, err := range llm.GenerateContent(t.Context(), request, stream) {
					if err != nil {
						t.Fatal(err)
					}
					if response != nil && !response.Partial && response.Content != nil && len(response.Content.Parts) > 0 {
						complete = true
					}
				}
				if !complete {
					t.Fatal("no completed response")
				}
				if request.Config.ThinkingConfig.ThinkingLevel != genai.ThinkingLevelMinimal {
					t.Fatal("caller level changed")
				}
			})
		}
	}
}

// TestGeminiVertexGatewayLive verifies the Anthropic-compatible gateway route,
// including the lowercase thinking-level encoding required by Vertex options.
func TestGeminiVertexGatewayLive(t *testing.T) {
	key := os.Getenv("AI_GATEWAY_API_KEY")
	if key == "" || os.Getenv("ADK_MODELS_LIVE") != "1" {
		t.Skip("explicit live integration settings are not set")
	}
	sdk := anthropic.NewClient(anthropicoption.WithAPIKey(key), anthropicoption.WithBaseURL("https://ai-gateway.vercel.sh"))
	llm, err := adkanthropic.NewModel(adkanthropic.Config{Client: sdk, Model: adkmodels.ModelConfig{CanonicalModel: "gemini-3.7-flash", RequestModel: "google/gemini-3.7-flash", DefaultMaxOutputTokens: 64000, Reasoning: adkmodels.ReasoningConfig{DefaultLevel: genai.ThinkingLevelHigh}, Vercel: &adkmodels.VercelConfig{Only: []string{"vertex"}, ZeroDataRetention: true}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("structured/stream=%t", stream), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			req := &model.LLMRequest{Contents: []*genai.Content{genai.NewContentFromText("Return a JSON object with status equal to OK.", genai.RoleUser)}, Config: &genai.GenerateContentConfig{ThinkingConfig: &genai.ThinkingConfig{ThinkingLevel: genai.ThinkingLevelHigh}, ResponseSchema: &genai.Schema{Type: genai.TypeObject, Properties: map[string]*genai.Schema{"status": {Type: genai.TypeString}}, Required: []string{"status"}}}}
			// The SDK requires streaming at the large default output limit.
			if !stream {
				req.Config.MaxOutputTokens = 4096
			}
			text := ""
			for resp, err := range llm.GenerateContent(ctx, req, stream) {
				if err != nil {
					t.Fatal(err)
				}
				if resp != nil && !resp.Partial && resp.Content != nil {
					for _, part := range resp.Content.Parts {
						if !part.Thought {
							text += part.Text
						}
					}
				}
			}
			var result map[string]string
			if err := json.Unmarshal([]byte(text), &result); err != nil {
				t.Fatal(err)
			}
			if result["status"] != "OK" {
				t.Fatalf("unexpected status %q", result["status"])
			}
		})
	}
}

// TestStreamErrorLiveMatrix verifies that an oversized image (>30,000 OpenAI
// patches) surfaces a concise, readable error (never a raw Zod invalid_union
// dump or bare "openai stream error") across all OpenAI/Vercel routes, both
// streaming and non-streaming.
// Run with: ADK_MODELS_LIVE=1 OPENAI_API_KEY=... AI_GATEWAY_API_KEY=... go test -v -run TestStreamErrorLiveMatrix .
func TestStreamErrorLiveMatrix(t *testing.T) {
	if os.Getenv("ADK_MODELS_LIVE") != "1" {
		t.Skip("ADK_MODELS_LIVE=1 not set")
	}
	openaiKey := os.Getenv("OPENAI_API_KEY")
	vercelKey := os.Getenv("AI_GATEWAY_API_KEY")
	if openaiKey == "" || vercelKey == "" {
		t.Skip("OPENAI_API_KEY and AI_GATEWAY_API_KEY are required")
	}

	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 6000, 6000))
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	oversizedPNG := buf.Bytes()

	directSDK := openai.NewClient(option.WithAPIKey(openaiKey), option.WithMaxRetries(0))
	vercelSDK := openai.NewClient(option.WithAPIKey(vercelKey), option.WithBaseURL("https://ai-gateway.vercel.sh/v1"), option.WithMaxRetries(0))

	directCfg := adkmodels.ModelConfig{CanonicalModel: "gpt-6.1-sol", RequestModel: "gpt-6.1-sol"}
	vercelCfg := adkmodels.ModelConfig{CanonicalModel: "gpt-6.1-sol", RequestModel: "openai/gpt-6.1-sol", Vercel: &adkmodels.VercelConfig{Only: []string{"openai"}, ZeroDataRetention: true}}
	vercelAzureCfg := adkmodels.ModelConfig{CanonicalModel: "gpt-6.1-sol", RequestModel: "openai/gpt-6.1-sol", Vercel: &adkmodels.VercelConfig{Only: []string{"azure"}, ZeroDataRetention: true}}

	directResp, err := adkopenai.NewModel(adkopenai.Config{API: adkopenai.APIResponses, Client: directSDK, Model: directCfg})
	if err != nil {
		t.Fatal(err)
	}
	directChat, err := adkopenai.NewModel(adkopenai.Config{API: adkopenai.APIChatCompletions, Client: directSDK, Model: directCfg})
	if err != nil {
		t.Fatal(err)
	}
	vercelResp, err := adkopenai.NewModel(adkopenai.Config{API: adkopenai.APIResponses, Client: vercelSDK, Model: vercelCfg})
	if err != nil {
		t.Fatal(err)
	}
	vercelChat, err := adkopenai.NewModel(adkopenai.Config{API: adkopenai.APIChatCompletions, Client: vercelSDK, Model: vercelCfg})
	if err != nil {
		t.Fatal(err)
	}
	vercelNativeOpenAI, err := adkvercel.NewModel(adkvercel.Config{APIKey: vercelKey, Model: vercelCfg})
	if err != nil {
		t.Fatal(err)
	}
	vercelNativeAzure, err := adkvercel.NewModel(adkvercel.Config{APIKey: vercelKey, Model: vercelAzureCfg})
	if err != nil {
		t.Fatal(err)
	}

	routes := []struct {
		name              string
		llm               model.LLM
		wantPatchOnStream bool
	}{
		{"direct-openai-responses", directResp, true},
		{"direct-openai-chat", directChat, true},
		{"vercel-openai-responses", vercelResp, false}, // Vercel /v1/responses stream sanitizes to response.failed
		{"vercel-openai-chat", vercelChat, false},      // Vercel /v1/chat/completions stream sanitizes to error chunk
		{"vercel-native-openai", vercelNativeOpenAI, true},
		{"vercel-native-azure", vercelNativeAzure, true},
	}

	for _, rt := range routes {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%t", rt.name, stream), func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
				defer cancel()
				req := &model.LLMRequest{
					Contents: []*genai.Content{{
						Role: genai.RoleUser,
						Parts: []*genai.Part{
							{Text: "Reply with OK."},
							{InlineData: &genai.Blob{MIMEType: "image/png", Data: oversizedPNG}},
						},
					}},
					Config: &genai.GenerateContentConfig{
						MaxOutputTokens: 32,
						ThinkingConfig:  &genai.ThinkingConfig{ThinkingLevel: genai.ThinkingLevelLow},
					},
				}
				var gotErr error
				for _, err := range rt.llm.GenerateContent(ctx, req, stream) {
					if err != nil {
						gotErr = err
					}
				}
				if gotErr == nil {
					t.Fatal("expected error for 6000x6000 (35344-patch) image, got nil")
				}
				msg := gotErr.Error()
				t.Logf("error=%s", msg)
				if strings.Contains(msg, "invalid_union") || strings.Contains(msg, "AI_TypeValidationError") {
					t.Fatalf("leaked raw Zod validation error: %s", msg)
				}
				if strings.Contains(msg, "received error while streaming: {") {
					t.Fatalf("leaked raw ssestream JSON error: %s", msg)
				}
				if msg == "openai stream error" {
					t.Fatalf("dropped nested error message: %s", msg)
				}
				if !stream || rt.wantPatchOnStream {
					if !strings.Contains(msg, "35344 patches") {
						t.Fatalf("expected '35344 patches' in error, got: %s", msg)
					}
				}
			})
		}
	}
}
