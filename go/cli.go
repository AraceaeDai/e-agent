package agent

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
)

func Run(in io.Reader, out io.Writer) {
	a := New()
	if s := os.Getenv("EAGENT_WINDOW"); s != "" {
		n, e := strconv.Atoi(s)
		if e != nil || n <= a.Reserve {
			fmt.Fprintln(out, "invalid EAGENT_WINDOW")
			return
		}
		a.Window = n
	}
	if d, e := os.UserConfigDir(); e == nil {
		a.Dir = filepath.Join(d, "eagent", hash(a.Root))
	} else {
		fmt.Fprintln(out, e)
		return
	}
	if config := os.Getenv("EAGENT_MCP"); config != "" {
		closeAll, e := a.connect(config)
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
		if e := a.Enable(plan()); e != nil {
			fmt.Fprintln(out, e)
			return
		}
	}
	a.repl(in, out)
}
func (a *Agent) repl(in io.Reader, out io.Writer) {
	r := bufio.NewReader(in)
	a.Out = out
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
			fmt.Fprintln(out, builtins)
			for _, p := range a.plugins {
				for n := range p.Commands {
					fmt.Fprintln(out, n)
				}
			}
		case s == "/compact":
			if err := a.compact(context.Background()); err != nil {
				fmt.Fprintln(out, err)
			} else {
				fmt.Fprintln(out, "summarized messages", a.Cut)
			}
		case strings.HasPrefix(s, "/"):
			fmt.Fprintln(out, a.local(s))
		default:
			ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
			fmt.Fprintln(out, displayResult(a.Run(ctx, s)))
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
