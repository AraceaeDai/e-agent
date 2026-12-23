package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"

	"github.com/AraceaeDai/e-agent/go/extensions/mcp"
	"github.com/AraceaeDai/e-agent/go/extensions/plugin"
	"github.com/AraceaeDai/e-agent/go/extensions/skill"
	"github.com/AraceaeDai/e-agent/go/internal/attachment"
	"github.com/AraceaeDai/e-agent/go/internal/fileio"
	"github.com/AraceaeDai/e-agent/go/internal/models"
	"github.com/AraceaeDai/e-agent/go/internal/output"
	"github.com/AraceaeDai/e-agent/go/internal/review"
	"github.com/AraceaeDai/e-agent/go/internal/tui"
	"github.com/AraceaeDai/e-agent/go/sdk"
	"github.com/AraceaeDai/e-agent/go/sdk/event"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
	"github.com/charmbracelet/x/term"
)

// Version is the CLI version string and may be overridden at build time via -ldflags.
var Version = "dev"

func resolvedVersion() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return versionString(Version, nil)
	}
	return versionString(Version, bi)
}

func versionString(configured string, bi *debug.BuildInfo) string {
	if v := strings.TrimSpace(configured); v != "" && v != "dev" {
		return v
	}
	if bi != nil {
		if v := strings.TrimSpace(bi.Main.Version); v != "" && v != "(devel)" {
			return v
		}
	}
	if v := strings.TrimSpace(configured); v != "" {
		return v
	}
	return "dev"
}

func Run(in io.Reader, out io.Writer) {
	RunArgs(nil, in, out)
}

func RunArgs(args []string, in io.Reader, out io.Writer) int {
	if len(args) > 0 && (args[0] == "login" || args[0] == "logout") {
		return auth(args, out)
	}
	fs := flag.NewFlagSet("eagent", flag.ContinueOnError)
	fs.SetOutput(out)

	var (
		provider      string
		modelName     string
		dir           string
		resumeID      string
		continueLast  bool
		prompt        string
		images        []string
		reasoning     string
		stream        bool
		plain         bool
		inline        bool
		allowReadOnly bool
		planMode      bool
		jsonOutput    bool
		showVersion   bool
	)
	fs.StringVar(&provider, "provider", "", "openai, chatgpt (eagent login chatgpt), responses, anthropic, gemini")
	fs.StringVar(&modelName, "model", "", "override model name")
	fs.StringVar(&dir, "dir", "", "project workspace root directory")
	fs.BoolVar(&continueLast, "continue", false, "continue the most recent session in this workspace")
	fs.BoolVar(&continueLast, "c", false, "shorthand for --continue")
	fs.StringVar(&resumeID, "resume", "", "resume session by ID")
	fs.StringVar(&prompt, "prompt", "", "run a single prompt non-interactively and exit")
	fs.StringVar(&prompt, "p", "", "shorthand for --prompt")
	addImage := func(path string) error { images = append(images, path); return nil }
	fs.Func("image", "attach a local image to a single prompt (repeatable)", addImage)
	fs.Func("i", "shorthand for --image", addImage)
	fs.StringVar(&reasoning, "reasoning", "", "override reasoning mode (auto, off, minimal, low, medium, high, xhigh, max, ultra, persistent)")
	fs.BoolVar(&stream, "stream", false, "enable streaming model responses")
	fs.BoolVar(&plain, "plain", false, "force line-by-line console mode")
	fs.BoolVar(&inline, "inline", false, "use inline TUI viewport with native terminal scrollback")
	fs.BoolVar(&allowReadOnly, "allow-readonly", false, "auto-allow safe read-only commands")
	fs.BoolVar(&planMode, "plan", false, "start in read-only plan mode")
	fs.BoolVar(&jsonOutput, "json", false, "emit newline-delimited JSON events (requires --prompt or --image)")
	fs.BoolVar(&showVersion, "version", false, "print version and exit")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if showVersion {
		fmt.Fprintln(out, resolvedVersion())
		return 0
	}

	if continueLast && resumeID != "" {
		fmt.Fprintln(out, "--continue and --resume cannot be combined")
		return 2
	}
	hasPrompt := len(images) > 0
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "p" || f.Name == "prompt" {
			hasPrompt = true
		}
	})
	if strings.HasPrefix(strings.TrimSpace(prompt), "!!") {
		fmt.Fprintln(out, "!! 仅适用于交互模式，未发送给模型")
		return 2
	}
	if jsonOutput && !hasPrompt {
		fmt.Fprintln(out, "--json requires --prompt")
		return 2
	}
	if reasoning != "" {
		switch strings.ToLower(strings.TrimSpace(reasoning)) {
		case "auto", "enabled", "disabled", "on", "off", "none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra", "persistent":
		default:
			fmt.Fprintf(out, "invalid --reasoning value %q\n", reasoning)
			return 2
		}
	}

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

	if a.Tools != nil {
		if _, ok := a.Tools["read_skill"]; !ok {
			skill.RegisterTool(a.Tools, a.Root)
		}
	}

	useStream := stream || os.Getenv("EAGENT_STREAM") == "1"
	_, err := models.Resolve(provider, "", modelName)
	if err != nil {
		fmt.Fprintln(out, err)
		return 2
	}

	project, e := review.Load(a.Root)
	if e != nil {
		fmt.Fprintln(out, e)
		return 1
	}
	var buildPolicy *policy.Policy
	if allowReadOnly {
		buildPolicy = project.Policy(policy.ReadOnlyCommandsRule())
	}
	if planMode {
		a.Policy = project.Policy(policy.PlanModeRules()...)
	} else if buildPolicy != nil {
		a.Policy = buildPolicy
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

	if continueLast {
		resumeID, err = latest(a.Dir, a.Root)
		if err != nil {
			fmt.Fprintln(out, err)
			return 1
		}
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
	baseTools := maps.Clone(a.Tools)
	closeAll := func() {}
	defer func() { closeAll() }()
	projectActive := false
	connect := func(raw string) string {
		closeAll()
		a.Tools = maps.Clone(baseTools)
		projectActive = raw != ""
		var err error
		closeAll, err = mcp.ConnectConfigured(a.Tools, a.Root, os.Getenv("EAGENT_MCP"), raw)
		if err != nil {
			a.Tools = maps.Clone(baseTools)
			return err.Error()
		}
		return ""
	}
	reloadMCP := func() string {
		raw, skipped := project.ProjectMCP()
		msg := connect(raw)
		if skipped && !jsonOutput {
			return strings.TrimSpace("项目配置未经信任或已变化，已跳过 .mcp.json。核对后可用 /trust on 信任项目并执行 /reload。 " + msg)
		}
		return msg
	}
	if msg := reloadMCP(); msg != "" {
		fmt.Fprintln(out, msg)
	}
	stopProjectMCP := func() {
		if projectActive {
			if msg := connect(""); msg != "" {
				fmt.Fprintln(out, msg)
			}
		}
	}
	if resumeID != "" {
		pending, err := a.Resume(resumeID)
		if err != nil {
			fmt.Fprintln(out, err)
			return 1
		}
		if !jsonOutput {
			for _, m := range pending {
				fmt.Fprintln(out, "resumed", resumeID, m.ID, m.Text)
			}
		}
	}

	selection := &models.State{Stream: useStream}
	if err := selection.Start(a, provider, modelName, reasoning); err != nil {
		fmt.Fprintln(out, err)
		return 2
	}
	if hasPrompt {
		if strings.TrimSpace(prompt) == "" && len(images) == 0 {
			fmt.Fprintln(out, "empty prompt")
			return 1
		}
		ctx := context.Background()
		parts, err := attachment.Load(a.Root, prompt, images)
		if err != nil {
			fmt.Fprintln(out, err)
			return 1
		}
		if expanded, ok := expandTemplateCommand(a, prompt); ok {
			prompt = expanded
		} else if project.Enabled() {
			ctx = review.Enable(ctx)
		}
		if jsonOutput {
			return runSingleShotJSON(ctx, a, prompt, out, parts...)
		}
		return runSingleShot(ctx, a, prompt, out, parts...)
	}

	useInline := inline || os.Getenv("EAGENT_INLINE") == "1"
	rtCfg := &runtimeConfig{
		project:        project,
		stopProjectMCP: stopProjectMCP,
		reloadMCP:      reloadMCP,
		buildPolicy:    buildPolicy,
		selection:      selection,
		useStream:      useStream,
		planMode:       planMode,
		inline:         useInline,
	}
	replWithConfig(a, in, out, plain, rtCfg)
	return 0
}

func runSingleShot(ctx context.Context, a *sdk.Agent, prompt string, out io.Writer, parts ...sdk.ContentPart) int {
	prevEvent := a.OnEvent
	defer func() { a.OnEvent = prevEvent }()
	display := output.NewTurn(out)
	a.OnEvent = display.Event
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	res, err := a.RunWithParts(ctx, prompt, parts...)
	display.Finish(res.Text, res.LastCommand, res.Edited, err)
	if err != nil || res.Status != sdk.Completed {
		return 1
	}
	return 0
}

func runSingleShotJSON(ctx context.Context, a *sdk.Agent, prompt string, out io.Writer, parts ...sdk.ContentPart) int {
	prevEvent := a.OnEvent
	defer func() { a.OnEvent = prevEvent }()
	secrets := []string{os.Getenv("OPENAI_API_KEY"), os.Getenv("OPENAI_RESPONSES_API_KEY"), os.Getenv("ANTHROPIC_API_KEY"), os.Getenv("GEMINI_API_KEY"), os.Getenv("GOOGLE_API_KEY")}
	var mu sync.Mutex
	a.OnEvent = func(e sdk.Event) {
		safe := event.Redact(e, secrets...)
		b, err := json.Marshal(safe)
		if err != nil {
			return
		}
		b = append(b, '\n')
		mu.Lock()
		_, _ = out.Write(b)
		mu.Unlock()
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	res, err := a.RunWithParts(ctx, prompt, parts...)
	if err != nil || res.Status != sdk.Completed {
		return 1
	}
	return 0
}

func repl(a *sdk.Agent, in io.Reader, out io.Writer) {
	replWithPlain(a, in, out, false)
}

func replWithPlain(a *sdk.Agent, in io.Reader, out io.Writer, forcePlain bool) {
	replWithConfig(a, in, out, forcePlain, nil)
}

func replWithConfig(a *sdk.Agent, in io.Reader, out io.Writer, forcePlain bool, cfg *runtimeConfig) {
	stdin, okIn := in.(*os.File)
	stdout, okOut := out.(*os.File)
	if !forcePlain && okIn && okOut && term.IsTerminal(stdin.Fd()) && term.IsTerminal(stdout.Fd()) && os.Getenv("EAGENT_PLAIN") != "1" && os.Getenv("TERM") != "dumb" {
		var opts tui.Options
		if cfg != nil {
			opts = tui.Options{
				Project:     cfg.project,
				Plan:        cfg.planMode,
				Stream:      cfg.useStream,
				Inline:      cfg.inline,
				Selection:   cfg.selection,
				Version:     resolvedVersion(),
				BuildPolicy: cfg.buildPolicy,
			}
		}
		if err := tui.RunWithOptions(a, in, out, func(s string) string { return localWithConfig(a, cfg, s) }, opts); err != nil {
			fmt.Fprintln(out, err)
		}
		return
	}
	consoleWithConfig(a, in, out, okIn && term.IsTerminal(stdin.Fd()), cfg)
}
