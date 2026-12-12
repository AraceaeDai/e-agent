package model

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDefaultWindow(t *testing.T) {
	cases := []struct {
		model string
		want  int
	}{
		{"", 32768},
		{"   ", 32768},
		{"demo", 32768},
		{"openai/", 32768},
		{"unknown-provider/custom-local-7b", 32768},
		{"gpt-5", 256000},
		{"GPT-5-mini", 256000},
		{"openai/gpt-4.1", 256000},
		{"gpt-4.1-nano", 256000},
		{"gemini-2.5-pro", 256000},
		{"google/gemini-2.0-flash", 256000},
		{"claude-sonnet-4", 200000},
		{"anthropic/claude-3-7-sonnet", 200000},
		{"openrouter/anthropic/claude-opus-4", 200000},
		{"gpt-4o", 128000},
		{"  OPENAI/GPT-4o-mini  ", 128000},
		{"gpt-4-turbo", 128000},
		{"o1", 128000},
		{"o1-mini", 128000},
		{"o3-mini", 128000},
		{"openai/o4-mini", 128000},
		{"deepseek-chat", 128000},
		{"deepseek-reasoner", 128000},
		{"deepseek/deepseek-r1", 128000},
		{"qwen2.5-coder-32b", 128000},
		{"Qwen/Qwen3-235B", 128000},
		{"kimi-k2-instruct", 128000},
		{"moonshot/kimi-latest", 128000},
		{"glm-4-plus", 128000},
		{"zhipu/glm-4.5", 128000},
	}
	for _, tc := range cases {
		if got := DefaultWindow(tc.model); got != tc.want {
			t.Errorf("DefaultWindow(%q) = %d, want %d", tc.model, got, tc.want)
		}
	}
}

func TestRequestMarshalJSONStripsUsagePreservesReasoning(t *testing.T) {
	origUsage := &Usage{
		InputTokens:     100,
		OutputTokens:    50,
		TotalTokens:     150,
		CachedTokens:    80,
		ReasoningTokens: 30,
	}
	req := Request{
		Model: "deepseek-reasoner",
		Messages: []Message{
			{Role: "user", Text: "check status"},
			{
				Role:      "assistant",
				Text:      "",
				Reasoning: "Let me call the status tool first.",
				Usage:     origUsage,
				Calls: []Call{
					{ID: "call_1", Type: "function", Fn: Function{Name: "status", Arguments: "{}"}},
				},
			},
			{Role: "tool", ID: "call_1", Text: "ok"},
		},
	}

	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	s := string(raw)
	if strings.Contains(s, "usage") || strings.Contains(s, "cached_tokens") || strings.Contains(s, "reasoning_tokens") {
		t.Fatalf("expected usage stripped from wire request, got %s", s)
	}
	if !strings.Contains(s, `"reasoning_content":"Let me call the status tool first."`) {
		t.Fatalf("expected reasoning_content preserved in wire request, got %s", s)
	}
	if req.Messages[1].Usage == nil || req.Messages[1].Usage.CachedTokens != 80 || req.Messages[1].Usage.ReasoningTokens != 30 {
		t.Fatalf("expected caller history Usage untouched, got %+v", req.Messages[1].Usage)
	}

	// Saved session messages must retain usage including cached and reasoning token counts.
	saved, err := json.Marshal(req.Messages[1])
	if err != nil {
		t.Fatalf("Marshal message: %v", err)
	}
	var roundTrip Message
	if err := json.Unmarshal(saved, &roundTrip); err != nil {
		t.Fatalf("Unmarshal message: %v", err)
	}
	if roundTrip.Reasoning != "Let me call the status tool first." {
		t.Fatalf("unexpected reasoning round-trip: %q", roundTrip.Reasoning)
	}
	if roundTrip.Usage == nil || roundTrip.Usage.CachedTokens != 80 || roundTrip.Usage.ReasoningTokens != 30 {
		t.Fatalf("unexpected usage round-trip: %+v", roundTrip.Usage)
	}
}
