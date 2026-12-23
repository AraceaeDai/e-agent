package interactive

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"unicode"

	"github.com/AraceaeDai/e-agent/go/sdk"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
	"github.com/charmbracelet/x/ansi"
)

// Shell handles direct user input only. A template expansion or model output
// must never enter this path. Use the same policy and approval UI as tools.
func Shell(ctx context.Context, a *sdk.Agent, raw string) (sdk.Result, error) {
	private := strings.HasPrefix(raw, "!!")
	prefix := "!"
	if private {
		prefix = "!!"
	}
	cmd := strings.TrimSpace(strings.TrimPrefix(raw, prefix))
	if cmd == "" {
		return sdk.Result{}, errors.New("请输入要执行的命令")
	}
	argv := []string{"/bin/sh", "-c", cmd}
	if runtime.GOOS == "windows" {
		argv = []string{"powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", cmd}
	}
	args, _ := json.Marshal(sdk.Args{"argv": argv})
	call := sdk.Call{ID: rand.Text(), Type: "function", Fn: sdk.Function{Name: "run_command", Arguments: string(args)}}
	// Never make private output available via the current session's read_output.
	id := a.ID
	if private || id == "" {
		id = rand.Text()
	}
	msg, _, err := a.Tools.ExecCall(tool.WithSessionID(ctx, id), call, a.Policy, a.Approver, a.Approve, a.Tainted)
	if err != nil {
		return sdk.Result{}, err
	}
	if ctx.Err() != nil {
		return sdk.Result{}, ctx.Err()
	}
	var out struct {
		Exit           *int
		Stdout, Stderr string
	}
	if json.Unmarshal([]byte(msg.Text), &out) != nil || out.Exit == nil {
		return sdk.Result{}, errors.New(msg.Text)
	}
	body := strings.TrimRight(out.Stdout, "\n\r")
	if out.Stderr != "" {
		body += "\n" + strings.TrimRight(out.Stderr, "\n\r")
	}
	body = strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, ansi.Strip(body))
	result := sdk.Result{Text: fmt.Sprintf("%s\n退出码 %d", body, *out.Exit)}
	if private {
		return result, nil
	}
	next := a.Session
	next.ID = id
	next.Tainted = true
	next.LastCommand = fmt.Sprintf("%s exit=%d", args, *out.Exit)
	if *out.Exit != 0 {
		next.LastCommand = "FAILED: " + next.LastCommand
	}
	next.LastExit = out.Exit
	text := "本地命令 " + cmd + "\n" + sdk.WrapUntrusted("run_command", msg.Text)
	next.History = append(next.History[:len(next.History):len(next.History)], sdk.Message{Role: "user", Text: text})
	if err := next.Save(a.Dir, a.Root); err != nil {
		return result, err
	}
	a.Session = next
	return result, nil
}
