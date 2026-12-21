// Copyright 2026 Alcova AI
// Licensed under the Apache License, Version 2.0.

package adkopenai

import (
	"encoding/json"
	"testing"

	converters "github.com/Alcova-AI/adk-models-go/internal/openaiconvert"
	"github.com/openai/openai-go/v3/responses"
)

func TestStreamingTextDeltaPreservesMessagePhase(t *testing.T) {
	translator := newStreamTranslator()
	emitted := 0
	for _, raw := range []string{
		`{"type":"response.output_item.added","item":{"type":"message","id":"msg_c","phase":"commentary"}}`,
		`{"type":"response.output_text.delta","item_id":"msg_c","delta":"{\"section\":\"\"}"}`,
	} {
		var event responses.ResponseStreamEventUnion
		if err := json.Unmarshal([]byte(raw), &event); err != nil {
			t.Fatal(err)
		}
		got, err := translator.process(event)
		if err != nil {
			t.Fatal(err)
		}
		if got != nil {
			emitted++
			p := got.Candidates[0].Content.Parts[0]
			m, ok := converters.MessageMetadataFromPart(p)
			if !ok || m.ID != "msg_c" || m.Phase != "commentary" || p.Text != `{"section":""}` {
				t.Fatalf("part=%#v metadata=%#v", p, m)
			}
		}
	}
	if emitted != 1 {
		t.Fatalf("emitted %d text responses, want 1", emitted)
	}
}

func TestStreamErrorEventExtraction(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "nested OpenAI error envelope",
			raw:  `{"type":"error","error":{"type":"invalid_request_error","code":"invalid_value","param":"input","message":"The image you provided requires 35344 patches after processing, exceeding the limit of 30000."}}`,
			want: "openai stream error (invalid_request_error/invalid_value): The image you provided requires 35344 patches after processing, exceeding the limit of 30000.",
		},
		{
			name: "top-level Responses error event",
			raw:  `{"type":"error","code":"rate_limit_exceeded","message":"Rate limit reached"}`,
			want: "openai stream error (rate_limit_exceeded): Rate limit reached",
		},
		{
			name: "response.failed with code and message",
			raw:  `{"type":"response.failed","response":{"error":{"code":"server_error","message":"An error occurred"}}}`,
			want: "openai response failed (server_error): An error occurred",
		},
		{
			name: "empty error event falls back cleanly",
			raw:  `{"type":"error"}`,
			want: "openai stream error",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var event responses.ResponseStreamEventUnion
			if err := json.Unmarshal([]byte(tc.raw), &event); err != nil {
				t.Fatal(err)
			}
			translator := newStreamTranslator()
			_, err := translator.process(event)
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if err.Error() != tc.want {
				t.Fatalf("got %q, want %q", err.Error(), tc.want)
			}
		})
	}
}
