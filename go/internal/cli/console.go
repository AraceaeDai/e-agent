package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"github.com/AraceaeDai/e-agent/go/extensions/plugin"
	"github.com/AraceaeDai/e-agent/go/internal/attachment"
	terminal "github.com/AraceaeDai/e-agent/go/internal/interactive"
	"github.com/AraceaeDai/e-agent/go/internal/models"
	"github.com/AraceaeDai/e-agent/go/internal/output"
	"github.com/AraceaeDai/e-agent/go/internal/review"
	"github.com/AraceaeDai/e-agent/go/sdk"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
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
	consoleWithConfig(a, in, out, interactive, nil)
}

func consoleWithConfig(a *sdk.Agent, in io.Reader, out io.Writer, interactive bool, cfg *runtimeConfig) {
	prevPolicy := a.Policy
	ownsPolicy := a.Policy == nil
	if ownsPolicy {
		a.Policy = policy.NewPolicy()
		defer func() { a.Policy = prevPolicy }()
	}
	if cfg == nil {
		cfg = &runtimeConfig{
			buildPolicy: a.Policy,
			selection:   &models.State{Name: strings.TrimSpace(os.Getenv("OPENAI_MODEL")), Stream: a.Stream != nil},
			useStream:   a.Stream != nil,
		}
	} else if cfg.buildPolicy == nil {
		cfg.buildPolicy = policy.NewPolicy()
	}
	lines := &input{reader: bufio.NewReader(in)}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)
	for !lines.eof {
		if cfg.project.Enabled() {
			fmt.Fprint(out, "[AI 审批] ")
		}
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
			fmt.Fprintln(out, "附加项目图片：@图.png 或 @\"截图 1.png\"")
			cmds := a.Commands()
			for n := range cmds {
				fmt.Fprintln(out, n)
			}
			for _, tmpl := range plugin.LoadCommandTemplates(a.Root, nil) {
				if cmds[tmpl.Name] == nil {
					fmt.Fprintln(out, tmpl.Name)
				}
			}
		case s == "/login" || s == "/login chatgpt" || s == "/login --device-auth":
			if !interactive {
				fmt.Fprintln(out, "请在交互终端运行 eagent login chatgpt")
				continue
			}
			if auth(strings.Fields(strings.TrimPrefix(s, "/")), out) == 0 {
				cfg.models(a).LoadCatalog(context.Background())
				fmt.Fprintln(out, localWithConfig(a, cfg, "/model chatgpt/auto"))
			}
		case s == "/compact":
			runCompact(a, out)
		case strings.HasPrefix(s, "/"):
			if expanded, ok := expandTemplateCommand(a, s); ok {
				runTurn(a, s, expanded, lines, out, interactive, sig, cfg.project, true)
			} else {
				fmt.Fprintln(out, localWithConfig(a, cfg, s))
			}
		default:
			runTurn(a, s, s, lines, out, interactive, sig, cfg.project, false)
		}
	}
}

type outcome struct {
	result sdk.Result
	err    error
}

func runCompact(a *sdk.Agent, out io.Writer) {
	prevEvent := a.OnEvent
	defer func() { a.OnEvent = prevEvent }()
	a.OnEvent = output.NewTurn(out).Event
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := a.Compact(ctx); err != nil {
		fmt.Fprintln(out, err)
	} else {
		fmt.Fprintln(out, "summarized messages", a.Cut)
	}
}

// Only the console writes output and consumes input. The worker owns session
// state until it sends done. Cancellation also releases a blocked approval.
func runTurn(a *sdk.Agent, raw, s string, lines *input, out io.Writer, interactive bool, sig <-chan os.Signal, project *review.Project, template bool) {
	shell := !template && strings.HasPrefix(raw, "!")
	var parts []sdk.ContentPart
	var err error
	if !shell {
		parts, err = attachment.Load(a.Root, raw, nil)
	}
	if err != nil {
		fmt.Fprintln(out, err)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	trusted := project.Enabled()
	prompt := "Approve? [y/a/N] "
	if trusted {
		if !template && !shell {
			ctx = review.Enable(ctx)
		}
		prompt = "Approve? [y/N] "
	}
	events := make(chan sdk.Event)
	approvals := make(chan sdk.ApprovalRequest)
	answers := make(chan sdk.ApprovalDecision)
	done := make(chan outcome)
	prevEvent, prevApprove, prevApprover, prevPolicy := a.OnEvent, a.Approve, a.Approver, a.Policy
	if a.Policy == nil {
		a.Policy = policy.NewPolicy()
	}
	defer func() { a.OnEvent, a.Approve, a.Approver, a.Policy = prevEvent, prevApprove, prevApprover, prevPolicy }()
	a.OnEvent = func(e sdk.Event) { events <- e }
	a.Approver = func(reqCtx context.Context, req sdk.ApprovalRequest) (sdk.ApprovalDecision, error) {
		if err := reqCtx.Err(); err != nil {
			return sdk.Deny, err
		}
		select {
		case approvals <- req:
		case <-reqCtx.Done():
			return sdk.Deny, reqCtx.Err()
		case <-ctx.Done():
			return sdk.Deny, ctx.Err()
		}
		select {
		case dec := <-answers:
			if err := reqCtx.Err(); err != nil {
				return sdk.Deny, err
			}
			if err := ctx.Err(); err != nil {
				return sdk.Deny, ctx.Err()
			}
			return dec, nil
		case <-reqCtx.Done():
			return sdk.Deny, reqCtx.Err()
		case <-ctx.Done():
			return sdk.Deny, ctx.Err()
		}
	}
	go func() {
		if shell {
			r, err := terminal.Shell(ctx, a, raw)
			done <- outcome{r, err}
			return
		}
		r, err := a.RunWithParts(ctx, s, parts...)
		done <- outcome{r, err}
	}()
	var approving bool
	started := shell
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
		case req := <-approvals:
			fmt.Fprintln(out, req.EffectiveDetail())
			if lines.eof {
				select {
				case answers <- sdk.Deny:
				case <-ctx.Done():
				}
				continue
			}
			approving = true
			fmt.Fprint(out, prompt)
		case l := <-read:
			lines.consumed(l, out)
			if l.text == "/cancel" {
				cancel()
				approving = false
				continue
			}
			cmd, arg, _ := strings.Cut(l.text, " ")
			if approving && (lines.eof || !interactive || (cmd != "/steer" && cmd != "/follow")) {
				dec := sdk.Deny
				if l.err == nil {
					switch strings.ToLower(strings.TrimSpace(l.text)) {
					case "y":
						dec = sdk.AllowOnce
					case "a":
						if !trusted {
							dec = sdk.AllowSession
						}
					}
				}
				select {
				case answers <- dec:
				case <-ctx.Done():
				}
				approving = false
				continue
			}
			var err error
			switch cmd {
			case "/steer", "/follow":
				if shell {
					fmt.Fprintln(out, "本地命令运行中，仅支持 /cancel")
					continue
				}
				text := strings.TrimSpace(arg)
				var parts []sdk.ContentPart
				parts, err = attachment.Load(a.Root, text, nil)
				if err == nil {
					if cmd == "/steer" {
						err = a.SteerWithParts(text, parts...)
					} else {
						err = a.FollowUpWithParts(text, parts...)
					}
				}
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
				fmt.Fprint(out, prompt)
			}
		case v := <-done:
			if shell {
				if v.result.Text != "" {
					fmt.Fprintln(out, v.result.Text)
				}
				if v.err != nil {
					fmt.Fprintln(out, v.err)
				}
				return
			}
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
