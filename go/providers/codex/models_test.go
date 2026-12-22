package codex

import (
	"bytes"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"slices"
	"strings"
	"testing"
)

func TestReadCatalogPages(t *testing.T) {
	var sent bytes.Buffer
	input := `{"id":1,"result":{"data":[{"model":"hidden","hidden":true},{"model":"test","isDefault":true,"defaultReasoningEffort":"high","supportedReasoningEfforts":[{"reasoningEffort":"none"},{"reasoningEffort":"high"},{"reasoningEffort":"high"},{"reasoningEffort":"xhigh"},{"reasoningEffort":"bad"}]}],"nextCursor":"more"}}
{"id":2,"result":{"data":[{"model":"test"},{"model":"no-reasoning"}]}}`
	c, err := readCatalog(newRPC(strings.NewReader(input), &sent))
	if err != nil || c.AutoModel != "test" || len(c.Models) != 2 || !slices.Equal(c.Models[0].Levels, []string{"off", "high", "xhigh"}) || !strings.Contains(sent.String(), `"cursor":"more"`) {
		t.Fatalf("%+v %v %s", c, err, sent.String())
	}
}

func TestSendEffortToCodex(t *testing.T) {
	for _, level := range []string{"low", "xhigh", "max", "ultra", "persistent", "off"} {
		input := initReply + threadReply + turnReply + `{"method":"item/completed","params":{"threadId":"t","turnId":"r","item":{"type":"agentMessage","text":"ok"}}}
{"method":"turn/completed","params":{"threadId":"t","turn":{"id":"r","status":"completed"}}}`
		var sent bytes.Buffer
		_, err := (Client{Reasoning: level}).run(newRPC(strings.NewReader(input), &sent), model.Request{}, nil)
		if level == "off" {
			level = "none"
		}
		if err != nil || !strings.Contains(sent.String(), `"effort":"`+level+`"`) {
			t.Fatalf("%v %s", err, sent.String())
		}
	}
}
