package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/AraceaeDai/e-agent/go/sdk"
)

func TestTreeSelectionAndReload(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	a.History = []sdk.Message{{Role: "user", Text: "first"}, {Role: "assistant", Text: "reply"}, {Role: "user", Text: "second"}, {Role: "assistant", Text: "answer"}}
	m := newModel(a, func(s string) string {
		if s == "/fork 3" {
			next, err := a.Session.Navigate(3, true)
			if err != nil {
				t.Fatal(err)
			}
			a.Session = next
			return "resumed id"
		}
		return "ok"
	})
	defer m.close()
	if len(m.items) != 4 {
		t.Fatal("startup history missing")
	}
	m.submit("/tree", false)
	if len(m.options()) != 4 {
		t.Fatal(m.options())
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m.submit("/fork", false)
	if len(m.options()) != 2 {
		t.Fatal(m.options())
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.editor.Value() != "second" || len(a.History) != 2 || m.pane.top() != nil {
		t.Fatal(m.editor.Value(), a.History)
	}
	dir := filepath.Join(a.Root, ".agents", "commands")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fresh.md"), []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	m.submit("/reload", false)
	m.editor.SetValue("/fresh")
	if len(m.options()) != 1 {
		t.Fatal(m.options())
	}
}

func TestShellCancellationAndBusyPrivacy(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	m := newModel(a, nil)
	defer m.close()
	m.submit("!!echo private", false)
	select {
	case v := <-m.events:
		if _, ok := v.(*approval); !ok {
			t.Fatal(v)
		}
		m.Update(v)
	case <-time.After(3 * time.Second):
		t.Fatal("missing approval")
	}
	m.submit("!!private again", false)
	if !strings.Contains(m.notice, "结束") {
		t.Fatal(m.notice)
	}
	m.interrupt()
	select {
	case v := <-m.events:
		f, ok := v.(finished)
		if !ok || !f.shell || f.err == nil {
			t.Fatal(v)
		}
		m.Update(v)
	case <-time.After(3 * time.Second):
		t.Fatal("cancellation blocked")
	}
	if len(a.History) != 0 || len(m.history) != 0 || m.busy {
		t.Fatal(a.History, m.history)
	}
}
