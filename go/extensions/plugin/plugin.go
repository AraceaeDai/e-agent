package plugin

import (
	"errors"
	"maps"
	"strings"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
)

const Builtins = "/help /exit /steer <text> /follow <text> /cancel /new /sessions /continue /tree [id] /fork [id] /clone /name [name] /export [file] /import <file> /copy /reload !command !!command /cost /resume <id> /compact /skills /skill <name> /plan /build /trust [on|off] /model [<name>|--refresh] /thinking [level] [--save] /reasoning /login [--device-auth]"

func builtinCommandNames() map[string]bool {
	names := map[string]bool{}
	for _, n := range strings.Fields(Builtins) {
		if strings.HasPrefix(n, "/") {
			names[n] = true
		}
	}
	return names
}

type Plugin struct {
	Commands map[string]func() string
	Tools    tool.Registry
	Before   func(model.Call) error
	After    func(model.Message) error
}

func Plan() Plugin {
	return Plugin{Commands: map[string]func() string{"/test-plan": func() string { return "Reproduce the failure, check the diff, rerun the failing test and full suite." }}}
}

type Set []Plugin

func (set *Set) Enable(registry *tool.Registry, p Plugin) error {
	names := builtinCommandNames()
	for _, old := range *set {
		for n := range old.Commands {
			names[n] = true
		}
	}
	for n, f := range p.Commands {
		if names[n] || f == nil || !strings.HasPrefix(n, "/") || strings.ContainsAny(n, " \t\n") {
			return errors.New("invalid or duplicate command " + n)
		}
	}
	next := maps.Clone(*registry)
	for n, t := range p.Tools {
		t.Risk = true
		if e := next.Add(n, t); e != nil {
			return e
		}
	}
	p.Commands = maps.Clone(p.Commands)
	*registry = next
	*set = append(*set, p)
	return nil
}
