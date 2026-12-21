// Copyright 2025 Google LLC
// Modified by Alcova AI, 2026.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package adkopenai

import (
	"encoding/json"
	"fmt"
	converters "github.com/Alcova-AI/adk-models-go/internal/openaiconvert"
	"strings"

	"github.com/Alcova-AI/adk-models-go/internal/discovery"
	"github.com/openai/openai-go/v3/responses"
	"google.golang.org/genai"
)

// streamTranslator helps us process OpenAI streaming events by buffering
// function arguments until a complete function call is received.
type streamTranslator struct {
	messages     map[string]converters.MessageMetadata
	functionArgs map[string]*strings.Builder
	itemToCallID map[string]string
	itemToName   map[string]string
}

func newStreamTranslator() *streamTranslator {
	return &streamTranslator{
		messages:     make(map[string]converters.MessageMetadata),
		functionArgs: make(map[string]*strings.Builder),
		itemToCallID: make(map[string]string),
		itemToName:   make(map[string]string),
	}
}

func (t *streamTranslator) process(evt responses.ResponseStreamEventUnion) (*genai.GenerateContentResponse, error) {
	// We process each incoming OpenAI streaming event and convert it into a
	// generic genai.GenerateContentResponse.
	switch evt.Type {
	case responseOutputTextDelta:
		delta := evt.AsResponseOutputTextDelta()
		if delta.Delta == "" {
			return nil, nil
		}
		// For text deltas, we create a response with a single text part.
		part := &genai.Part{Text: delta.Delta}
		value := t.messages[delta.ItemID]
		value.ID = delta.ItemID
		converters.SetMessageMetadata(part, value)
		return singlePartResponse(part), nil
	case responseReasoningTextDelta:
		delta := evt.AsResponseReasoningTextDelta()
		if delta.Delta == "" {
			return nil, nil
		}
		// Reasoning text deltas are treated as thought parts.
		return singlePartResponse(&genai.Part{Text: delta.Delta, Thought: true}), nil
	case responseReasoningSummaryTextDelta:
		delta := evt.AsResponseReasoningSummaryTextDelta()
		if delta.Delta == "" {
			return nil, nil
		}
		// Reasoning summary deltas are also treated as thought parts.
		return singlePartResponse(&genai.Part{Text: delta.Delta, Thought: true}), nil
	case responseFunctionCallArgumentsDelta:
		delta := evt.AsResponseFunctionCallArgumentsDelta()
		if delta.Delta != "" {
			// We buffer function call arguments as they stream in, identified by ItemID.
			buf := t.buffer(delta.ItemID)
			buf.WriteString(delta.Delta)
		}
		return nil, nil
	case responseFunctionCallArgumentsDone:
		done := evt.AsResponseFunctionCallArgumentsDone()
		// When function call arguments are complete, we emit the full function call.
		part, err := t.emitFunctionCall(done)
		if err != nil {
			return nil, err
		}
		return singlePartResponse(part), nil
	case responseFailed:
		failed := evt.AsResponseFailed()
		return nil, formatOpenAIResponseFailed(failed.Response.Error.Code, failed.Response.Error.Message)
	case errorEvent:
		return nil, formatOpenAIStreamError(evt.Code, evt.Message, evt.RawJSON())
	case responseOutputItemAdded:
		added := evt.AsResponseOutputItemAdded()
		if added.Item.Type == "message" {
			t.messages[added.Item.ID] = converters.MessageMetadata{ID: added.Item.ID, Phase: string(added.Item.Phase)}
		}
		if added.Item.ID != "" && added.Item.CallID != "" {
			t.itemToCallID[added.Item.ID] = added.Item.CallID
		}
		if added.Item.ID != "" && added.Item.Name != "" {
			t.itemToName[added.Item.ID] = added.Item.Name
		}
		return nil, nil
	case responseOutputItemDone:
		item := evt.AsResponseOutputItemDone().Item
		if item.Type == "tool_search_call" {
			part, err := discovery.OpenAISearchPart(item.RawJSON())
			if err != nil {
				return nil, err
			}
			return singlePartResponse(part), nil
		}
		return nil, nil
	case responseOutputTextDone,
		responseReasoningTextDone,
		responseReasoningSummaryTextDone,
		responseCompleted,
		responseIncomplete,
		responseInProgress:
		// Informational events with no part of their own. generateStream reads
		// the finish reason off the terminal ones directly.
		return nil, nil
	default:
		// We ignore any other unknown event types.
		return nil, nil
	}
}

// buffer is a helper that provides a strings.Builder for a given ItemID.
// We use this to accumulate partial function call arguments as they stream in.
func (t *streamTranslator) buffer(id string) *strings.Builder {
	if id == "" {
		id = "default"
	}
	if b, ok := t.functionArgs[id]; ok {
		return b
	}
	b := &strings.Builder{}
	t.functionArgs[id] = b
	return b
}

// emitFunctionCall is called when we receive a "response.function_call_arguments.done" event.
// We construct a genai.Part with a genai.FunctionCall by retrieving the complete,
// buffered function arguments (either from the done event or our functionArgs map)
// and unmarshaling them from JSON. Finally, we clean up the buffered arguments.
func (t *streamTranslator) emitFunctionCall(done responses.ResponseFunctionCallArgumentsDoneEvent) (*genai.Part, error) {
	payload := done.Arguments
	if payload == "" {
		if b, ok := t.functionArgs[done.ItemID]; ok {
			payload = b.String()
		}
	}
	delete(t.functionArgs, done.ItemID)

	callID := done.ItemID
	if mapped, ok := t.itemToCallID[done.ItemID]; ok {
		callID = mapped
	}
	delete(t.itemToCallID, done.ItemID)

	name := t.itemToName[done.ItemID]
	delete(t.itemToName, done.ItemID)

	if payload == "" {
		payload = "{}"
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(payload), &args); err != nil {
		return nil, fmt.Errorf("openai: parse streamed function args: %w", err)
	}
	return &genai.Part{
		FunctionCall: &genai.FunctionCall{
			Name: name,
			ID:   callID,
			Args: args,
		},
	}, nil
}

// formatOpenAIResponseFailed builds a readable error from a response.failed event.
func formatOpenAIResponseFailed(code responses.ResponseErrorCode, message string) error {
	c := strings.TrimSpace(string(code))
	m := strings.TrimSpace(message)
	switch {
	case c != "" && m != "":
		return fmt.Errorf("openai response failed (%s): %s", c, m)
	case m != "":
		return fmt.Errorf("openai response failed: %s", m)
	case c != "":
		return fmt.Errorf("openai response failed (%s)", c)
	default:
		return fmt.Errorf("openai response failed")
	}
}

// formatOpenAIStreamError handles both the top-level Responses SSE error shape
// ({"type":"error","code":"...","message":"..."}) and OpenAI's nested error
// envelope ({"type":"error","error":{"type":"...","code":"...","message":"..."}}).
func formatOpenAIStreamError(code, message, rawJSON string) error {
	errType := ""
	c := strings.TrimSpace(code)
	m := strings.TrimSpace(message)
	if m == "" && rawJSON != "" {
		var envelope struct {
			Error json.RawMessage `json:"error"`
		}
		if json.Unmarshal([]byte(rawJSON), &envelope) == nil && len(envelope.Error) > 0 && string(envelope.Error) != "null" {
			var nested struct {
				Type    string `json:"type"`
				Code    string `json:"code"`
				Message string `json:"message"`
			}
			if json.Unmarshal(envelope.Error, &nested) == nil {
				errType = strings.TrimSpace(nested.Type)
				if c == "" {
					c = strings.TrimSpace(nested.Code)
				}
				m = strings.TrimSpace(nested.Message)
			} else {
				var text string
				if json.Unmarshal(envelope.Error, &text) == nil {
					m = strings.TrimSpace(text)
				}
			}
		}
	}
	label := joinOpenAIErrorLabels(errType, c)
	switch {
	case label != "" && m != "":
		return fmt.Errorf("openai stream error (%s): %s", label, m)
	case m != "":
		return fmt.Errorf("openai stream error: %s", m)
	case label != "":
		return fmt.Errorf("openai stream error (%s)", label)
	default:
		return fmt.Errorf("openai stream error")
	}
}

func joinOpenAIErrorLabels(errType, code string) string {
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

// singlePartResponse wraps one streamed part as a genai response.
//
// The candidate deliberately carries no finish reason: the aggregator treats any
// non-empty one as terminal, and genai.FinishReasonUnspecified is the non-empty
// string "FINISH_REASON_UNSPECIFIED", so setting it marks every delta the end of
// the turn. generateStream reports the real reason on the final response.
func singlePartResponse(part *genai.Part) *genai.GenerateContentResponse {
	if part == nil {
		return nil
	}
	return &genai.GenerateContentResponse{
		Candidates: []*genai.Candidate{
			{
				Content: &genai.Content{
					Role:  string(genai.RoleModel),
					Parts: []*genai.Part{part},
				},
			},
		},
	}
}
