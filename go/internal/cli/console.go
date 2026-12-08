package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"eagent/extensions/plugin"
	"eagent/internal/output"
	"eagent/sdk"
)

type line struct {
	text string
	err  error
}

// Keep at most one outstanding read across turns. A running script reads
// only when a tool needs approval, so later prompts stay in order.
type input struct {
	reader  *bufio.Reader
	pending chan line
	eof     bool
}

func (i *input) next() <-chan line {
	if i.eof {
		return nil
	}
	if i.pending == nil {
		ch := make(chan line, 1)
		i.pending = ch
		go func() { s, err := i.reader.ReadString('\n'); ch <- line{strings.TrimSpace(s), err} }()
	}
	return i.pending
}
func (i *input) consumed(l line, out io.Writer) {
	i.pending = nil
	i.eof = l.err != nil
	if l.err != nil && l.err != io.EOF {
		fmt.Fprintln(out, l.err)
	}
}

func console(a *sdk.Agent, in io.Reader, out io.Writer, interactive bool) {
	lines := &input{reader: bufio.NewReader(in)}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)
	for !lines.eof {
		fmt.Fprint(out, "> ")
		var l line
		select {
		case <-sig:
			fmt.Fprintln(out, "cancelled")
			continue
		case l = <-lines.next():
			lines.consumed(l, out)
		}
		s := l.text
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
			a.OnEvent = func(e sdk.Event) { output.Event(out, e) }
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
			err := a.Compact(ctx)
			stop()
			if err != nil {
				fmt.Fprintln(out, err)
			} else {
				fmt.Fprintln(out, "summarized messages", a.Cut)
			}
		case strings.HasPrefix(s, "/"):
			fmt.Fprintln(out, local(a, s))
		default:
			runTurn(a, s, lines, out, interactive, sig)
		}
	}
}

type outcome struct {
	result sdk.Result
	err    error
}

// Only the console writes output and consumes input. The worker owns session
// state until it sends done. Cancellation also releases a blocked approval.
func runTurn(a *sdk.Agent, s string, lines *input, out io.Writer, interactive bool, sig <-chan os.Signal) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := make(chan sdk.Event)
	approvals := make(chan string)
	answers := make(chan bool)
	done := make(chan outcome)
	prevEvent, prevApprove := a.OnEvent, a.Approve
	defer func() { a.OnEvent, a.Approve = prevEvent, prevApprove }()
	a.OnEvent = func(e sdk.Event) { events <- e }
	a.Approve = func(detail string) bool {
		select {
		case approvals <- detail:
		case <-ctx.Done():
			return false
		}
		select {
		case yes := <-answers:
			return yes && ctx.Err() == nil
		case <-ctx.Done():
			return false
		}
	}
	go func() { r, err := a.Run(ctx, s); done <- outcome{r, err} }()
	var approving, started bool
	display := output.NewTurn(out)
	for {
		var read <-chan line
		if approving || (interactive && started && ctx.Err() == nil) {
			read = lines.next()
		}
		select {
		case <-sig:
			cancel()
			approving = false
		case e := <-events:
			if e.Kind == sdk.RunStarted {
				started = true
			}
			display.Event(e)
		case detail := <-approvals:
			fmt.Fprintln(out, detail)
			if lines.eof {
				select {
				case answers <- false:
				case <-ctx.Done():
				}
				continue
			}
			approving = true
			fmt.Fprint(out, "Approve? [y/N] ")
		case l := <-read:
			lines.consumed(l, out)
			if l.text == "/cancel" {
				cancel()
				approving = false
				continue
			}
			cmd, arg, _ := strings.Cut(l.text, " ")
			if approving && (lines.eof || !interactive || (cmd != "/steer" && cmd != "/follow")) {
				select {
				case answers <- l.err == nil && l.text == "y":
				case <-ctx.Done():
				}
				approving = false
				continue
			}
			var err error
			switch cmd {
			case "/steer":
				err = a.Steer(strings.TrimSpace(arg))
			case "/follow":
				err = a.FollowUp(strings.TrimSpace(arg))
			case "":
				continue
			default:
				fmt.Fprintln(out, "running: use /steer <text>, /follow <text> or /cancel")
				continue
			}
			if err != nil {
				fmt.Fprintln(out, err)
			} else {
				fmt.Fprintln(out, "queued", cmd)
			}
			if approving {
				fmt.Fprint(out, "Approve? [y/N] ")
			}
		case v := <-done:
			display.Finish(v.result.Text, v.result.LastCommand, v.result.Edited, v.err)
			steer, follow := a.DrainPending()
			for _, s := range steer {
				fmt.Fprintln(out, "pending /steer", s)
			}
			for _, s := range follow {
				fmt.Fprintln(out, "pending /follow", s)
			}
			return
		}
	}
}
