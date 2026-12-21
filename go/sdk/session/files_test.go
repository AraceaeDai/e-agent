package session

import (
	"reflect"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func TestTrackedFilesUsesOnlySuccessfulPairedResults(t *testing.T) {
	var s Session
	add := func(id, name, p, result string) {
		c := model.Call{ID: id, Fn: model.Function{Name: name, Arguments: `{"path":"` + p + `"}`}}
		s.History = append(s.History, model.Message{Role: "assistant", Calls: []model.Call{c}}, model.Message{Role: "tool", ID: id, Text: result})
	}
	add("1", "read_file", "one", "version a\ncontent")
	add("2", "multi_edit", "./one", "version b\ndiff")
	add("3", "write_file", "two", "version c\ndiff")
	add("4", "read_file", "one", "version d\ncontent")
	add("5", "read_file", "three", "version e\ncontent")
	add("6", "edit_file", "three", "denied: skipped")
	add("7", "write_file", "bad", "error: version conflict")
	add("8", "edit_file", "unknown", "unknown outcome")
	add("9", "search", "other", "version invalid")
	add("10", "edit_file", "two", "--- a/two\n+++ b/two")
	s.Folded = map[string]string{"4": "folded"}
	want := []TrackedFile{{Path: "two", Modified: true}, {Path: "one", Modified: true, Version: "d"}, {Path: "three", Version: "e"}}
	if got := s.TrackedFiles(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestRestoreRejectsSummaryInsideToolBatch(t *testing.T) {
	s := Session{Cut: 2, Summary: "brief", History: []model.Message{
		{Role: "user", Text: "task"},
		{Role: "assistant", Calls: []model.Call{{ID: "a"}}},
		{Role: "tool", ID: "a", Text: "result"},
	}}
	snap, err := s.MarshalSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	var restored Session
	if _, err = restored.RestoreSnapshot(snap); err == nil {
		t.Fatal("accepted cut between call and result")
	}
}
