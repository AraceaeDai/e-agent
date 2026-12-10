package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/AraceaeDai/e-agent/go/extensions/mcp"
	"github.com/AraceaeDai/e-agent/go/extensions/plugin"
	"github.com/AraceaeDai/e-agent/go/internal/fileio"
	"github.com/AraceaeDai/e-agent/go/internal/output"
	"github.com/AraceaeDai/e-agent/go/internal/tui"
	"github.com/AraceaeDai/e-agent/go/providers/openai"
	"github.com/AraceaeDai/e-agent/go/sdk"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
	"github.com/charmbracelet/x/term"
)

// Version is the CLI version string and may be overridden at build time via -ldflags.
var Version = "dev"

func Run(in io.Reader, out io.Writer) {
	RunArgs(nil, in, out)
}

func RunArgs(args []string, in io.Reader, out io.Writer) int {
	fs := flag.NewFlagSet("eagent", flag.ContinueOnError)
	fs.SetOutput(out)

	var (
		modelName     string
		dir           string
		resumeID      string
		prompt        string
		stream        bool
		plain         bool
		allowReadOnly bool
		showVersion   bool
	)
	fs.StringVar(&modelName, "model", "", "override model name")
	fs.StringVar(&dir, "dir", "", "project workspace root directory")
	fs.StringVar(&resumeID, "resume", "", "resume session by ID")
	fs.StringVar(&prompt, "prompt", "", "run a single prompt non-interactively and exit")
	fs.StringVar(&prompt, "p", "", "shorthand for --prompt")
	fs.BoolVar(&stream, "stream", false, "enable streaming model responses")
	fs.BoolVar(&plain, "plain", false, "force line-by-line console mode")
	fs.BoolVar(&allowReadOnly, "allow-readonly", false, "auto-allow safe read-only commands")
	fs.BoolVar(&showVersion, "version", false, "print version and exit")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if showVersion {
		fmt.Fprintln(out, Version)
		return 0
	}

	var hasPrompt bool
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "p" || f.Name == "prompt" {
			hasPrompt = true
		}
	})

	var a *sdk.Agent
	if dir != "" {
		root, err := filepath.Abs(dir)
		if err != nil {
			fmt.Fprintln(out, err)
			return 1
		}
		info, err := os.Stat(root)
		if err != nil {
			fmt.Fprintln(out, err)
			return 1
		}
		if !info.IsDir() {
			fmt.Fprintf(out, "not a directory: %s\n", root)
			return 1
		}
		a = sdk.NewAt(root)
	} else {
		a = sdk.New()
	}

	useStream := stream || os.Getenv("EAGENT_STREAM") == "1"
	if modelName != "" {
		cfg := openai.ConfigFromEnv()
		cfg.Model = modelName
		client := openai.NewClient(cfg)
		a.Model = client.Online
		if useStream {
			a.Stream = client.Stream
		}
	} else if useStream {
		a.Stream = openai.Stream
	}

	if allowReadOnly {
		a.Policy = policy.NewPolicy(policy.ReadOnlyCommandsRule())
	}

	if s := os.Getenv("EAGENT_WINDOW"); s != "" {
		n, e := strconv.Atoi(s)
		if e != nil || n <= a.Reserve {
			fmt.Fprintln(out, "invalid EAGENT_WINDOW")
			return 1
		}
		a.Window = n
	}
	if d, e := os.UserConfigDir(); e == nil {
		a.Dir = filepath.Join(d, "eagent", fileio.Hash(a.Root))
	} else {
		fmt.Fprintln(out, e)
		return 1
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
			return 1
		}
		if e := a.Enable(plugin.Plan()); e != nil {
			fmt.Fprintln(out, e)
			return 1
		}
	}
	if resumeID != "" {
		pending, err := a.Resume(resumeID)
		if err != nil {
			fmt.Fprintln(out, err)
			return 1
		}
		for _, m := range pending {
			fmt.Fprintln(out, "resumed", resumeID, m.ID, m.Text)
		}
	}

	if hasPrompt {
		if strings.TrimSpace(prompt) == "" {
			fmt.Fprintln(out, "empty prompt")
			return 1
		}
		return runSingleShot(a, prompt, out)
	}

	replWithPlain(a, in, out, plain)
	return 0
}

func runSingleShot(a *sdk.Agent, prompt string, out io.Writer) int {
	prevEvent := a.OnEvent
	defer func() { a.OnEvent = prevEvent }()
	display := output.NewTurn(out)
	a.OnEvent = display.Event
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	res, err := a.Run(ctx, prompt)
	display.Finish(res.Text, res.LastCommand, res.Edited, err)
	if err != nil || res.Status != sdk.Completed {
		return 1
	}
	return 0
}

func repl(a *sdk.Agent, in io.Reader, out io.Writer) {
	replWithPlain(a, in, out, false)
}

func replWithPlain(a *sdk.Agent, in io.Reader, out io.Writer, forcePlain bool) {
	stdin, okIn := in.(*os.File)
	stdout, okOut := out.(*os.File)
	if !forcePlain && okIn && okOut && term.IsTerminal(stdin.Fd()) && term.IsTerminal(stdout.Fd()) && os.Getenv("EAGENT_PLAIN") != "1" && os.Getenv("TERM") != "dumb" {
		if err := tui.Run(a, in, out, func(s string) string { return local(a, s) }); err != nil {
			fmt.Fprintln(out, err)
		}
		return
	}
	console(a, in, out, okIn && term.IsTerminal(stdin.Fd()))
}
