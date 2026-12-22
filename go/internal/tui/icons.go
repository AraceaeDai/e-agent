package tui

import (
	"os"
	"strings"
)

type iconGlyphs struct {
	cwd        string
	host       string
	session    string
	git        string
	working    string
	done       string
	context    string
	model      string
	thinking   string
	input      string
	output     string
	cacheHit   string
	speed      string
	latency    string
	stall      string
	ahead      string
	behind     string
	diverged   string
	conflicted string
	stashed    string
	modified   string
	staged     string
	untracked  string
	renamed    string
	deleted    string
	toolCall   string
	toolResult string
	toolBranch string
}

var unicodeGlyphs = iconGlyphs{
	cwd:        "📁",
	host:       "⌂",
	session:    "🔖",
	git:        "🌿",
	working:    "◷",
	done:       "✓",
	context:    "≡",
	model:      "💻",
	thinking:   "💡",
	input:      "↑",
	output:     "↓",
	cacheHit:   "💾",
	speed:      "⚡",
	latency:    "⌛",
	stall:      "⚠",
	ahead:      "↑",
	behind:     "↓",
	diverged:   "↕",
	conflicted: "=",
	stashed:    "$",
	modified:   "!",
	staged:     "+",
	untracked:  "?",
	renamed:    "→",
	deleted:    "✗",
	toolCall:   "●",
	toolResult: "└",
	toolBranch: "├",
}

var nerdGlyphs = iconGlyphs{
	cwd:        "",
	host:       "",
	session:    "",
	git:        "",
	working:    "",
	done:       "",
	context:    "",
	model:      "",
	thinking:   "",
	input:      "",
	output:     "",
	cacheHit:   "",
	speed:      "󰓅",
	latency:    "",
	stall:      "",
	ahead:      "↑",
	behind:     "↓",
	diverged:   "⇕",
	conflicted: "=",
	stashed:    "$",
	modified:   "!",
	staged:     "+",
	untracked:  "?",
	renamed:    "»",
	deleted:    "✘",
	toolCall:   "●",
	toolResult: "└",
	toolBranch: "├",
}

var asciiGlyphs = iconGlyphs{
	cwd:        "@",
	host:       "h",
	session:    "s",
	git:        "*",
	working:    "o",
	done:       "+",
	context:    "#",
	model:      "M",
	thinking:   "~",
	input:      "^",
	output:     "v",
	cacheHit:   "c",
	speed:      ">",
	latency:    "~",
	stall:      "!",
	ahead:      "^",
	behind:     "v",
	diverged:   "^v",
	conflicted: "=",
	stashed:    "S",
	modified:   "!",
	staged:     "A",
	untracked:  "?",
	renamed:    "r",
	deleted:    "x",
	toolCall:   "*",
	toolResult: "`-",
	toolBranch: "|-",
}

func isSSHSession() bool {
	return os.Getenv("SSH_TTY") != "" || os.Getenv("SSH_CONNECTION") != ""
}

func detectUTF8Locale() bool {
	if os.Getenv("TERM") == "dumb" {
		return false
	}
	for _, key := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if v := os.Getenv(key); v != "" {
			lv := strings.ToLower(v)
			return strings.Contains(lv, "utf-8") || strings.Contains(lv, "utf8")
		}
	}
	return true
}

func resolveIconMode(mode IconMode) IconMode {
	switch mode {
	case IconModeNerd:
		return IconModeNerd
	case IconModeASCII:
		return IconModeASCII
	case IconModeUnicode:
		return IconModeUnicode
	case IconModeAuto:
		if !detectUTF8Locale() {
			return IconModeASCII
		}
		if isSSHSession() {
			return IconModeUnicode
		}
		return IconModeNerd
	default:
		return IconModeUnicode
	}
}

func resolveGlyphs(mode IconMode) iconGlyphs {
	switch resolveIconMode(mode) {
	case IconModeNerd:
		return nerdGlyphs
	case IconModeASCII:
		return asciiGlyphs
	default:
		return unicodeGlyphs
	}
}

var runtimeNerdSymbols = map[string]string{
	"nodejs": "\uE718",
	"rust":   "\uE7A8",
	"go":     "\uE626",
	"python": "\uE73C",
	"ruby":   "\uE739",
	"java":   "\uE256",
	"cpp":    "\uE61D",
	"c":      "\uE61E",
	"swift":  "\uE755",
	"kotlin": "\uE634",
	"deno":   "\uE7FB",
	"bun":    "\uE76F",
	"php":    "\uE73D",
	"zig":    "\uE6A9",
	"dart":   "\uE7C0",
	"elixir": "\uE62B",
	"docker": "\uF308",
	"tf":     "\uE1A5",
}

var runtimeShortSymbols = map[string]string{
	"nodejs": "node",
	"rust":   "rs",
	"go":     "go",
	"python": "py",
	"ruby":   "rb",
	"java":   "java",
	"cpp":    "c++",
	"c":      "c",
	"swift":  "swift",
	"kotlin": "kt",
	"deno":   "deno",
	"bun":    "bun",
	"php":    "php",
	"zig":    "zig",
	"dart":   "dart",
	"elixir": "ex",
	"docker": "docker",
	"tf":     "tf",
}

func runtimeSymbol(name string, mode IconMode) string {
	if resolveIconMode(mode) == IconModeNerd {
		if g, ok := runtimeNerdSymbols[name]; ok {
			return g
		}
		return "\uF120"
	}
	if s, ok := runtimeShortSymbols[name]; ok {
		return s
	}
	return name
}

func hasPUAGlyph(s string) bool {
	for _, r := range s {
		if (r >= 0xE000 && r <= 0xF8FF) || (r >= 0xF0000 && r <= 0xFFFFD) || (r >= 0x100000 && r <= 0x10FFFD) {
			return true
		}
	}
	return false
}

func spaceNerdIcon(glyph string, enabled bool) string {
	if enabled && hasPUAGlyph(glyph) {
		return glyph + " "
	}
	return glyph
}
