package attachment

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func TestRestoreDraftUsesSavedImages(t *testing.T) {
	msg := model.Message{Text: "see [图片#4] @old.png @README.md", Parts: []model.ContentPart{{Type: "image", Data: "flag"}, {Type: "image", Data: "clip"}, {Type: "image", Data: "old"}}}
	id := 4
	draft, clips := RestoreDraft(msg, &id)
	parts, err := clips.Load(t.TempDir(), draft, nil)
	if err != nil || !reflect.DeepEqual(parts, msg.Parts) || !strings.Contains(draft, "@README.md") {
		t.Fatal(draft, parts, err)
	}
	draft, _ = RestoreDraft(model.Message{Text: "@secret.jpg"}, &id)
	if strings.Contains(draft, "@") {
		t.Fatal(draft)
	}
}

func TestLoadLocalImages(t *testing.T) {
	root := t.TempDir()
	const png = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	data, _ := base64.StdEncoding.DecodeString(png)
	external := filepath.Join(t.TempDir(), "outside.png")
	for _, path := range []string{external, filepath.Join(root, "示例 1.PNG")} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	clips := Clipboard{"[图片#1]": {Type: "image", MediaType: "image/jpeg", Data: "clip"}}
	parts, err := clips.Load(root, `a@b.png @README.md [图片#1] @"示例 1.PNG" 怎么改`, []string{external})
	if err != nil || len(parts) != 3 || parts[0].MediaType != "image/png" || parts[1].Data != "clip" || parts[2].Data != png {
		t.Fatalf("%+v %v", parts, err)
	}
	if err := os.WriteFile(filepath.Join(root, "bad.png"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"@missing.png", "@bad.png", "@" + external, "[图片#2]", "[图片#1] [图片#1] [图片#1] [图片#1] [图片#1]"} {
		if got, err := clips.Load(root, text, nil); err == nil || got != nil {
			t.Errorf("accepted %s", text)
		}
	}
	if _, err := Image(append(data, make([]byte, 4<<20)...)); err == nil {
		t.Fatal("oversized image accepted")
	}
}
