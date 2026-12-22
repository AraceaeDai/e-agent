package tui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/AraceaeDai/e-agent/go/internal/models"
	"github.com/AraceaeDai/e-agent/go/providers/codex"
	"github.com/AraceaeDai/e-agent/go/sdk"
	"github.com/charmbracelet/x/ansi"
	"strings"
	"testing"
)

func TestThinkingPickerAndKeyboard(t *testing.T) {
	dir := t.TempDir()
	for _, env := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME"} {
		t.Setenv(env, dir)
	}
	t.Setenv("EAGENT_PRICING", "")
	t.Setenv("EAGENT_REASONING", "")
	a := sdk.NewAt(t.TempDir())
	st := &models.State{Catalog: codex.Catalog{AutoModel: "gpt-test", AutoEffort: "high", Models: []codex.ModelInfo{{ID: "gpt-test", Levels: []string{"medium", "high", "xhigh"}}, {ID: "gpt-small", Levels: []string{"low"}}}}}
	if err := st.Switch(a, "chatgpt/auto"); err != nil {
		t.Fatal(err)
	}
	m := newModelWithOptions(a, nil, Options{Selection: st})
	defer m.close()
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 32})
	press := func(code rune, mod tea.KeyMod) { m.Update(tea.KeyPressMsg{Code: code, Mod: mod}) }
	m.submit("/model", false)
	if !strings.Contains(ansi.Strip(m.View().Content), "chatgpt/gpt-small") {
		t.Fatal("missing dynamic model")
	}
	press(tea.KeyEsc, 0)
	m.submit("/thinking", false)
	if m.activeModal() == nil || m.activeModal().kind() != "thinking" || m.selected != 1 {
		t.Fatal("wrong selection")
	}
	press(tea.KeyDown, 0)
	press('s', tea.ModCtrl)
	if st.Level != "xhigh" || m.activeModal() != nil {
		t.Fatal(st.Level)
	}
	m.editor.SetValue("draft")
	press('r', tea.ModCtrl)
	if st.Level != "medium" || m.editor.Value() != "draft" || m.planMode {
		t.Fatal(st.Level, m.editor.Value())
	}
	m.busy = true
	press('r', tea.ModCtrl)
	m.busy = false
	if st.Level != "medium" {
		t.Fatal("changed model during turn")
	}
	m.submit("/reasoning high", false)
	if st.Level != "high" || m.reasoningMode != "high" {
		t.Fatal(st.Level)
	}
	m.submit("/model chatgpt/auto", false)
	if st.Level != "xhigh" || !strings.Contains(ansi.Strip(m.View().Content), "xhigh") {
		t.Fatal(st.Level)
	}
}
