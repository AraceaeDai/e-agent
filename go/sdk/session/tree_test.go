package session

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func TestNavigateLegacyAndBranchRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := Session{Name: "测试", Summary: "A only", Cut: 4, LastCommand: "stale", Edited: true, UsageByModel: map[string]model.Usage{"a": {TotalTokens: 42}}, History: []model.Message{
		{Role: "user", Text: "start"},
		{Role: "assistant", Calls: []model.Call{{ID: "one"}, {ID: "two"}}},
		{Role: "tool", ID: "one", Text: "ok"},
		{Role: "tool", ID: "two", Text: "done"},
		{Role: "user", Text: "choice A"},
		{Role: "assistant", Text: "answer A"},
	}}
	if err := s.Save(dir, "root"); err != nil {
		t.Fatal(err)
	}
	next, err := s.Navigate(3, false)
	if err != nil || len(next.History) != 4 || next.ID != s.ID || next.Cut != 0 || next.Summary != "" || next.Edited || next.LastCommand != "" {
		t.Fatal(next, err)
	}
	next.History = append(next.History, model.Message{Role: "user", Text: "choice B"}, model.Message{Role: "assistant", Text: "answer B"})
	if err := next.Save(dir, "root"); err != nil {
		t.Fatal(err)
	}
	var loaded Session
	if _, err := loaded.Restore(dir, "root", s.ID); err != nil {
		t.Fatal(err)
	}
	nodes, err := loaded.Tree()
	if err != nil || len(nodes) != 6 || nodes[4].Parent != 2 || nodes[2].Active || !nodes[5].Active || len(nodes[1].Messages) != 3 {
		t.Fatal(nodes, err)
	}
	back, err := loaded.Navigate(4, false)
	if err != nil || !reflect.DeepEqual(back.History, s.History) || back.UsageByModel["a"].TotalTokens != 42 {
		t.Fatal(back, err)
	}
	b, err := back.Navigate(6, false)
	if err != nil || !reflect.DeepEqual(b.History, next.History) {
		t.Fatal(b, err)
	}
	fork, err := b.Navigate(3, true)
	if err != nil || fork.ID != "" || len(fork.History) != 4 || len(fork.Branches) != 0 || fork.UsageByModel != nil {
		t.Fatal(fork, err)
	}
	if _, err := b.Navigate(7, false); err == nil {
		t.Fatal("invalid node")
	}
	var buf bytes.Buffer
	if err := b.WriteJSONL(&buf); err != nil {
		t.Fatal(err)
	}
	imported, err := ReadJSONL(&buf)
	if err != nil || !imported.Tainted || imported.ID != "" || imported.Name != s.Name {
		t.Fatal(imported, err)
	}
	back, err = imported.Navigate(4, false)
	if err != nil || !reflect.DeepEqual(back.History, s.History) {
		t.Fatal(back, err)
	}
}

func TestRejectInvalidTreeImport(t *testing.T) {
	for _, v := range []string{
		`{"parent":1,"active":false,"messages":[{"role":"user"}]}`,
		`{"parent":0,"active":true,"messages":[{"role":"system"}]}`,
		`{"parent":0,"active":false,"messages":[{"role":"assistant","tool_calls":[{"id":"a"}]}]}`,
		`{"parent":0,"active":true,"messages":[{"role":"tool","tool_call_id":"a"}]}`,
		`{"parent":0,"active":true,"messages":[{"role":"user","parts":[{"url":"http://example.invalid"}]}]}`,
		`{"parent":0,"active":true,"messages":[{"role":"user"}]}{}`,
		"",
	} {
		if _, err := ReadJSONL(strings.NewReader(`{"format":"e-agent/tree/v1","name":"x","count":1}` + "\n" + v)); err == nil {
			t.Fatal(v)
		}
	}
}
