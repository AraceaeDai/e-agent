// Package codex uses the local Codex app-server. Only Codex manages OAuth secrets.
package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

var errMissing = errors.New("需要支持 isolatedDynamicTools 的 Codex CLI，请安装或更新 codex 并加入 PATH")

// Command runs outside the project so project config cannot select a gateway.
// Don't let API credentials or OpenAI-compatible endpoints override the subscription.
func Command(ctx context.Context, args ...string) (*exec.Cmd, error) {
	cmd := exec.CommandContext(ctx, "codex", args...)
	if cmd.Err != nil {
		return nil, errMissing
	}
	cmd.Dir = os.TempDir()
	cmd.Env = []string{}
	for _, v := range os.Environ() {
		key, _, _ := strings.Cut(v, "=")
		switch strings.ToUpper(key) {
		case "OPENAI_API_KEY", "OPENAI_RESPONSES_API_KEY", "CODEX_API_KEY", "OPENAI_BASE_URL", "CODEX_ACCESS_TOKEN", "ANTHROPIC_API_KEY", "GOOGLE_API_KEY", "GEMINI_API_KEY", "CODEX_THREAD_ID":
			continue
		}
		cmd.Env = append(cmd.Env, v)
	}
	return cmd, nil
}

type rpc struct {
	send  *json.Encoder
	lines *bufio.Scanner
	seq   int
}
type frame struct {
	ID                    json.RawMessage
	Method                string
	Params, Result, Error json.RawMessage
}

func newRPC(in io.Reader, out io.Writer) *rpc {
	lines := bufio.NewScanner(in)
	lines.Buffer(nil, 32<<20)
	return &rpc{lines: lines, send: json.NewEncoder(out)}
}
func (r *rpc) next() (frame, error) {
	var f frame
	if !r.lines.Scan() || json.Unmarshal(r.lines.Bytes(), &f) != nil {
		return f, errors.New("Codex 连接中断或响应无效，请检查 codex 版本和登录状态")
	}
	return f, nil
}

func (r *rpc) call(method string, params model.Args, result any) error {
	r.seq++
	if err := r.send.Encode(model.Args{"id": r.seq, "method": method, "params": params}); err != nil {
		return err
	}
	for {
		f, err := r.next()
		if err != nil {
			return err
		}
		if len(f.ID) == 0 {
			continue
		}
		if f.Method != "" || string(f.ID) != fmt.Sprint(r.seq) || len(f.Error) > 0 || json.Unmarshal(f.Result, result) != nil {
			return fmt.Errorf("Codex %s 失败，请检查 CLI 版本、登录和模型权限", method)
		}
		return nil
	}
}

func (r *rpc) initialize() error {
	var ignore any
	if err := r.call("initialize", model.Args{"clientInfo": model.Args{"name": "eagent", "version": "1.0"}, "capabilities": model.Args{"experimentalApi": true}}, &ignore); err != nil {
		return err
	}
	if err := r.send.Encode(model.Args{"method": "initialized", "params": model.Args{}}); err != nil {
		return err
	}
	var account struct{ Account struct{ Type string } }
	if err := r.call("account/read", model.Args{"refreshToken": false}, &account); err != nil {
		return err
	}
	if account.Account.Type != "chatgpt" {
		return errors.New("需要 ChatGPT 订阅登录，请运行 eagent login chatgpt（不会改用 API Key）")
	}
	return nil
}

type Client struct{ Model, Reasoning string }

func (c Client) Online(ctx context.Context, q model.Request) (model.Message, error) {
	return c.Stream(ctx, q, nil)
}
func (c Client) Stream(ctx context.Context, q model.Request, emit func(model.Delta)) (model.Message, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	var msg model.Message
	err := withServer(ctx, func(r *rpc) error {
		var err error
		msg, err = c.run(r, q, emit)
		return err
	})
	if err != nil {
		return model.Message{}, err
	}
	return msg, nil
}

func withServer(ctx context.Context, run func(*rpc) error) error {
	cmd, err := Command(ctx, "app-server")
	if err != nil {
		return err
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	// One ephemeral process per model step. No hidden session survives switching,
	// compaction, an approval refusal, or a cancelled request.
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	err = run(newRPC(out, in))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}
