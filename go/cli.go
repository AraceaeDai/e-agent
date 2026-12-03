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
	r := bufio.NewReader(in)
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
			fmt.Fprintln(out, reply(ctx, s))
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
func reply(ctx context.Context, s string) string {
	m, e := Online(ctx, Request{Messages: []Message{{Role: "user", Text: s}}})
	if e != nil {
		return e.Error()
	}
	return m.Text
}
