// Copyright 2026 Alcova AI
// Licensed under the Apache License, Version 2.0.

package adkvercel

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Alcova-AI/adk-models-go/internal/discovery"
	converters "github.com/Alcova-AI/adk-models-go/internal/openaiconvert"
	"github.com/Alcova-AI/adk-models-go/internal/protocol"
	"google.golang.org/genai"
)

func TestNativeMessagePhaseHistoryRoundTrip(t *testing.T) {
	for _, source := range []string{"openai", "azure"} {
		t.Run(source, func(t *testing.T) { testNativeMessagePhaseHistoryRoundTrip(t, source) })
	}
}

func testNativeMessagePhaseHistoryRoundTrip(t *testing.T, source string) {
	var result protocol.GenerateResult
	if err := json.Unmarshal([]byte(strings.ReplaceAll(`{"content":[{"type":"text","text":"checking","providerMetadata":{"openai":{"itemId":"msg_c","phase":"commentary"}}},{"type":"text","text":"answer ","providerMetadata":{"openai":{"itemId":"msg_f","phase":"final_answer"}}},{"type":"text","text":"complete","providerMetadata":{"openai":{"itemId":"msg_f","phase":"final_answer"}}},{"type":"text","text":"another message","providerMetadata":{"openai":{"itemId":"msg_f2","phase":"final_answer"}}}]}`, "openai", source)), &result); err != nil {
		t.Fatal(err)
	}
	response, err := convertGenerateResult(result, false)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(response.Content)
	if err != nil {
		t.Fatal(err)
	}
	var content genai.Content
	if err := json.Unmarshal(data, &content); err != nil {
		t.Fatal(err)
	}
	messages, err := convertContents([]*genai.Content{&content})
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 3 {
		t.Fatalf("want 3 messages, got %#v", messages)
	}
	for i, message := range messages {
		parts := message.Content.([]protocol.Part)
		id, phase, wantText := "msg_c", "commentary", "checking"
		if i == 1 {
			id, phase, wantText = "msg_f", "final_answer", "answer complete"
		}
		if i == 2 {
			id, phase, wantText = "msg_f2", "final_answer", "another message"
		}
		if len(parts) != 1 || parts[0].Text != wantText {
			t.Fatalf("message %d fragments=%#v", i, parts)
		}
		for _, part := range parts {
			options := part.ProviderOptions["openai"]
			if options["itemId"] != id || options["phase"] != phase {
				t.Fatalf("message %d options=%#v", i, options)
			}
		}
	}
	// Check the actual native protocol wire uses providerOptions, not response metadata.
	wire, err := json.Marshal(messages)
	if err != nil {
		t.Fatal(err)
	}
	var decoded []map[string]any
	if err := json.Unmarshal(wire, &decoded); err != nil {
		t.Fatal(err)
	}
	options := decoded[0]["content"].([]any)[0].(map[string]any)["providerOptions"].(map[string]any)
	for _, target := range []string{"openai", "azure"} {
		fields, _ := options[target].(map[string]any)
		if fields["phase"] != "commentary" || fields["itemId"] != "msg_c" {
			t.Fatalf("wire for %s = %s", target, wire)
		}
	}
}

func TestNativeMessagePhaseHistoryWithEmptyOpenAIMetadata(t *testing.T) {
	var result protocol.GenerateResult
	if err := json.Unmarshal([]byte(`{"content":[{"type":"text","text":"answer","providerMetadata":{"openai":{},"azure":{"itemId":"msg_azure","phase":"final_answer"}}}]}`), &result); err != nil {
		t.Fatal(err)
	}
	response, err := convertGenerateResult(result, false)
	if err != nil {
		t.Fatal(err)
	}
	messages, err := convertContents([]*genai.Content{response.Content})
	if err != nil {
		t.Fatal(err)
	}
	part := messages[0].Content.([]protocol.Part)[0]
	for _, provider := range []string{"openai", "azure"} {
		options := part.ProviderOptions[provider]
		if options["itemId"] != "msg_azure" || options["phase"] != "final_answer" {
			t.Errorf("%s replay options = %v", provider, options)
		}
	}
}

func TestNativePhaseHistoryPreservesOtherParts(t *testing.T) {
	var result protocol.GenerateResult
	if err := json.Unmarshal([]byte(`{"content":[{"type":"reasoning","text":"","providerMetadata":{"openai":{"itemId":"rs_1","reasoningEncryptedContent":"opaque"}}},{"type":"text","text":"checking","providerMetadata":{"openai":{"itemId":"msg_c","phase":"commentary"}}},{"type":"tool-call","toolCallId":"call_1","toolName":"lookup","input":"{}"}]}`), &result); err != nil {
		t.Fatal(err)
	}
	response, err := convertGenerateResult(result, false)
	if err != nil {
		t.Fatal(err)
	}
	messages, err := convertContents([]*genai.Content{response.Content})
	if err != nil {
		t.Fatal(err)
	}
	var parts []protocol.Part
	for _, message := range messages {
		parts = append(parts, message.Content.([]protocol.Part)...)
	}
	if len(parts) != 3 || parts[0].Type != "reasoning" || parts[1].Type != "text" || parts[2].Type != "tool-call" {
		t.Fatalf("order changed: %#v", parts)
	}
	if parts[0].ProviderOptions["openai"]["reasoningEncryptedContent"] != "opaque" || parts[2].ToolCallID != "call_1" {
		t.Fatal("reasoning/tool state changed")
	}
	// An ordinary unphased response retains its existing block structure and gains no provider options.
	messages, err = convertContents([]*genai.Content{{Role: "model", Parts: []*genai.Part{{Text: "one"}, {Text: "two"}}}})
	if err != nil {
		t.Fatal(err)
	}
	parts = messages[0].Content.([]protocol.Part)
	if len(messages) != 1 || len(parts) != 2 || parts[0].ProviderOptions != nil || parts[1].ProviderOptions != nil {
		t.Fatalf("unphased history changed: %#v", messages)
	}
}

func TestNativePhaseHistorySeparatesLegacyAndUserText(t *testing.T) {
	legacy, progress, after := &genai.Part{Text: "legacy"}, &genai.Part{Text: "checking"}, &genai.Part{Text: "after"}
	converters.SetMessageMetadata(progress, converters.MessageMetadata{Phase: "commentary"})
	user := &genai.Part{Text: "question"}
	converters.SetMessageMetadata(user, converters.MessageMetadata{ID: "untrusted", Phase: "final_answer"})
	messages, err := convertContents([]*genai.Content{{Role: "model", Parts: []*genai.Part{legacy, progress, after}}, {Role: "user", Parts: []*genai.Part{user}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 4 {
		t.Fatalf("mixed boundaries lost: %#v", messages)
	}
	for _, i := range []int{0, 2, 3} {
		if messages[i].Content.([]protocol.Part)[0].ProviderOptions != nil {
			t.Fatalf("metadata leaked to message %d", i)
		}
	}
	if messages[1].Content.([]protocol.Part)[0].ProviderOptions["openai"]["phase"] != "commentary" {
		t.Fatal("phase-only metadata lost")
	}
}

func TestNativeEmptyMessageMetadata(t *testing.T) {
	for _, metadata := range []converters.MessageMetadata{{Phase: "commentary"}, {ID: "msg_empty"}} {
		part := &genai.Part{}
		converters.SetMessageMetadata(part, metadata)
		messages, err := convertContents([]*genai.Content{{Role: "model", Parts: []*genai.Part{part}}})
		if err != nil {
			t.Fatal(err)
		}
		if len(messages) != 1 {
			t.Fatalf("missing empty message: %#v", messages)
		}
		parts := messages[0].Content.([]protocol.Part)
		if len(parts) != 1 || parts[0].Type != "text" || parts[0].Text != "" {
			t.Fatalf("empty message changed: %#v", parts)
		}
		opts := parts[0].ProviderOptions["openai"]
		if metadata.ID != "" && opts["itemId"] != metadata.ID {
			t.Fatal("lost message ID")
		}
		if metadata.Phase != "" && opts["phase"] != metadata.Phase {
			t.Fatal("lost phase")
		}
	}
	_, err := convertContents([]*genai.Content{{Role: "model", Parts: []*genai.Part{{PartMetadata: map[string]any{"unrelated": true}}}}})
	if err == nil {
		t.Fatal("accepted an unsupported empty part")
	}
}

func TestNativeAzureToolCallMetadataSurvivesPersistence(t *testing.T) {
	result := protocol.GenerateResult{Content: []protocol.OutputPart{
		{Type: "tool-call", ToolCallID: "call_search", ToolName: "search", Input: `{"arguments":{"query":"lookup"},"call_id":"call_search"}`, ProviderMetadata: map[string]any{"azure": map[string]any{"itemId": "tsc_search"}}},
		{Type: "tool-call", ToolCallID: "call_lookup", ToolName: "lookup", Input: `{}`, ProviderMetadata: map[string]any{"azure": map[string]any{"namespace": "adk_discovery_lookup"}}},
	}}
	response, err := convertGenerateResult(result, false)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(response.Content)
	if err != nil {
		t.Fatal(err)
	}
	var content genai.Content
	if err := json.Unmarshal(encoded, &content); err != nil {
		t.Fatal(err)
	}
	for i, want := range []map[string]string{
		{"provider": "openai", "item_id": "tsc_search"},
		{"provider": "openai", "namespace": "adk_discovery_lookup"},
	} {
		fields, _ := content.Parts[i].PartMetadata[discovery.MetadataKey].(map[string]any)
		for field, value := range want {
			if fields[field] != value {
				t.Errorf("part %d: %s = %v, want %s", i, field, fields[field], value)
			}
		}
	}
}

func TestNativeLegacyReasoningReplayKeepsOriginatingProvider(t *testing.T) {
	for _, source := range []string{"openai", "azure"} {
		t.Run(source, func(t *testing.T) {
			signature := "vercel.ai-sdk.v4.reasoning:" +
				`{"type":"reasoning","text":"","providerOptions":{"` + source + `":{"itemId":"rs_1","reasoningEncryptedContent":"opaque"}}}`
			part, err := decodeReasoningPart([]byte(signature))
			if err != nil {
				t.Fatal(err)
			}
			fields := part.ProviderOptions[source]
			if len(part.ProviderOptions) != 1 || fields["itemId"] != "rs_1" || fields["reasoningEncryptedContent"] != "opaque" {
				t.Errorf("reasoning replay for %s = %v", source, part.ProviderOptions)
			}
		})
	}
}

func TestConvertContentsBatchesContiguousFunctionResponses(t *testing.T) {
	t.Run("parallel function responses in one content become one tool message", func(t *testing.T) {
		contents := []*genai.Content{
			{Role: genai.RoleUser, Parts: []*genai.Part{{Text: "Read both files and load the skill"}}},
			{Role: genai.RoleModel, Parts: []*genai.Part{
				{FunctionCall: &genai.FunctionCall{ID: "c1", Name: "filestore_read", Args: map[string]any{"path": "/a"}}},
				{FunctionCall: &genai.FunctionCall{ID: "c2", Name: "filestore_read", Args: map[string]any{"path": "/b"}}},
				{FunctionCall: &genai.FunctionCall{ID: "c3", Name: "load_skill", Args: map[string]any{"name": "documents"}}},
			}},
			{Role: genai.RoleUser, Parts: []*genai.Part{
				{FunctionResponse: &genai.FunctionResponse{ID: "c1", Name: "filestore_read", Response: map[string]any{"ok": true}}},
				{FunctionResponse: &genai.FunctionResponse{ID: "c2", Name: "filestore_read", Response: map[string]any{"ok": true}}},
				{FunctionResponse: &genai.FunctionResponse{ID: "c3", Name: "load_skill", Response: map[string]any{"ok": true}}},
			}},
		}
		messages, err := convertContents(contents)
		if err != nil {
			t.Fatal(err)
		}
		if len(messages) != 3 {
			t.Fatalf("want 3 messages (user, assistant, single tool), got %d: %#v", len(messages), messages)
		}
		if messages[2].Role != "tool" {
			t.Fatalf("messages[2].Role = %q, want tool", messages[2].Role)
		}
		parts := messages[2].Content.([]protocol.Part)
		if len(parts) != 3 || parts[0].ToolCallID != "c1" || parts[1].ToolCallID != "c2" || parts[2].ToolCallID != "c3" {
			t.Fatalf("tool parts = %#v", parts)
		}
	})

	t.Run("consecutive function-response contents merge into one tool message", func(t *testing.T) {
		contents := []*genai.Content{
			{Role: genai.RoleModel, Parts: []*genai.Part{
				{FunctionCall: &genai.FunctionCall{ID: "c1", Name: "first", Args: map[string]any{}}},
				{FunctionCall: &genai.FunctionCall{ID: "c2", Name: "second", Args: map[string]any{}}},
			}},
			{Role: genai.RoleUser, Parts: []*genai.Part{
				{FunctionResponse: &genai.FunctionResponse{ID: "c1", Name: "first", Response: map[string]any{"v": 1}}},
			}},
			{Role: genai.RoleUser, Parts: []*genai.Part{
				{FunctionResponse: &genai.FunctionResponse{ID: "c2", Name: "second", Response: map[string]any{"v": 2}}},
			}},
		}
		messages, err := convertContents(contents)
		if err != nil {
			t.Fatal(err)
		}
		if len(messages) != 2 || messages[1].Role != "tool" {
			t.Fatalf("want 2 messages (assistant, single tool), got %#v", messages)
		}
		parts := messages[1].Content.([]protocol.Part)
		if len(parts) != 2 || parts[0].ToolCallID != "c1" || parts[1].ToolCallID != "c2" {
			t.Fatalf("tool parts = %#v", parts)
		}
	})

	t.Run("interleaved user media or text flushes tool message cleanly in order", func(t *testing.T) {
		contents := []*genai.Content{
			{Role: genai.RoleModel, Parts: []*genai.Part{
				{FunctionCall: &genai.FunctionCall{ID: "c1", Name: "read_img", Args: map[string]any{}}},
				{FunctionCall: &genai.FunctionCall{ID: "c2", Name: "read_csv", Args: map[string]any{}}},
			}},
			{Role: genai.RoleUser, Parts: []*genai.Part{
				{FunctionResponse: &genai.FunctionResponse{ID: "c1", Name: "read_img", Response: map[string]any{"ok": true}}},
				{FunctionResponse: &genai.FunctionResponse{ID: "c2", Name: "read_csv", Response: map[string]any{"ok": true}}},
				{InlineData: &genai.Blob{Data: []byte("png"), MIMEType: "image/png"}},
			}},
			{Role: genai.RoleModel, Parts: []*genai.Part{{Text: "Done"}}},
		}
		messages, err := convertContents(contents)
		if err != nil {
			t.Fatal(err)
		}
		if len(messages) != 4 {
			t.Fatalf("want 4 messages (assistant, tool, user-media, assistant), got %d: %#v", len(messages), messages)
		}
		if messages[0].Role != "assistant" || messages[1].Role != "tool" || messages[2].Role != "user" || messages[3].Role != "assistant" {
			t.Fatalf("unexpected role order: %q, %q, %q, %q", messages[0].Role, messages[1].Role, messages[2].Role, messages[3].Role)
		}
		if len(messages[1].Content.([]protocol.Part)) != 2 {
			t.Fatalf("expected 2 batched tool results, got %#v", messages[1].Content)
		}
		if len(messages[2].Content.([]protocol.Part)) != 1 || messages[2].Content.([]protocol.Part)[0].Type != "file" {
			t.Fatalf("expected trailing inline file in user message, got %#v", messages[2].Content)
		}
	})
}
