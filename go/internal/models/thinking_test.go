package models

import (
	"github.com/AraceaeDai/e-agent/go/providers/codex"
	"github.com/AraceaeDai/e-agent/go/sdk"
	"os"
	"path/filepath"
	"testing"
)

func offlineState(t *testing.T) (*State, *sdk.Agent) {
	t.Helper()
	dir := t.TempDir()
	for _, env := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME"} {
		t.Setenv(env, dir)
	}
	t.Setenv("EAGENT_PRICING", "")
	t.Setenv("EAGENT_REASONING", "")
	t.Setenv("EAGENT_WINDOW", "")
	a := sdk.NewAt(t.TempDir())
	a.Dir = t.TempDir()
	return &State{Stream: true, Catalog: codex.Catalog{AutoModel: "gpt-6.3-astra", AutoEffort: "high", Models: []codex.ModelInfo{
		{ID: "gpt-6.3-astra", Default: "medium", Levels: []string{"low", "medium", "high", "xhigh", "max"}},
		{ID: "small", Default: "low", Levels: []string{"low", "medium"}},
		{ID: "fixed"},
	}}}, a
}

func TestThinkingDefaultsAndRecovery(t *testing.T) {
	st, a := offlineState(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.Start(a, "chatgpt", "auto", ""))
	if st.Actual() != "chatgpt/gpt-6.3-astra" || st.Level != "high" {
		t.Fatalf("auto: %+v", st)
	}
	must(a.NewSession())
	id := a.ID
	must(st.Set(a, "xhigh", true))
	must(st.Cycle(a))
	if st.Level != "max" || a.Stream == nil {
		t.Fatal(st.Level)
	}
	must(a.NewSession())
	must(st.Switch(a, "small"))
	if st.Level != "low" || st.Set(a, "xhigh", true) == nil || st.Level != "low" {
		t.Fatal(st.Level)
	}
	must(st.Switch(a, "auto"))
	if st.Level != "xhigh" {
		t.Fatal(st.Level)
	}
	must(st.Switch(a, "fixed"))
	if st.Cycle(a) == nil || st.Level != "" {
		t.Fatal("unsupported model")
	}
	_, err := a.Resume(id)
	must(err)
	must(st.Start(a, "chatgpt", "", ""))
	if st.Level != "max" {
		t.Fatal("lost effort with matching provider")
	}
	must(st.Restore(a))
	if st.Level != "max" || st.Name != "chatgpt/gpt-6.3-astra" {
		t.Fatal(st.Level, st.Name)
	}
	must(st.Start(a, "", "", "low"))
	if st.Level != "low" {
		t.Fatal(st.Level)
	}
	must(st.Set(a, "auto", true))
	must(st.Switch(a, "auto"))
	if st.Level != "high" {
		t.Fatal(st.Level)
	}
}

func TestMalformedDefaultsAreNotOverwritten(t *testing.T) {
	st, a := offlineState(t)
	if err := st.Switch(a, "chatgpt/auto"); err != nil {
		t.Fatal(err)
	}
	dir, _ := os.UserConfigDir()
	path := filepath.Join(dir, "eagent", defaultsFile)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{bad"), 0600); err != nil {
		t.Fatal(err)
	}
	if st.Set(a, "low", true) == nil || st.Level != "high" {
		t.Fatal("invalid settings overwritten")
	}
}
