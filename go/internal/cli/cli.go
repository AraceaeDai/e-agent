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
	"eagent/providers/openai"
	"eagent/sdk"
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
	interactive := false
	if f, ok := in.(*os.File); ok {
		if info, err := f.Stat(); err == nil {
			interactive = info.Mode()&os.ModeCharDevice != 0
		}
	}
	console(a, in, out, interactive)
}
