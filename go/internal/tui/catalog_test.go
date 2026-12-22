package tui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/AraceaeDai/e-agent/go/sdk"
)

func TestCatalogPickerRefresh(t *testing.T) {
	isolateConfigDir(t)
	t.Setenv("PATH", t.TempDir())
	for _, key := range []string{"OPENAI_API_KEY", "OPENAI_RESPONSES_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY", "EAGENT_PRICING", "EAGENT_REASONING"} {
		t.Setenv(key, "")
	}
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"data":[{"id":"remote-%d"}]}`, requests.Add(1))
	}))
	defer srv.Close()
	t.Setenv("ANTHROPIC_API_KEY", "test")
	t.Setenv("ANTHROPIC_BASE_URL", srv.URL)
	m := newModelWithOptions(sdk.NewAt(t.TempDir()), nil, Options{Model: "local"})
	defer m.close()
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 30})
	cmd := m.submit("/model", false)
	m.editor.SetValue("remote")
	m.Update(cmd())
	check := func(want string) {
		t.Helper()
		opts := m.pane.top().(*pickerModal).filtered(m.editor.Value())
		if m.editor.Value() != "remote" || len(opts) != 1 || opts[0].cmd != want || m.name != "local" {
			t.Fatal(opts, m.name)
		}
	}
	check("anthropic/remote-1")
	_, refresh := m.Update(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	m.Update(refresh())
	check("anthropic/remote-2")
	_, late := m.Update(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	result := late()
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m.Update(result)
	if m.pane.top() != nil || m.name != "local" {
		t.Fatal("late result changed picker")
	}
	cmd = m.submit("/model", false)
	m.Update(cmd())
	m.editor.SetValue("remote")
	check("anthropic/remote-2")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.name != "anthropic/remote-2" {
		t.Fatal(m.name)
	}
}
