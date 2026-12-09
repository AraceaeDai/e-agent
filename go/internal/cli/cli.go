package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"eagent/extensions/mcp"
	"eagent/extensions/plugin"
	"eagent/internal/fileio"
	"eagent/internal/tui"
	"eagent/providers/openai"
	"eagent/sdk"
	"github.com/charmbracelet/x/term"
)

func Run(in io.Reader, out io.Writer) {
	a := sdk.New()
	if os.Getenv("EAGENT_STREAM") == "1" {
		a.Stream = openai.Stream
	}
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
	stdin, okIn := in.(*os.File)
	stdout, okOut := out.(*os.File)
	if okIn && okOut && term.IsTerminal(stdin.Fd()) && term.IsTerminal(stdout.Fd()) && os.Getenv("EAGENT_PLAIN") != "1" && os.Getenv("TERM") != "dumb" {
		if err := tui.Run(a, in, out, func(s string) string { return local(a, s) }); err != nil {
			fmt.Fprintln(out, err)
		}
		return
	}
	console(a, in, out, okIn && term.IsTerminal(stdin.Fd()))
}
