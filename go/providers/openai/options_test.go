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
