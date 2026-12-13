package openai

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func TestMultimodalMessageEncodingAndPlainFallback(t *testing.T) {
	plain := model.Request{
		Model: "gpt-4.1",
		Messages: []model.Message{
			{Role: "user", Text: "hello", Cache: true},
		},
	}
	plainBytes, err := requestBodyWithConfig(plain, defaultBaseURL, false, false, "")
	if err != nil {
		t.Fatalf("plain requestBodyWithConfig failed: %v", err)
	}
	if strings.Contains(string(plainBytes), `"parts"`) || strings.Contains(string(plainBytes), `"cache"`) {
		t.Fatalf("plain wire JSON leaked local fields: %s", string(plainBytes))
	}
	if !strings.Contains(string(plainBytes), `"content":"hello"`) {
		t.Fatalf("expected string content for plain message, got %s", string(plainBytes))
	}

	mm := model.Request{
		Model: "gpt-4.1",
		Messages: []model.Message{
			{
				Role: "user",
				Text: "Inspect chart",
				Parts: []model.ContentPart{
					{Type: "image", MediaType: "image/png", Data: "iVBORw0KGgo="},
					{Type: "image_url", URL: "https://example.com/slide.png"},
				},
			},
		},
	}
	mmBytes, err := requestBodyWithConfig(mm, defaultBaseURL, false, false, "")
	if err != nil {
		t.Fatalf("multimodal requestBodyWithConfig failed: %v", err)
	}
	var parsed struct {
		Messages []struct {
			Role    string           `json:"role"`
			Content []map[string]any `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(mmBytes, &parsed); err != nil {
		t.Fatalf("unmarshal multimodal wire JSON failed: %v (%s)", err, string(mmBytes))
	}
	if len(parsed.Messages) != 1 || len(parsed.Messages[0].Content) != 3 {
		t.Fatalf("expected 3 content blocks, got %+v", parsed)
	}
	img0, _ := parsed.Messages[0].Content[1]["image_url"].(map[string]any)
	if img0["url"] != "data:image/png;base64,iVBORw0KGgo=" {
		t.Fatalf("unexpected inline data URL: %+v", img0)
	}
}
