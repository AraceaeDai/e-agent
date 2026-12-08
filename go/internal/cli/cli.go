package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"

	"eagent/extensions/mcp"
	"eagent/extensions/plugin"
	"eagent/internal/fileio"
	"eagent/internal/output"
	"eagent/sdk"
	"eagent/sdk/event"
)

func Run(in io.Reader, out io.Writer) {
	a := sdk.New()
	if s := os.Getenv("EAGENT_WINDOW"); s != "" {
		n, e := strconv.Atoi(s)
		if e != nil || n <= a.Reserve {
			fmt.Fprintln(out, "invalid EAGENT_WINDOW")
			return
		}
		a.Window = n
	}
	if d, e := os.UserConfigDir(); e == nil {
		a.Dir = filepath.Join(d, "eagent", fileio.Hash(a.Root))
	} else {
		fmt.Fprintln(out, e)
		return
	}
	if config := os.Getenv("EAGENT_MCP"); config != "" {
		closeAll, e := mcp.Connect(a.Tools, config)
		if e != nil {
			fmt.Fprintln(out, e)
		}
		defer closeAll()
	}
	if name := os.Getenv("EAGENT_PLUGIN"); name != "" {
		if name != "test-plan" {
			fmt.Fprintln(out, "unknown plugin")
			return
		}
		if e := a.Enable(plugin.Plan()); e != nil {
			fmt.Fprintln(out, e)
			return
		}
	}
	repl(a, in, out)
}

func repl(a *sdk.Agent, in io.Reader, out io.Writer) {
	r := bufio.NewReader(in)
	a.OnEvent = func(e event.Event) { output.Event(out, e) }
	a.Approve = func(detail string) bool {
		fmt.Fprintln(out, detail)
		fmt.Fprint(out, "Approve? [y/N] ")
		s, e := r.ReadString('\n')
		return e == nil && strings.TrimSpace(s) == "y"
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)
	for {
		fmt.Fprint(out, "> ")
		s, e := r.ReadString('\n')
		select {
		case <-sig:
			fmt.Fprintln(out, "cancelled")
			continue
		default:
		}
		s = strings.TrimSpace(s)
		switch {
		case s == "":
		case s == "/exit":
			return
		case s == "/help":
			fmt.Fprintln(out, plugin.Builtins)
			for n := range a.Commands() {
				fmt.Fprintln(out, n)
			}
		case s == "/compact":
			if err := a.Compact(context.Background()); err != nil {
				fmt.Fprintln(out, err)
			} else {
				fmt.Fprintln(out, "summarized messages", a.Cut)
			}
		case strings.HasPrefix(s, "/"):
			fmt.Fprintln(out, local(a, s))
		default:
			ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
			result, err := a.Run(ctx, s)
			fmt.Fprintln(out, output.Result(result.Text, result.LastCommand, result.Edited, err))
			cancel()
			select {
			case <-sig:
			default:
			}
		}
		if e != nil {
			if e != io.EOF {
				fmt.Fprintln(out, e)
			}
			return
		}
	}
}
