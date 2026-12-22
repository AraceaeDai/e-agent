package tui

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/AraceaeDai/e-agent/go/sdk"
)

func TestClipboardImageDraft(t *testing.T) {
	const png = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	old := clipboardReader
	defer func() { clipboardReader = old }()
	clipboardReader = func() func(context.Context) ([]byte, error) {
		return func(context.Context) ([]byte, error) { return base64.StdEncoding.DecodeString(png) }
	}
	a := sdk.NewAt(t.TempDir())
	a.Model = func(context.Context, sdk.Request) (sdk.Message, error) {
		return sdk.Message{Role: "assistant", Text: "ok"}, nil
	}
	m := newModel(a, nil)
	defer m.close()
	m.editor.SetValue("检查")
	_, read := m.Update(tea.KeyPressMsg{Code: 'v', Mod: tea.ModCtrl})
	if read == nil || !strings.Contains(m.editor.Value(), "[图片#1]") || m.busy {
		t.Fatal(m.editor.Value())
	}
	if cmd := m.submit(m.editor.Value(), false); cmd != nil || m.busy {
		t.Fatal("submitted pending image")
	}
	m.Update(read())
	if len(a.History) != 0 || m.busy {
		t.Fatal("paste started a run")
	}
	cmd := m.submit(m.editor.Value(), false)
	for m.busy {
		_, cmd = m.Update(cmd())
	}
	if len(a.History) != 2 || len(a.History[0].Parts) != 1 || a.History[0].Parts[0].Data != png || len(m.clips) != 0 {
		t.Fatal(a.History)
	}
	if cmd := m.start("@missing.png"); cmd != nil || m.busy || m.editor.Value() != "@missing.png" {
		t.Fatal("lost invalid draft")
	}
}
