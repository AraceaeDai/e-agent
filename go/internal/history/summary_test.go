package history

import (
	"context"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/session"
)

func TestBoundedSummaryKeepsMiddleInstructionAndExcludesAttachment(t *testing.T) {
	big := strings.Repeat("大文件", 1000)
	msgs := []model.Message{
		{Role: "user", Text: "first" + big},
		{Role: "assistant", Text: "short", Reasoning: "private reasoning"},
		{Role: "user", Parts: []model.ContentPart{{Type: "text", Text: "keep the API"}, {Type: "image", Data: "image payload"}}},
		{Role: "assistant", Text: big + "exit=1"},
	}
	r, err := summaryRequest(msgs, 550)
	if err != nil || Estimate(r) > 550 {
		t.Fatal(err, Estimate(r))
	}
	got := r.Messages[1].Text
	for _, want := range []string{"first", "keep the API", "exit=1"} {
		if !strings.Contains(got, want) {
			t.Fatalf("lost %s in %s", want, got)
		}
	}
	if strings.Contains(got, "image payload") || strings.Contains(got, "private reasoning") {
		t.Fatal(got)
	}
}

func TestInvalidStructuredSummaryDoesNotAdvanceCut(t *testing.T) {
	for _, text := range []string{`{}`, `{"goals":`, `{"files":[{"path":"invented"}]}`} {
		s := session.Session{History: []model.Message{{Role: "user", Text: strings.Repeat("x", 1000)}, {Role: "assistant", Text: "done"}, {Role: "user", Text: "next"}}}
		err := Compact(t.Context(), &s, func(context.Context, model.Request) (model.Message, error) {
			return model.Message{Text: text}, nil
		}, func() error { t.Fatal("unexpected save"); return nil })
		if err == nil || s.Cut != 0 || s.Summary != "" {
			t.Fatalf("accepted %q", text)
		}
	}
}
