// Copyright 2026 Alcova AI
// Licensed under the Apache License, Version 2.0.

package adkvercel

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	converters "github.com/Alcova-AI/adk-models-go/internal/openaiconvert"
	"math"
	"strings"

	"github.com/Alcova-AI/adk-models-go/internal/discovery"

	adkmodels "github.com/Alcova-AI/adk-models-go"
	"github.com/Alcova-AI/adk-models-go/internal/metadata"

	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"

	"github.com/Alcova-AI/adk-models-go/internal/protocol"
)

func convertGenerateResult(result protocol.GenerateResult, includeThoughts bool) (*model.LLMResponse, error) {
	parts := make([]*genai.Part, 0, len(result.Content))
	var sources []*genai.GroundingChunk
	for _, output := range result.Content {
		if output.Type == "source" {
			if source := webSource(output.SourceType, output.URL, output.Title); source != nil {
				sources = append(sources, source)
			}
			continue
		}
		if output.Type == "custom" && isMetadataOnlyCustomPart(output.Kind) {
			continue
		}
		part, err := convertOutputPart(output, includeThoughts)
		if err != nil {
			return nil, err
		}
		parts = append(parts, part)
	}
	response := &model.LLMResponse{
		Content:      &genai.Content{Role: string(genai.RoleModel), Parts: parts},
		FinishReason: finishReason(result.FinishReason), UsageMetadata: usageMetadata(result.Usage),
		TurnComplete: true,
	}
	if result.Response != nil {
		response.ModelVersion = result.Response.ModelID
	}
	grounding, err := groundingMetadata(result.ProviderMetadata, sources)
	if err != nil {
		return nil, err
	}
	response.GroundingMetadata = grounding
	attachMetadata(response, result.ProviderMetadata, result.Usage)
	if result.Response != nil {
		parsed, _ := adkmodels.MetadataFromResponse(response)
		parsed.ResponseID = result.Response.ID
		metadata.Attach(response, parsed)
	}
	return response, nil
}

func convertOutputPart(output protocol.OutputPart, includeThoughts bool) (*genai.Part, error) {
	switch output.Type {
	case "text":
		part := &genai.Part{Text: output.Text}
		attachTextMetadata(part, output.ID, output.ProviderMetadata)
		return part, nil
	case "reasoning":
		signature, err := encodeReasoningPart(output)
		if err != nil {
			return nil, err
		}
		part := &genai.Part{Thought: true, ThoughtSignature: signature}
		if includeThoughts {
			part.Text = output.Text
		}
		return part, nil
	case "tool-call":
		args := map[string]any{}
		if output.Input != "" {
			if err := json.Unmarshal([]byte(output.Input), &args); err != nil {
				return nil, &ToolInputError{ToolCallID: output.ToolCallID, ToolName: output.ToolName, RawInput: output.Input, Err: err}
			}
		}
		part := &genai.Part{FunctionCall: &genai.FunctionCall{ID: output.ToolCallID, Name: output.ToolName, Args: args}}
		for _, provider := range []string{"openai", "azure"} {
			m, _ := output.ProviderMetadata[provider].(map[string]any)
			ns, _ := m["namespace"].(string)
			itemID, _ := m["itemId"].(string)
			if strings.HasPrefix(itemID, "tsc") || strings.HasPrefix(ns, "adk_discovery_") {
				// Discovery matches saved calls by model family. Azure uses OpenAI Responses.
				part.PartMetadata = map[string]any{discovery.MetadataKey: map[string]any{"provider": "openai", "item_id": itemID, "namespace": ns}}
				break
			}
		}
		return part, nil
	case "tool-result":
		return &genai.Part{FunctionResponse: &genai.FunctionResponse{ID: output.ToolCallID, Name: output.ToolName, Response: map[string]any{"result": output.Result}}}, nil
	case "file", "reasoning-file":
		return outputFile(output)
	case "custom":
		if output.Kind != "" {
			return nil, fmt.Errorf("vercel: unsupported Language Model V4 content type %q (kind %q)", output.Type, output.Kind)
		}
		return nil, fmt.Errorf("vercel: unsupported Language Model V4 content type %q", output.Type)
	default:
		return nil, fmt.Errorf("vercel: unsupported Language Model V4 content type %q", output.Type)
	}
}

// isMetadataOnlyCustomPart reports whether a Language Model V4 custom part
// carries only lifecycle metadata and neither model output nor replayable
// provider state.
//
// @ai-sdk/anthropic emits "anthropic.message_start" unconditionally on every
// streaming Anthropic and Bedrock turn with initial message metadata and
// partial usage that response-metadata and finish supersede; prompt replay
// ignores it. Other custom kinds (such as "anthropic.container_upload",
// "anthropic.fallback", and "openai.compaction") carry output or replayable
// state and remain rejected until supported.
func isMetadataOnlyCustomPart(kind string) bool {
	return kind == "anthropic.message_start"
}

func outputFile(output protocol.OutputPart) (*genai.Part, error) {
	if output.Data == nil {
		return nil, fmt.Errorf("vercel: output file has no data")
	}
	switch output.Data.Type {
	case "data":
		data, err := base64.StdEncoding.DecodeString(output.Data.Data)
		if err != nil {
			return nil, fmt.Errorf("vercel: decode output file: %w", err)
		}
		return &genai.Part{InlineData: &genai.Blob{Data: data, MIMEType: output.MediaType}}, nil
	case "url":
		return &genai.Part{FileData: &genai.FileData{FileURI: output.Data.URL, MIMEType: output.MediaType}}, nil
	default:
		return nil, fmt.Errorf("vercel: unsupported output file data type %q", output.Data.Type)
	}
}

func finishReason(reason protocol.FinishReason) genai.FinishReason {
	switch reason.Unified {
	case "stop", "tool-calls":
		return genai.FinishReasonStop
	case "length":
		return genai.FinishReasonMaxTokens
	case "content-filter":
		return genai.FinishReasonSafety
	default:
		return genai.FinishReasonOther
	}
}

func usageMetadata(usage protocol.Usage) *genai.GenerateContentResponseUsageMetadata {
	input := valueOrZero(usage.InputTokens.Total)
	output := valueOrZero(usage.OutputTokens.Total)
	return &genai.GenerateContentResponseUsageMetadata{
		PromptTokenCount: safeInt32(input), CandidatesTokenCount: safeInt32(output),
		TotalTokenCount: safeInt32(input + output), CachedContentTokenCount: safeInt32(valueOrZero(usage.InputTokens.CacheRead)),
		ThoughtsTokenCount:      safeInt32(valueOrZero(usage.OutputTokens.Reasoning)),
		PromptTokensDetails:     []*genai.ModalityTokenCount{{Modality: genai.MediaModalityText, TokenCount: safeInt32(input)}},
		CandidatesTokensDetails: []*genai.ModalityTokenCount{{Modality: genai.MediaModalityText, TokenCount: safeInt32(output)}},
	}
}

func valueOrZero(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

func safeInt32(value int64) int32 {
	if value > math.MaxInt32 {
		return math.MaxInt32
	}
	if value < math.MinInt32 {
		return math.MinInt32
	}
	return int32(value)
}

func attachMetadata(response *model.LLMResponse, providerMetadata map[string]any, usage protocol.Usage) {
	if response == nil {
		return
	}
	parsed, ok := responseMetadata(providerMetadata, usage)
	if !ok {
		return
	}
	if response.CustomMetadata == nil {
		response.CustomMetadata = map[string]any{}
	}
	metadata.Attach(response, parsed)
}

func attachTextMetadata(part *genai.Part, id string, providers map[string]any) {
	for _, provider := range []string{"openai", "azure"} {
		fields, ok := providers[provider].(map[string]any)
		if !ok || len(fields) == 0 {
			continue
		}
		value, _ := converters.MessageMetadataFromPart(part)
		if itemID, ok := fields["itemId"].(string); ok && itemID != "" {
			value.ID = itemID
		} else if value.ID == "" {
			value.ID = id
		}
		if phase, ok := fields["phase"].(string); ok && phase != "" {
			value.Phase = phase
		}
		converters.SetMessageMetadata(part, value)
		return
	}
}
