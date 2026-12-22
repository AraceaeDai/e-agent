package tui

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/AraceaeDai/e-agent/go/internal/attachment"
	"github.com/AraceaeDai/e-agent/go/sdk"
)

type pastedImage struct {
	marker string
	part   sdk.ContentPart
	err    error
}

// Platforms without an image reader retain the editor's normal text paste.
var clipboardReader func() func(context.Context) ([]byte, error)

func (m *model) pasteImage() tea.Cmd {
	if clipboardReader == nil {
		return nil
	}
	read := clipboardReader()
	if read == nil {
		return nil
	}
	if m.clips == nil {
		m.clips = make(attachment.Clipboard)
	}
	for marker := range m.clips {
		if !strings.Contains(m.editor.Value(), marker) {
			delete(m.clips, marker)
		}
	}
	if len(m.clips) >= attachment.MaxImages {
		m.notice = fmt.Sprintf("每条消息最多附加 %d 张图片", attachment.MaxImages)
		return func() tea.Msg { return nil }
	}
	m.clipID++
	marker := fmt.Sprintf("[图片#%d]", m.clipID)
	m.clips[marker] = sdk.ContentPart{}
	m.editor.InsertString(" " + marker + " ")
	m.histIdx = -1
	m.draft = ""
	m.notice = "正在读取剪贴板图片"
	m.resize(m.width, m.height)
	ctx := m.ctx
	return func() tea.Msg {
		data, err := read(ctx)
		if err != nil {
			return pastedImage{marker: marker, err: err}
		}
		part, err := attachment.Image(data)
		return pastedImage{marker, part, err}
	}
}
