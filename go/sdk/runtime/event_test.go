package runtime

import (
	"context"
	"testing"
	"time"

	"eagent/sdk/event"
	"eagent/sdk/model"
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
