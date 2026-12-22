package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"

	"github.com/AraceaeDai/e-agent/go/providers/codex"
)

// Handle auth before reading any project files or launching MCP processes.
func auth(args []string, out io.Writer) int {
	var command []string
	switch {
	case slices.Equal(args, []string{"login"}), slices.Equal(args, []string{"login", "chatgpt"}):
		command = []string{"login"}
	case slices.Equal(args, []string{"login", "--device-auth"}), slices.Equal(args, []string{"login", "chatgpt", "--device-auth"}):
		command = []string{"login", "--device-auth"}
	case slices.Equal(args, []string{"login", "status"}):
		command = []string{"login", "status"}
	case slices.Equal(args, []string{"logout", "chatgpt"}):
		command = []string{"logout"}
	default:
		fmt.Fprintln(out, "usage: eagent login [chatgpt] [--device-auth] | login status | logout chatgpt (shared Codex login)")
		return 2
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	cmd, err := codex.Command(ctx, command...)
	if err == nil {
		cmd.Stdout, cmd.Stderr = out, out
		err = cmd.Run()
	}
	if err != nil {
		fmt.Fprintln(out, err)
		return 1
	}
	if args[0] == "login" && !slices.Contains(args, "status") {
		fmt.Fprintln(out, "使用 ChatGPT 订阅启动：eagent --provider chatgpt")
	}
	return 0
}
