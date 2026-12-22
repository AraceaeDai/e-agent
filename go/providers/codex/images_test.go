package codex

import (
	"bytes"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func TestImageTurnAndHistory(t *testing.T) {
	q := model.Request{Messages: []model.Message{
		{Role: "user", Text: "old", Parts: []model.ContentPart{{Type: "image", MediaType: "image/png", Data: "b2xk"}}},
		{Role: "assistant", Text: "ok"},
		{Role: "user", Text: "new", Parts: []model.ContentPart{{Type: "image", MediaType: "image/jpeg", Data: "bmV3"}}},
	}}
	input := initReply + threadReply + `{"id":4,"result":{}}
{"id":5,"result":{"turn":{"id":"r"}}}
{"method":"item/agentMessage/delta","params":{"threadId":"t","turnId":"r","delta":"ok"}}
{"method":"turn/completed","params":{"threadId":"t","turn":{"id":"r","status":"completed"}}}
`
	var sent bytes.Buffer
	_, err := (Client{}).run(newRPC(strings.NewReader(input), &sent), q, nil)
	if err != nil {
		t.Fatal(err)
	}
	history, turn, ok := strings.Cut(sent.String(), `"method":"turn/start"`)
	if !ok || !strings.Contains(history, `"image_url":"data:image/png;base64,b2xk","type":"input_image"`) || !strings.Contains(turn, `"type":"image","url":"data:image/jpeg;base64,bmV3"`) {
		t.Fatal(sent.String())
	}
}
