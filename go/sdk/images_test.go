package sdk_test

import (
	"context"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk"
)

func TestImageRunQueueAndResume(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	a.Dir = t.TempDir()
	in := []sdk.ContentPart{{Type: "image", MediaType: "image/png", Data: "original"}}
	step := 0
	a.Model = func(_ context.Context, q sdk.Request) (sdk.Message, error) {
		step++
		last := q.Messages[len(q.Messages)-1]
		if last.Role != "user" || len(last.Parts) != 1 || last.Parts[0].Data != "original" {
			t.Fatalf("step %d: %+v", step, last)
		}
		if step == 1 {
			if err := a.SteerWithParts("more", in...); err != nil {
				t.Fatal(err)
			}
			if err := a.FollowUpWithParts("next", in...); err != nil {
				t.Fatal(err)
			}
			in[0].Data = "changed"
		}
		return sdk.Message{Role: "assistant", Text: "done"}, nil
	}
	if _, err := a.RunWithParts(context.Background(), "", in...); err != nil {
		t.Fatal(err)
	}
	b := sdk.NewAt(a.Root)
	b.Dir = a.Dir
	if _, err := b.Resume(a.ID); err != nil {
		t.Fatal(err)
	}
	if step != 3 || len(b.History) != 6 {
		t.Fatalf("step %d, history %d", step, len(b.History))
	}
	for _, i := range []int{0, 2, 4} {
		if msg := b.History[i]; len(msg.Parts) != 1 || msg.Parts[0].Data != "original" {
			t.Fatal(msg)
		}
	}
}
