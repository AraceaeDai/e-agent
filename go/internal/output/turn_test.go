package output

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"eagent/sdk/event"
	"eagent/sdk/model"
)

func TestStreamRetainsEvidence(t *testing.T) {
	var out bytes.Buffer
	turn := NewTurn(&out)
	turn.Event(event.Event{Kind: event.ModelDelta, Delta: model.Delta{Text: "answer"}})
	turn.Finish("answer", "FAILED: exit 1", true, errors.New("save failed"))
	s := out.String()
	if strings.Count(s, "answer") != 1 || !strings.Contains(s, "Unresolved command failure: FAILED: exit 1") || !strings.Contains(s, "save failed") {
		t.Fatal(s)
	}
}
