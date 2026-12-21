// Copyright 2026 Alcova AI
// Licensed under the Apache License, Version 2.0.

package adkvercel

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"iter"
	"maps"
	"strings"

	adkmodels "github.com/Alcova-AI/adk-models-go"
	"github.com/Alcova-AI/adk-models-go/internal/metadata"

	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"

	"github.com/Alcova-AI/adk-models-go/internal/protocol"
)

func (m *gatewayModel) generateStream(ctx context.Context, options protocol.CallOptions, includeThoughts bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		response, err := m.post(ctx, options, true)
		if err != nil {
			yield(nil, err)
			return
		}
		defer func() { _ = response.Body.Close() }()
		if err := checkGatewayResponse(response); err != nil {
			yield(nil, err)
			return
		}
		state := newStreamState()
		err = readSSE(response.Body, func(data []byte) error {
			if string(data) == "[DONE]" {
				return nil
			}
			var part protocol.StreamPart
			if err := json.Unmarshal(data, &part); err != nil {
				return fmt.Errorf("vercel: decode stream part: %w", err)
			}
			converted, terminal, err := state.convert(part, includeThoughts)
			if err != nil {
				return err
			}
			if converted != nil && !yield(converted, nil) {
				return errConsumerStopped
			}
			if terminal {
				state.finished = true
			}
			return nil
		})
		if err == errConsumerStopped {
			return
		}
		if err != nil {
			yield(nil, err)
			return
		}
		if !state.finished {
			yield(nil, ErrMissingFinish)
		}
	}
}

var errConsumerStopped = fmt.Errorf("consumer stopped")

type streamState struct {
	sources           []*genai.GroundingChunk
	content           []*genai.Part
	textParts         map[string]*genai.Part
	reasoning         map[string]*strings.Builder
	reasoningParts    map[string]*genai.Part
	reasoningMetadata map[string]map[string]any
	responseID        string
	modelID           string
	finished          bool
}

func newStreamState() streamState {
	state := streamState{}
	state.initialize()
	return state
}

func (s *streamState) initialize() {
	if s.textParts == nil {
		s.textParts = map[string]*genai.Part{}
	}
	if s.reasoning == nil {
		s.reasoning = map[string]*strings.Builder{}
	}
	if s.reasoningParts == nil {
		s.reasoningParts = map[string]*genai.Part{}
	}
	if s.reasoningMetadata == nil {
		s.reasoningMetadata = map[string]map[string]any{}
	}
}

func (s *streamState) convert(part protocol.StreamPart, includeThoughts bool) (*model.LLMResponse, bool, error) {
	s.initialize()
	switch part.Type {
	case "stream-start", "ping", "tool-input-start", "tool-input-delta", "tool-input-end", "raw":
		return nil, false, nil
	case "custom":
		if isMetadataOnlyCustomPart(part.Kind) {
			return nil, false, nil
		}
		if part.Kind != "" {
			return nil, false, fmt.Errorf("%w %q (kind %q)", ErrUnknownStreamPart, part.Type, part.Kind)
		}
		return nil, false, fmt.Errorf("%w %q", ErrUnknownStreamPart, part.Type)
	case "source":
		if source := webSource(part.SourceType, part.URL, part.Title); source != nil {
			s.sources = append(s.sources, source)
		}
		return nil, false, nil
	case "text-start":
		text := s.startText(part.ID)
		attachTextMetadata(text, part.ID, part.ProviderMetadata)
		return nil, false, nil
	case "text-end":
		if text := s.textParts[part.ID]; text != nil {
			attachTextMetadata(text, part.ID, part.ProviderMetadata)
		}
		delete(s.textParts, part.ID)
		return nil, false, nil
	case "response-metadata":
		s.modelID = part.ModelID
		s.responseID = part.ID
		return nil, false, nil
	case "text-delta":
		text := s.startText(part.ID)
		attachTextMetadata(text, part.ID, part.ProviderMetadata)
		if part.Delta == "" {
			return nil, false, nil
		}
		text.Text += part.Delta
		return partial(&genai.Part{Text: part.Delta, PartMetadata: maps.Clone(text.PartMetadata)}), false, nil
	case "reasoning-start":
		s.reasoning[part.ID] = &strings.Builder{}
		reasoningPart := &genai.Part{Thought: true}
		s.reasoningParts[part.ID] = reasoningPart
		s.content = append(s.content, reasoningPart)
		s.reasoningMetadata[part.ID] = part.ProviderMetadata
		return nil, false, nil
	case "reasoning-delta":
		builder := s.reasoning[part.ID]
		if builder == nil {
			builder = &strings.Builder{}
			s.reasoning[part.ID] = builder
			reasoningPart := &genai.Part{Thought: true}
			s.reasoningParts[part.ID] = reasoningPart
			s.content = append(s.content, reasoningPart)
		}
		builder.WriteString(part.Delta)
		if includeThoughts {
			s.reasoningParts[part.ID].Text += part.Delta
		}
		if includeThoughts && part.Delta != "" {
			return partial(&genai.Part{Text: part.Delta, Thought: true}), false, nil
		}
		return nil, false, nil
	case "reasoning-end":
		builder := s.reasoning[part.ID]
		metadata := mergeMetadata(s.reasoningMetadata[part.ID], part.ProviderMetadata)
		output := protocol.OutputPart{Type: "reasoning", ID: part.ID, ProviderMetadata: metadata}
		if builder != nil {
			output.Text = builder.String()
		}
		signature, err := encodeReasoningPart(output)
		delete(s.reasoning, part.ID)
		delete(s.reasoningMetadata, part.ID)
		if err != nil {
			return nil, false, err
		}
		reasoningPart := s.reasoningParts[part.ID]
		if reasoningPart == nil {
			reasoningPart = &genai.Part{Thought: true}
			s.content = append(s.content, reasoningPart)
		}
		reasoningPart.ThoughtSignature = signature
		if includeThoughts {
			reasoningPart.Text = output.Text
		}
		return partial(&genai.Part{Thought: true, ThoughtSignature: signature}), false, nil
	case "tool-call":
		converted, err := convertOutputPart(protocol.OutputPart{Type: part.Type, ToolCallID: part.ToolCallID, ToolName: part.ToolName, Input: part.Input, ProviderMetadata: part.ProviderMetadata}, includeThoughts)
		if err != nil {
			return nil, false, err
		}
		s.content = append(s.content, converted)
		return partial(converted), false, nil
	case "tool-result":
		converted, err := convertOutputPart(protocol.OutputPart{Type: part.Type, ToolCallID: part.ToolCallID, ToolName: part.ToolName, Result: part.Result, IsError: part.IsError}, includeThoughts)
		if err != nil {
			return nil, false, err
		}
		s.content = append(s.content, converted)
		return partial(converted), false, nil
	case "file", "reasoning-file":
		converted, err := convertOutputPart(protocol.OutputPart{Type: part.Type, MediaType: part.MediaType, Data: part.Data}, includeThoughts)
		if err != nil {
			return nil, false, err
		}
		s.content = append(s.content, converted)
		return partial(converted), false, nil
	case "finish":
		response := &model.LLMResponse{Content: &genai.Content{Role: string(genai.RoleModel), Parts: s.content}, FinishReason: finishReason(part.FinishReason), UsageMetadata: usageMetadata(part.Usage), ModelVersion: s.modelID, TurnComplete: true}
		grounding, err := groundingMetadata(part.ProviderMetadata, s.sources)
		if err != nil {
			return nil, false, err
		}
		response.GroundingMetadata = grounding
		attachMetadata(response, part.ProviderMetadata, part.Usage)
		parsed, _ := adkmodels.MetadataFromResponse(response)
		parsed.ResponseID = s.responseID
		metadata.Attach(response, parsed)
		return response, true, nil
	case "error":
		return nil, false, formatStreamError(part.Error)
	default:
		return nil, false, fmt.Errorf("%w %q", ErrUnknownStreamPart, part.Type)
	}
}

func (s *streamState) startText(id string) *genai.Part {
	if text := s.textParts[id]; text != nil {
		return text
	}
	text := &genai.Part{}
	s.textParts[id] = text
	s.content = append(s.content, text)
	return text
}

func mergeMetadata(values ...map[string]any) map[string]any {
	var result map[string]any
	for _, value := range values {
		for namespace, raw := range value {
			if result == nil {
				result = make(map[string]any)
			}
			incoming, incomingIsMap := raw.(map[string]any)
			current, currentIsMap := result[namespace].(map[string]any)
			if !incomingIsMap || !currentIsMap {
				result[namespace] = raw
				continue
			}
			merged := make(map[string]any, len(current)+len(incoming))
			for key, item := range current {
				merged[key] = item
			}
			for key, item := range incoming {
				merged[key] = item
			}
			result[namespace] = merged
		}
	}
	return result
}

func partial(part *genai.Part) *model.LLMResponse {
	return &model.LLMResponse{Content: &genai.Content{Role: string(genai.RoleModel), Parts: []*genai.Part{part}}, Partial: true}
}

// formatStreamError surfaces the underlying provider/gateway error cleanly
// instead of dumping large Zod union validation traces from Vercel's
// AI_TypeValidationError wrappers (which error trackers often truncate before
// reaching the actual upstream error in "value").
func formatStreamError(value any) error {
	switch v := value.(type) {
	case string:
		if s := strings.TrimSpace(v); s != "" {
			return fmt.Errorf("vercel: stream error: %s", s)
		}
	case map[string]any:
		if name, _ := v["name"].(string); name == "AI_TypeValidationError" {
			if inner, ok := v["value"].(map[string]any); ok {
				if errType, code, msg := extractNestedError(inner); msg != "" || code != "" {
					return formatTaggedStreamError(errType, code, msg)
				}
			}
			if v["value"] != nil {
				rawVal, _ := json.Marshal(v["value"])
				return fmt.Errorf("vercel: stream error (AI_TypeValidationError): unexpected chunk %s", rawVal)
			}
		}
		if errType, code, msg := extractNestedError(v); msg != "" {
			return formatTaggedStreamError(errType, code, msg)
		}
	}
	raw, _ := json.Marshal(value)
	return fmt.Errorf("vercel: stream error: %s", raw)
}

func formatTaggedStreamError(errType, code, msg string) error {
	label := joinErrorLabels(errType, code)
	switch {
	case label != "" && msg != "":
		return fmt.Errorf("vercel: stream error (%s): %s", label, msg)
	case msg != "":
		return fmt.Errorf("vercel: stream error: %s", msg)
	case label != "":
		return fmt.Errorf("vercel: stream error (%s)", label)
	default:
		return fmt.Errorf("vercel: stream error")
	}
}

func joinErrorLabels(errType, code string) string {
	errType = strings.TrimSpace(errType)
	code = strings.TrimSpace(code)
	if errType == "error" {
		errType = ""
	}
	switch {
	case errType != "" && code != "" && errType != code:
		return errType + "/" + code
	case code != "":
		return code
	default:
		return errType
	}
}

func extractNestedError(m map[string]any) (errType, code, msg string) {
	if nested, ok := m["error"].(map[string]any); ok {
		if t, c, message := extractErrorFields(nested); message != "" || c != "" || t != "" {
			return t, c, message
		}
	} else if s, ok := m["error"].(string); ok && strings.TrimSpace(s) != "" {
		return "", stringField(m, "code"), strings.TrimSpace(s)
	}
	if data, ok := m["data"].(map[string]any); ok {
		if nested, ok := data["error"].(map[string]any); ok {
			if t, c, message := extractErrorFields(nested); message != "" || c != "" || t != "" {
				if c == "" {
					c = stringField(m, "code")
				}
				return t, c, message
			}
		}
	}
	return extractErrorFields(m)
}

func extractErrorFields(m map[string]any) (errType, code, msg string) {
	errType = stringField(m, "type")
	if errType == "error" {
		errType = ""
	}
	return errType, stringField(m, "code"), stringField(m, "message")
}

func stringField(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return strings.TrimSpace(s)
}

func readSSE(reader io.Reader, consume func([]byte) error) error {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	var data []string
	flush := func() error {
		if len(data) == 0 {
			return nil
		}
		joined := []byte(strings.Join(data, "\n"))
		data = nil
		return consume(joined)
	}
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if err := flush(); err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			data = append(data, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("vercel: read stream: %w", err)
	}
	return flush()
}
