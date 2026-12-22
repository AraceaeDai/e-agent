package codex

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

const initReply = `{"id":1,"result":{}}
{"id":2,"result":{"account":{"type":"chatgpt"}}}
`
const threadReply = `{"id":3,"result":{"thread":{"id":"t","ephemeral":true},"modelProvider":"openai","isolatedDynamicTools":true}}
`
const turnReply = `{"id":4,"result":{"turn":{"id":"r"}}}
`

func TestSubscriptionOnly(t *testing.T) {
	for _, tc := range []struct{ input, forbidden string }{
		{strings.Replace(initReply, "chatgpt", "apiKey", 1), "thread/start"},
		{strings.Replace(initReply, `{"type":"chatgpt"}`, "null", 1), "thread/start"},
		{initReply + strings.Replace(threadReply, `"isolatedDynamicTools":true`, `"isolatedDynamicTools":false`, 1), "turn/start"},
		{initReply + strings.Replace(threadReply, "openai", "other", 1), "turn/start"},
		{initReply + threadReply + turnReply + `{"id":19,"method":"item/commandExecution/requestApproval","params":{}}`, "accept"},
	} {
		var sent bytes.Buffer
		m, err := (Client{}).run(newRPC(strings.NewReader(tc.input), &sent), model.Request{Messages: []model.Message{{Role: "user", Text: "sensitive"}}}, nil)
		if err == nil || len(m.Calls) > 0 || strings.Contains(sent.String(), tc.forbidden) {
			t.Fatalf("unexpected result %+v, %v: %s", m, err, sent.String())
		}
	}
}
func TestDynamicToolHandOff(t *testing.T) {
	q := model.Request{Messages: []model.Message{{Role: "system", Text: "rules"}, {Role: "user", Text: "work"}}, Tools: []model.Args{{"function": model.Args{"name": "read_file", "description": "read", "parameters": model.Args{"type": "object"}}}}}
	input := initReply + threadReply + turnReply + `{"id":0,"method":"item/tool/call","params":{"threadId":"t","turnId":"r","callId":"c","tool":"read_file","arguments":{"path":"a"}}}`
	var sent bytes.Buffer
	client := Client{Model: "auto"}
	m, err := client.run(newRPC(strings.NewReader(input), &sent), q, nil)
	if err != nil || len(m.Calls) != 1 || m.Calls[0].Fn.Arguments != `{"path":"a"}` || m.Calls[0].ID != "c" {
		t.Fatalf("%+v %v", m, err)
	}
	for _, want := range []string{`"ephemeral":true`, `"isolatedDynamicTools":true`, `"environments":[]`, `"inputSchema"`, `"baseInstructions":"rules"`} {
		if !strings.Contains(sent.String(), want) {
			t.Fatal(sent.String())
		}
	}
	if strings.Contains(sent.String(), `"model":"auto"`) || strings.Contains(sent.String(), `"result":`) {
		t.Fatal(sent.String())
	}
	q.Messages = append(q.Messages, m, model.Message{Role: "tool", ID: "c", Text: "denied"})
	sent.Reset()
	input = initReply + strings.Replace(threadReply, `"modelProvider"`, `"model":"gpt-5.4","modelProvider"`, 1) + `{"id":4,"result":{}}
{"id":5,"result":{"turn":{"id":"r"}}}
{"method":"item/agentMessage/delta","params":{"threadId":"t","turnId":"r","delta":"ok"}}
{"method":"item/completed","params":{"threadId":"t","turnId":"r","item":{"type":"agentMessage","text":"ok"}}}
{"method":"thread/tokenUsage/updated","params":{"threadId":"t","turnId":"r","tokenUsage":{"last":{"inputTokens":50,"outputTokens":7}}}}
{"method":"turn/completed","params":{"threadId":"t","turn":{"id":"r","status":"completed"}}}
`
	var text string
	m, err = client.run(newRPC(strings.NewReader(input), &sent), q, func(d model.Delta) { text += d.Text })
	if err != nil || text != "ok" || m.Text != "ok" || m.Usage == nil || m.Usage.Model != "chatgpt/gpt-5.4" || m.Usage.InputTokens != 50 || !strings.Contains(sent.String(), `"output":"denied"`) || !strings.Contains(sent.String(), "thread/inject_items") {
		t.Fatalf("%+v %v %s", m, err, sent.String())
	}
}
func TestCodexInterruptedStream(t *testing.T) {
	input := initReply + threadReply + turnReply + `{"method":"item/agentMessage/delta","params":{"threadId":"t","turnId":"r","delta":"partial"}}`
	var sent bytes.Buffer
	m, err := (Client{}).run(newRPC(strings.NewReader(input), &sent), model.Request{}, nil)
	if err == nil || m.Text != "" || len(m.Calls) > 0 {
		t.Fatalf("%+v %v", m, err)
	}
}
func TestCodexEnvironment(t *testing.T) {
	for _, name := range []string{"OPENAI_API_KEY", "CODEX_API_KEY", "OPENAI_BASE_URL", "CODEX_ACCESS_TOKEN", "ANTHROPIC_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY"} {
		t.Setenv(name, "offline-marker")
	}
	cmd, err := Command(context.Background(), "login", "--device-auth")
	if err == errMissing {
		t.Skip("Codex CLI not installed")
	}
	if err != nil || strings.Contains(strings.Join(cmd.Env, " "), "offline-marker") {
		t.Fatal("credentials leaked to Codex")
	}
}
