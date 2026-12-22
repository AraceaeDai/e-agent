package runtime

import (
	"context"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func TestCostCountsEachChildOnce(t *testing.T) {
	const key = "openai/test"
	a := New(t.TempDir(), func(context.Context, model.Request) (model.Message, error) {
		return model.Message{Role: "assistant", Text: "ok", Usage: &model.Usage{
			Model: key, InputTokens: 1, OutputTokens: 1, TotalTokens: 2, Cost: model.Cost{USD: 0.125, Priced: 1},
		}}, nil
	}, nil)
	_, err := a.BatchMap(t.Context(), BatchMapConfig{Instruction: "test", Items: make([]string, 16), Concurrency: 4})
	if err != nil {
		t.Fatal(err)
	}
	if u := a.UsageByModel[key]; u.Cost != (model.Cost{USD: 2, Priced: 16}) || u.TotalTokens != 32 || u != a.totalUsage() {
		t.Fatal(u, a.totalUsage())
	}
	res, err := a.Run(t.Context(), "next")
	if err != nil || res.Usage.Cost.Priced != 1 || a.UsageByModel[key].Cost.Priced != 17 {
		t.Fatal(res, err, a.UsageByModel)
	}
}
