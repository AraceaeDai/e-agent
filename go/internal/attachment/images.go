// Package attachment resolves images explicitly selected by the terminal user.
// Never scan expanded templates, tool output, or replayed history for paths.
package attachment

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/AraceaeDai/e-agent/go/internal/fileio"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

const MaxImages = 4

// References are whitespace-delimited like the TUI's @ file completion.
// Quoted paths keep spaces and Windows backslashes intact.
var reference = regexp.MustCompile(`\[图片#[0-9]+\]|(?:^|\s)@(?:"([^"\r\n]+)"|([^\s"。，、！？]+))`)

func IsImage(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif":
		return true
	}
	return false
}

// Load resolves --image flags first, then workspace references in input order.
// Only explicit flags can name absolute files outside the workspace.
func Load(root, text string, paths []string) ([]model.ContentPart, error) {
	return Clipboard(nil).Load(root, text, paths)
}

// Clipboard keeps only the draft's pasted images, keyed by editor placeholder.
type Clipboard map[string]model.ContentPart

func (clips Clipboard) Load(root, text string, paths []string) ([]model.ContentPart, error) {
	var parts []model.ContentPart
	add := func(dir, path string) error {
		if len(parts) >= MaxImages {
			return fmt.Errorf("每条消息最多附加 %d 张图片", MaxImages)
		}
		raw, err := fileio.Read(dir, path)
		if err != nil {
			return fmt.Errorf("读取图片 %q 失败: %w", path, err)
		}
		part, err := Image([]byte(raw))
		if err != nil {
			return fmt.Errorf("图片 %q: %w", path, err)
		}
		parts = append(parts, part)
		return nil
	}
	for _, path := range paths {
		dir := root
		if filepath.IsAbs(path) {
			dir, path = filepath.Split(path)
		}
		if err := add(dir, path); err != nil {
			return nil, err
		}
	}
	for _, match := range reference.FindAllStringSubmatch(text, -1) {
		if strings.HasPrefix(match[0], "[图片#") {
			part, ok := clips[match[0]]
			if !ok || part.Data == "" {
				return nil, fmt.Errorf("%s 尚未就绪或已失效，请稍候或重新粘贴", match[0])
			}
			if len(parts) >= MaxImages {
				return nil, fmt.Errorf("每条消息最多附加 %d 张图片", MaxImages)
			}
			parts = append(parts, part)
			continue
		}
		path := match[1] + match[2]
		if !IsImage(path) {
			continue
		}
		if err := add(root, path); err != nil {
			return nil, err
		}
	}
	return parts, nil
}

// RestoreDraft converts previous image references into editable clipboard
// markers. Never reopen files named by imported messages or project templates.
func RestoreDraft(msg model.Message, nextID *int) (string, Clipboard) {
	var images []model.ContentPart
	for _, part := range msg.Parts {
		if part.Type == "image" && part.Data != "" {
			images = append(images, part)
		}
	}
	clips := Clipboard{}
	marker := func() string {
		*nextID++
		key := fmt.Sprintf("[图片#%d]", *nextID)
		clips[key] = images[0]
		images = images[1:]
		return key
	}
	// Explicit --image arguments precede paths and clipboard images.
	matches := reference.FindAllStringSubmatch(msg.Text, -1)
	count := 0
	for _, m := range matches {
		if strings.HasPrefix(m[0], "[图片#") || IsImage(m[1]+m[2]) {
			count++
		}
	}
	var prefix strings.Builder
	for len(images) > count {
		prefix.WriteString(marker() + " ")
	}
	text := reference.ReplaceAllStringFunc(msg.Text, func(token string) string {
		m := reference.FindStringSubmatch(token)
		if !strings.HasPrefix(token, "[图片#") && !IsImage(m[1]+m[2]) {
			return token
		}
		if len(images) == 0 {
			return " [未附图片]"
		}
		return " " + marker()
	})
	return strings.TrimSpace(prefix.String() + text), clips
}

func Image(data []byte) (model.ContentPart, error) {
	if len(data) > 4<<20 {
		return model.ContentPart{}, errors.New("图片超过 4 MiB")
	}
	mime := http.DetectContentType(data)
	switch mime {
	case "image/jpeg", "image/png", "image/gif":
		if _, _, err := image.DecodeConfig(bytes.NewReader(data)); err != nil {
			return model.ContentPart{}, errors.New("无效的图片头")
		}
	case "image/webp":
		// WebP is identified by its RIFF/WEBP signature.
	default:
		return model.ContentPart{}, errors.New("仅支持 PNG、JPEG、GIF 和 WebP 图片")
	}
	return model.ContentPart{Type: "image", MediaType: mime, Data: base64.StdEncoding.EncodeToString(data)}, nil
}
