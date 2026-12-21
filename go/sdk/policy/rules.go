package policy

import "strings"

// AllowToolRule returns a Rule that auto-allows the named tools.
func AllowToolRule(tools ...string) Rule {
	allowed := make(map[string]bool, len(tools))
	for _, t := range tools {
		if t != "" {
			allowed[t] = true
		}
	}
	return func(req Request) RuleEffect {
		if allowed[req.Tool] {
			return RuleAllow
		}
		return RuleAsk
	}
}

// DenyToolRule returns a Rule that unconditionally denies the named tools.
func DenyToolRule(tools ...string) Rule {
	denied := make(map[string]bool, len(tools))
	for _, t := range tools {
		if t != "" {
			denied[t] = true
		}
	}
	return func(req Request) RuleEffect {
		if denied[req.Tool] {
			return RuleDeny
		}
		return RuleAsk
	}
}

// ReadOnlyCommandsRule returns a Rule that auto-allows strictly safe read-only
// run_command invocations. Any shell interpreter, path-qualified binary,
// mutating subcommand, or dangerous flag falls back to RuleAsk.
func ReadOnlyCommandsRule() Rule {
	return func(req Request) RuleEffect {
		if req.Tool != "run_command" {
			return RuleAsk
		}
		argv, ok := extractCommandArgs(req.Args)
		if !ok || len(argv) == 0 {
			return RuleAsk
		}
		if isSafeReadOnlyCommand(argv) {
			return RuleAllow
		}
		return RuleAsk
	}
}

// PlanModeRules returns rules suitable for read-only exploration and planning mode:
// file-mutating tools are denied and strictly safe read-only commands are auto-allowed.
func PlanModeRules() []Rule {
	return []Rule{
		DenyToolRule("edit_file", "multi_edit", "write_file"),
		ReadOnlyCommandsRule(),
	}
}

func extractCommandArgs(args map[string]any) ([]string, bool) {
	if len(args) == 0 {
		return nil, false
	}
	raw, ok := args["argv"]
	if !ok {
		raw, ok = args["args"]
	}
	if !ok {
		return nil, false
	}
	switch xs := raw.(type) {
	case []string:
		if len(xs) == 0 {
			return nil, false
		}
		return xs, true
	case []any:
		if len(xs) == 0 {
			return nil, false
		}
		out := make([]string, 0, len(xs))
		for _, v := range xs {
			s, ok := v.(string)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	default:
		return nil, false
	}
}

func isSafeReadOnlyCommand(argv []string) bool {
	cmd := argv[0]
	if cmd == "" || strings.ContainsAny(cmd, `/\`) {
		return false
	}
	rest := argv[1:]
	switch cmd {
	case "go":
		return isSafeGoCommand(rest)
	case "git":
		return isSafeGitCommand(rest)
	case "ls", "pwd", "cat", "head", "wc", "which", "grep":
		return true
	case "rg":
		return !hasAnyFlag(rest, "pre", "pre-glob")
	case "tail":
		for _, arg := range rest {
			if arg == "-f" || arg == "-F" || arg == "--follow" || strings.HasPrefix(arg, "--follow=") {
				return false
			}
		}
		return true
	case "find":
		return isSafeFindCommand(rest)
	default:
		return false
	}
}

func isSafeGoCommand(rest []string) bool {
	if len(rest) == 0 {
		return false
	}
	sub := rest[0]
	flags := rest[1:]
	switch sub {
	case "version":
		return !hasAnyFlag(flags, "exec", "toolexec", "o", "c")
	case "test":
		return !hasAnyFlag(flags,
			"exec", "toolexec", "o", "c", "overlay",
			"cpuprofile", "memprofile", "blockprofile", "mutexprofile", "trace", "coverprofile", "outputdir",
			"test.cpuprofile", "test.memprofile", "test.blockprofile", "test.mutexprofile", "test.trace", "test.coverprofile", "test.outputdir",
		)
	case "vet":
		return !hasAnyFlag(flags, "vettool", "toolexec", "exec", "overlay")
	case "list":
		return !hasAnyFlag(flags, "toolexec", "exec", "overlay")
	default:
		return false
	}
}

func isSafeGitCommand(rest []string) bool {
	if len(rest) == 0 || strings.HasPrefix(rest[0], "-") {
		return false
	}
	sub := rest[0]
	flags := rest[1:]
	switch sub {
	case "status":
		return !hasAnyFlag(flags, "output", "ext-diff", "textconv")
	case "diff", "log", "show", "rev-parse", "ls-files":
		return !hasAnyFlag(flags, "output", "ext-diff", "textconv")
	case "branch":
		for _, arg := range flags {
			switch arg {
			case "--show-current", "-a", "--all", "-r", "--remotes", "-l", "--list", "-v", "-vv", "--verbose":
			default:
				return false
			}
		}
		return true
	default:
		return false
	}
}

func isSafeFindCommand(rest []string) bool {
	for _, arg := range rest {
		switch strings.ToLower(arg) {
		case "-exec", "-execdir", "-ok", "-okdir", "-delete", "-fls", "-fprint", "-fprint0", "-fprintf":
			return false
		}
	}
	return true
}

func hasAnyFlag(args []string, names ...string) bool {
	for _, arg := range args {
		if !strings.HasPrefix(arg, "-") || arg == "-" || arg == "--" {
			continue
		}
		trimmed := strings.TrimPrefix(strings.TrimPrefix(arg, "--"), "-")
		flagName, _, _ := strings.Cut(trimmed, "=")
		for _, n := range names {
			if flagName == n {
				return true
			}
		}
	}
	return false
}
