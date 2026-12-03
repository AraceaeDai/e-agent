package agent

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
)

func Run(in io.Reader, out io.Writer) {
	a := New()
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
			fmt.Fprintln(out, "/help /exit")
		case strings.HasPrefix(s, "/"):
			fmt.Fprintln(out, "unknown command")
		default:
			ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
			fmt.Fprintln(out, a.Ask(ctx, s))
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
