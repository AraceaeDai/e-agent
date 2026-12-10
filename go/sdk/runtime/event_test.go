package runtime

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/AraceaeDai/e-agent/go/sdk/event"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
)

func TestEmitPopulatesVersionAndTimestamp(t *testing.T) {
	a := New(t.TempDir(), func(context.Context, model.Request) (model.Message, error) {
		return model.Message{Role: "assistant", Text: "done"}, nil
	}, nil)

	before := time.Now().UTC().Add(-time.Second)
	var events []event.Event
	a.OnEvent = func(e event.Event) {
		events = append(events, e)
	}

	res, err := a.Run(context.Background(), "hi")
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	after := time.Now().UTC().Add(time.Second)

	if len(events) < 2 {
		t.Fatalf("expected at least 2 events (RunStarted, RunFinished), got %d", len(events))
	}
	for i, e := range events {
		if e.Version != event.SchemaVersion {
			t.Errorf("events[%d].Version = %d, want %d", i, e.Version, event.SchemaVersion)
		}
		if e.Timestamp.IsZero() {
			t.Errorf("events[%d].Timestamp is zero", i)
		}
		if e.Timestamp.Before(before) || e.Timestamp.After(after) {
			t.Errorf("events[%d].Timestamp = %v, outside [%v, %v]", i, e.Timestamp, before, after)
		}
		if e.RunID != res.RunID {
			t.Errorf("events[%d].RunID = %q, want %q", i, e.RunID, res.RunID)
		}
	}

	// Preserve explicitly supplied Version and Timestamp.
	explicitTime := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	var custom event.Event
	a.OnEvent = func(e event.Event) { custom = e }
	a.emit(event.Event{Kind: event.Warning, Version: 9, Timestamp: explicitTime, Text: "note"})
	if custom.Version != 9 {
		t.Errorf("custom Version = %d, want 9", custom.Version)
	}
	if !custom.Timestamp.Equal(explicitTime) {
		t.Errorf("custom Timestamp = %v, want %v", custom.Timestamp, explicitTime)
	}
}

func TestToolRequestedArgumentsAndToolOutput(t *testing.T) {
	reg := tool.Registry{}
	if err := reg.Add("stream_probe", tool.Tool{
		Schema: tool.Schema("msg:string"),
		Run: func(ctx context.Context, args tool.Args) (string, error) {
			tool.EmitOutput(ctx, "chunk-1\n")
			tool.EmitOutput(ctx, "chunk-2\n")
			return "final-result", nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	step := 0
	a := New(t.TempDir(), func(context.Context, model.Request) (model.Message, error) {
		step++
		if step == 1 {
			return model.Message{
				Role: "assistant",
				Calls: []model.Call{{
					ID: "call-1",
					Fn: model.Function{Name: "stream_probe", Arguments: `{"msg":"hi"}`},
				}},
			}, nil
		}
		return model.Message{Role: "assistant", Text: "all done"}, nil
	}, reg)

	var reqEvent event.Event
	var chunks []string
	a.OnEvent = func(e event.Event) {
		switch e.Kind {
		case event.ToolRequested:
			reqEvent = e
		case event.ToolOutput:
			if e.CallID != "call-1" || e.Tool != "stream_probe" {
				t.Errorf("unexpected ToolOutput metadata: %+v", e)
			}
			chunks = append(chunks, e.Text)
		}
	}

	res, err := a.Run(context.Background(), "go")
	if err != nil || res.Status != event.Completed {
		t.Fatalf("Run failed: res=%+v err=%v", res, err)
	}
	if reqEvent.Arguments != `{"msg":"hi"}` {
		t.Fatalf("ToolRequested.Arguments = %q, want %q", reqEvent.Arguments, `{"msg":"hi"}`)
	}
	if got := strings.Join(chunks, ""); got != "chunk-1\nchunk-2\n" {
		t.Fatalf("ToolOutput chunks = %q, want %q", got, "chunk-1\nchunk-2\n")
	}
}
