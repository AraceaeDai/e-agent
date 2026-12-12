package openai

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func TestProviderOptions(t *testing.T) {
	for _, base := range []string{"https://api.deepseek.com", "https://api.deepseek.com/v1/", "https://api.deepseek.com.example.org", "https://api.openai.com/v1"} {
		for _, stream := range []bool{false, true} {
			q := model.Request{Model: "demo", Messages: []model.Message{{Role: "assistant", Text: "ok", Usage: &model.Usage{TotalTokens: 42}}}}
			b, err := requestBody(q, base, stream)
			if err != nil {
				t.Fatal(err)
			}
			var v struct {
				Thinking *struct{ Type string }
				Stream   bool
				Options  struct {
					Usage bool `json:"include_usage"`
				} `json:"stream_options"`
			}
			if err := json.Unmarshal(b, &v); err != nil {
				t.Fatal(err)
			}
			deep := base == "https://api.deepseek.com" || base == "https://api.deepseek.com/v1/"
			if (v.Thinking != nil) != deep || deep && v.Thinking.Type != "disabled" || v.Stream != stream || v.Options.Usage != stream || strings.Contains(string(b), "total_tokens") {
				t.Fatalf("%s: %s", base, b)
			}
		}
	}
}

func TestProviderReasoningOptions(t *testing.T) {
	q := model.Request{
		Model: "demo",
		Messages: []model.Message{
			{
				Role:      "assistant",
				Text:      "",
				Reasoning: "step by step",
				Calls:     []model.Call{{ID: "c1", Type: "function", Fn: model.Function{Name: "ls", Arguments: "{}"}}},
				Usage:     &model.Usage{TotalTokens: 42, CachedTokens: 10, ReasoningTokens: 12},
			},
		},
	}

	cases := []struct {
		base         string
		reasoning    string
		wantThinking string
		wantEffort   string
	}{
		{"https://api.deepseek.com", "", "disabled", ""},
		{"https://api.deepseek.com/v1/", "disabled", "disabled", ""},
		{"https://api.deepseek.com", "off", "disabled", ""},
		{"https://api.deepseek.com", "enabled", "enabled", ""},
		{"https://api.deepseek.com/v1", "ON", "enabled", ""},
		{"https://api.deepseek.com", "low", "enabled", ""},
		{"https://api.deepseek.com/v1/", "high", "enabled", ""},
		{"https://api.openai.com/v1", "", "", ""},
		{"https://api.openai.com/v1", "disabled", "", ""},
		{"https://api.openai.com/v1", "off", "", ""},
		{"https://api.openai.com/v1", "enabled", "", ""},
		{"https://api.openai.com/v1", "low", "", "low"},
		{"https://api.openai.com/v1", " MEDIUM ", "", "medium"},
		{"https://api.openai.com/v1", "HIGH", "", "high"},
	}

	for _, tc := range cases {
		for _, stream := range []bool{false, true} {
			b, err := requestBodyWithConfig(q, tc.base, stream, true, tc.reasoning)
			if err != nil {
				t.Fatalf("base=%s reasoning=%q stream=%v: %v", tc.base, tc.reasoning, stream, err)
			}
			var v struct {
				Thinking *struct {
					Type string `json:"type"`
				} `json:"thinking"`
				Effort string `json:"reasoning_effort"`
				Stream bool   `json:"stream"`
			}
			if err := json.Unmarshal(b, &v); err != nil {
				t.Fatalf("unmarshal %s: %v", b, err)
			}
			gotThinking := ""
			if v.Thinking != nil {
				gotThinking = v.Thinking.Type
			}
			if gotThinking != tc.wantThinking || v.Effort != tc.wantEffort || v.Stream != stream {
				t.Fatalf("base=%s reasoning=%q stream=%v: got thinking=%q effort=%q body=%s",
					tc.base, tc.reasoning, stream, gotThinking, v.Effort, b)
			}
			s := string(b)
			if strings.Contains(s, "total_tokens") || strings.Contains(s, "cached_tokens") || strings.Contains(s, "reasoning_tokens") {
				t.Fatalf("usage leaked into request body: %s", s)
			}
			if !strings.Contains(s, `"reasoning_content":"step by step"`) {
				t.Fatalf("expected reasoning_content preserved in request body: %s", s)
			}
		}
	}
}
