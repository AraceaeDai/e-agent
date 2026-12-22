package tui

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

const (
	envCmdTimeout      = 2 * time.Second
	pyvenvConfigMaxLen = 64 * 1024
)

type gitStatus struct {
	Branch     string
	Ahead      int
	Behind     int
	Modified   int
	Untracked  int
	Staged     int
	Stashed    int
	Conflicted int
	Renamed    int
	Deleted    int
	Detached   bool
	OID        string
	Tag        string
}

type gitStatusMsg struct {
	status gitStatus
}

type runtimeInfo struct {
	Name    string
	Version string
}

type runtimeInfoMsg struct {
	info *runtimeInfo
}

var (
	reAhead     = regexp.MustCompile(`\bahead (\d+)\b`)
	reBehind    = regexp.MustCompile(`\bbehind (\d+)\b`)
	reGoModVer  = regexp.MustCompile(`(?m)^go\s+(\d+\.\d+(?:\.\d+)?)`)
	reGoCmdVer  = regexp.MustCompile(`go(\d+\.\d+(?:\.\d+)?)`)
	reNodeVer   = regexp.MustCompile(`v(\d+\.\d+(?:\.\d+)?)`)
	reRustVer   = regexp.MustCompile(`rustc\s+(\d+\.\d+(?:\.\d+)?)`)
	rePythonVer = regexp.MustCompile(`Python\s+(\d+\.\d+(?:\.\d+)?)`)
	rePyvenvVer = regexp.MustCompile(`^(version|version_info)[ \t]*=[ \t]*(\d+\.\d+(?:\.\d+)?)(?:(?:a|b|rc)\d+|\.(?:alpha|beta|candidate|final)\.\d+)?$`)
	reSemver    = regexp.MustCompile(`(\d+\.\d+(?:\.\d+)?)`)
	reJavaVer   = regexp.MustCompile(`version\s+"(\d+\.\d+[\.\d]*)"`)
)

func parseGitPorcelain(raw string, readCounts bool) gitStatus {
	var st gitStatus
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.HasPrefix(line, "## ") {
			branchPart := strings.TrimSpace(line[3:])
			if strings.HasPrefix(branchPart, "HEAD (no branch)") {
				st.Detached = true
				st.Branch = ""
				continue
			}
			// Initial commit format: "## No commits yet on main"
			if strings.HasPrefix(branchPart, "No commits yet on ") {
				st.Branch = strings.TrimSpace(strings.TrimPrefix(branchPart, "No commits yet on "))
				continue
			}
			// Strip optional tracking status bracket "[ahead N, behind M]".
			namePart := branchPart
			bracketPart := ""
			if idx := strings.Index(branchPart, " ["); idx >= 0 {
				namePart = branchPart[:idx]
				bracketPart = branchPart[idx+2:]
			}
			if idx := strings.Index(namePart, "..."); idx >= 0 {
				st.Branch = strings.TrimSpace(namePart[:idx])
			} else {
				st.Branch = strings.TrimSpace(namePart)
			}
			if bracketPart != "" {
				if m := reAhead.FindStringSubmatch(bracketPart); len(m) == 2 {
					st.Ahead, _ = strconv.Atoi(m[1])
				}
				if m := reBehind.FindStringSubmatch(bracketPart); len(m) == 2 {
					st.Behind, _ = strconv.Atoi(m[1])
				}
			}
			continue
		}
		if !readCounts || len(line) < 3 {
			continue
		}
		x, y := line[0], line[1]
		switch {
		case x == 'U' || y == 'U' || (x == 'A' && y == 'A') || (x == 'D' && y == 'D'):
			st.Conflicted++
		case x == '?' && y == '?':
			st.Untracked++
		case x == 'R':
			st.Renamed++
			if y == 'M' {
				st.Modified++
			} else if y == 'D' {
				st.Deleted++
			}
		case x == 'D' || y == 'D':
			st.Deleted++
		default:
			if x != ' ' && x != '?' {
				st.Staged++
			}
			if y == 'M' || y == 'D' {
				st.Modified++
			}
		}
	}
	return st
}

func runGitCommand(ctx context.Context, root string, args ...string) (string, bool) {
	cctx, cancel := context.WithTimeout(ctx, envCmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, "git", args...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	if err != nil {
		return "", false
	}
	return string(out), true
}

func readGitStatus(ctx context.Context, root string, readCounts, readCommit bool) gitStatus {
	if strings.TrimSpace(root) == "" {
		return gitStatus{}
	}
	raw, ok := runGitCommand(ctx, root, "status", "--porcelain=v1", "--branch")
	if !ok {
		return gitStatus{}
	}
	st := parseGitPorcelain(raw, readCounts)
	if readCounts {
		if stashOut, ok := runGitCommand(ctx, root, "stash", "list", "--format=%H"); ok {
			for _, line := range strings.Split(stashOut, "\n") {
				if strings.TrimSpace(line) != "" {
					st.Stashed++
				}
			}
		}
	}
	if readCommit && st.Detached {
		if oid, ok := runGitCommand(ctx, root, "rev-parse", "--short=7", "HEAD"); ok {
			st.OID = strings.TrimSpace(oid)
		}
		if tag, ok := runGitCommand(ctx, root, "describe", "--tags", "--exact-match", "HEAD"); ok {
			st.Tag = strings.TrimSpace(tag)
		}
	}
	return st
}

type runtimeDetector struct {
	name    string
	files   []string
	cmd     string
	args    []string
	pattern *regexp.Regexp
}

var runtimeDetectors = []runtimeDetector{
	{name: "go", files: []string{"go.mod", "go/go.mod"}, cmd: "go", args: []string{"version"}, pattern: reGoCmdVer},
	{name: "bun", files: []string{"bun.lock", "bun.lockb"}, cmd: "bun", args: []string{"--version"}, pattern: reSemver},
	{name: "deno", files: []string{"deno.json", "deno.jsonc", "deno.lock"}, cmd: "deno", args: []string{"--version"}, pattern: reSemver},
	{name: "nodejs", files: []string{"package.json", ".nvmrc", ".node-version"}, cmd: "node", args: []string{"--version"}, pattern: reNodeVer},
	{name: "rust", files: []string{"Cargo.toml"}, cmd: "rustc", args: []string{"--version"}, pattern: reRustVer},
	{name: "python", files: []string{"pyproject.toml", "requirements.txt", "setup.py", "Pipfile", ".python-version"}},
	{name: "ruby", files: []string{"Gemfile", ".ruby-version"}, cmd: "ruby", args: []string{"--version"}, pattern: reSemver},
	{name: "java", files: []string{"pom.xml", "build.gradle", "build.gradle.kts", ".java-version"}, cmd: "java", args: []string{"-version"}, pattern: reJavaVer},
	{name: "swift", files: []string{"Package.swift"}, cmd: "swift", args: []string{"--version"}, pattern: reSemver},
	{name: "php", files: []string{"composer.json"}, cmd: "php", args: []string{"--version"}, pattern: reSemver},
	{name: "zig", files: []string{"build.zig"}, cmd: "zig", args: []string{"version"}, pattern: reSemver},
	{name: "dart", files: []string{"pubspec.yaml"}, cmd: "dart", args: []string{"--version"}, pattern: reSemver},
	{name: "elixir", files: []string{"mix.exs"}, cmd: "elixir", args: []string{"--version"}, pattern: reSemver},
	{name: "cpp", files: []string{"CMakeLists.txt", "Makefile"}},
	{name: "docker", files: []string{"Dockerfile", "compose.yaml", "docker-compose.yml"}},
	{name: "tf", files: []string{"main.tf", "variables.tf"}},
}

func fileExists(root, rel string) bool {
	st, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
	return err == nil && !st.IsDir()
}

func readSafeRegularFile(path string, maxBytes int64) (string, bool) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > maxBytes {
		return "", false
	}
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || int64(len(data)) > maxBytes {
		return "", false
	}
	return string(data), true
}

func readPyvenvVersion(cfgPath string) string {
	raw, ok := readSafeRegularFile(cfgPath, pyvenvConfigMaxLen)
	if !ok {
		return ""
	}
	verInfo := ""
	for _, line := range strings.Split(raw, "\n") {
		m := rePyvenvVer.FindStringSubmatch(strings.TrimSpace(line))
		if len(m) != 3 {
			continue
		}
		if m[1] == "version" {
			return m[2]
		}
		if verInfo == "" {
			verInfo = m[2]
		}
	}
	return verInfo
}

func runVersionCommand(ctx context.Context, root, bin string, args []string, re *regexp.Regexp) string {
	if bin == "" || re == nil {
		return ""
	}
	cctx, cancel := context.WithTimeout(ctx, envCmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, args...)
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil && len(out) == 0 {
		return ""
	}
	if m := re.FindStringSubmatch(string(out)); len(m) == 2 {
		return m[1]
	}
	return ""
}

func detectPythonVersion(ctx context.Context, root string, trusted bool) string {
	if !trusted {
		return ""
	}
	if v := readPyvenvVersion(filepath.Join(root, ".venv", "pyvenv.cfg")); v != "" {
		return v
	}
	if venv := strings.TrimSpace(os.Getenv("VIRTUAL_ENV")); venv != "" {
		if v := readPyvenvVersion(filepath.Join(venv, "pyvenv.cfg")); v != "" {
			return v
		}
	}
	return runVersionCommand(ctx, root, "python3", []string{"--version"}, rePythonVer)
}

func detectGoVersion(ctx context.Context, root, matchedFile string) string {
	if v := runVersionCommand(ctx, root, "go", []string{"version"}, reGoCmdVer); v != "" {
		return v
	}
	raw, ok := readSafeRegularFile(filepath.Join(root, filepath.FromSlash(matchedFile)), pyvenvConfigMaxLen)
	if !ok {
		return ""
	}
	if m := reGoModVer.FindStringSubmatch(raw); len(m) == 2 {
		return m[1]
	}
	return ""
}

func detectRuntime(ctx context.Context, root string, trusted bool) *runtimeInfo {
	if strings.TrimSpace(root) == "" {
		return nil
	}
	for _, det := range runtimeDetectors {
		matched := ""
		for _, f := range det.files {
			if fileExists(root, f) {
				matched = f
				break
			}
		}
		if matched == "" {
			continue
		}
		info := &runtimeInfo{Name: det.name}
		switch det.name {
		case "go":
			info.Version = detectGoVersion(ctx, root, matched)
		case "python":
			info.Version = detectPythonVersion(ctx, root, trusted)
		default:
			info.Version = runVersionCommand(ctx, root, det.cmd, det.args, det.pattern)
		}
		return info
	}
	return nil
}

func (m *model) refreshGitCmd() tea.Cmd {
	if !m.uiCfg.FooterSegments.GitBranch && !m.uiCfg.FooterSegments.GitStatus {
		return nil
	}
	if strings.TrimSpace(m.root) == "" {
		return nil
	}
	ctx := m.ctx
	root := m.root
	readCounts := m.uiCfg.FooterSegments.GitStatus
	readCommit := m.uiCfg.FooterSegments.GitCommit
	m.gitRefreshing = true
	m.lastGitRefresh = time.Now()
	return func() tea.Msg {
		if ctx.Err() != nil {
			return nil
		}
		return gitStatusMsg{status: readGitStatus(ctx, root, readCounts, readCommit)}
	}
}

func (m *model) maybeScheduleGitRefresh() {
	if !m.uiCfg.FooterSegments.GitBranch && !m.uiCfg.FooterSegments.GitStatus {
		return
	}
	if strings.TrimSpace(m.root) == "" {
		return
	}
	if m.gitRefreshing || time.Since(m.lastGitRefresh) < 750*time.Millisecond {
		return
	}
	ctx := m.ctx
	root := m.root
	readCounts := m.uiCfg.FooterSegments.GitStatus
	readCommit := m.uiCfg.FooterSegments.GitCommit
	m.gitRefreshing = true
	m.lastGitRefresh = time.Now()
	m.work.Add(1)
	go func() {
		defer m.work.Done()
		if ctx.Err() != nil {
			return
		}
		st := readGitStatus(ctx, root, readCounts, readCommit)
		select {
		case m.events <- gitStatusMsg{status: st}:
		case <-ctx.Done():
		}
	}()
}

func (m *model) detectRuntimeCmd() tea.Cmd {
	if !m.uiCfg.FooterSegments.Runtime || strings.TrimSpace(m.root) == "" {
		return nil
	}
	ctx := m.ctx
	root := m.root
	trusted := m.project.Enabled()
	return func() tea.Msg {
		if ctx.Err() != nil {
			return nil
		}
		return runtimeInfoMsg{info: detectRuntime(ctx, root, trusted)}
	}
}
