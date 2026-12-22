package native

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func TestImageWireFormats(t *testing.T) {
	q := model.Request{Messages: []model.Message{{Role: "user", Text: "look", Parts: []model.ContentPart{{Type: "image", MediaType: "image/jpeg", Data: "YWJj"}, {Type: "text", Text: "after"}}}}}
	c := Client{}
	for _, tc := range []struct {
		body object
		want string
	}{
		{c.responses(q), `{"image_url":"data:image/jpeg;base64,YWJj","type":"input_image"}`},
		{c.anthropic(q), `{"source":{"data":"YWJj","media_type":"image/jpeg","type":"base64"},"type":"image"}`},
		{c.gemini(q), `{"inlineData":{"data":"YWJj","mimeType":"image/jpeg"}}`},
	} {
		b, err := json.Marshal(tc.body)
		if err != nil {
			t.Fatal(err)
		}
		before, after, ok := strings.Cut(string(b), tc.want)
		if !ok || !strings.Contains(before, "look") || !strings.Contains(after, "after") {
			t.Fatal(string(b))
		}
	}
}
