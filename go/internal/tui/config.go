package tui

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

type IconMode string

const (
	IconModeUnicode IconMode = "unicode"
	IconModeAuto    IconMode = "auto"
	IconModeNerd    IconMode = "nerd"
	IconModeASCII   IconMode = "ascii"
)

type CursorStyle string

const (
	CursorStyleBar       CursorStyle = "bar"
	CursorStyleBlock     CursorStyle = "block"
	CursorStyleUnderline CursorStyle = "underline"
)

type ToolViewStyle string

const (
	ToolViewCompact ToolViewStyle = "compact"
	ToolViewClassic ToolViewStyle = "classic"
)

type CwdFormat string

const (
	CwdFormatRelative CwdFormat = "relative"
	CwdFormatBasename CwdFormat = "basename"
	CwdFormatFull     CwdFormat = "full"
)

type FooterSegmentsConfig struct {
	Cwd             bool `json:"cwd"`
	Hostname        bool `json:"hostname"`
	SessionID       bool `json:"session_id"`
	GitBranch       bool `json:"git_branch"`
	GitStatus       bool `json:"git_status"`
	GitCommit       bool `json:"git_commit"`
	Runtime         bool `json:"runtime"`
	LiveTPS         bool `json:"live_tps"`
	Context         bool `json:"context"`
	ContextBar      bool `json:"context_bar"`
	Tokens          bool `json:"tokens"`
	NerdIconSpacing bool `json:"nerd_icon_spacing"`
}

type TelemetryConfig struct {
	Enabled  bool `json:"enabled"`
	TPS      bool `json:"tps"`
	TTFT     bool `json:"ttft"`
	Duration bool `json:"duration"`
	Tokens   bool `json:"tokens"`
	Stalls   bool `json:"stalls"`
}

type UIConfig struct {
	Header            bool                 `json:"header"`
	InlineFooter      bool                 `json:"inline_footer"`
	ThinkingPeekLines int                  `json:"thinking_peek_lines"`
	ToolView          ToolViewStyle        `json:"tool_view"`
	IconMode          IconMode             `json:"icon_mode"`
	CursorStyle       CursorStyle          `json:"cursor_style"`
	FooterCwdFormat   CwdFormat            `json:"footer_cwd_format"`
	FooterSegments    FooterSegmentsConfig `json:"footer_segments"`
	Telemetry         TelemetryConfig      `json:"telemetry"`
}

func defaultUIConfig() UIConfig {
	return UIConfig{
		Header:            true,
		InlineFooter:      false,
		ThinkingPeekLines: 1,
		ToolView:          ToolViewCompact,
		IconMode:          IconModeUnicode,
		CursorStyle:       CursorStyleBar,
		FooterCwdFormat:   CwdFormatRelative,
		FooterSegments: FooterSegmentsConfig{
			Cwd:             true,
			Hostname:        false,
			SessionID:       false,
			GitBranch:       true,
			GitStatus:       true,
			GitCommit:       true,
			Runtime:         true,
			LiveTPS:         true,
			Context:         true,
			ContextBar:      true,
			Tokens:          true,
			NerdIconSpacing: false,
		},
		Telemetry: TelemetryConfig{
			Enabled:  true,
			TPS:      true,
			TTFT:     true,
			Duration: true,
			Tokens:   true,
			Stalls:   true,
		},
	}
}

func normalizeUIConfig(cfg UIConfig) UIConfig {
	switch cfg.ThinkingPeekLines {
	case 0, 1, 2:
	default:
		cfg.ThinkingPeekLines = 1
	}
	switch cfg.ToolView {
	case ToolViewCompact, ToolViewClassic:
	default:
		cfg.ToolView = ToolViewCompact
	}
	switch cfg.IconMode {
	case IconModeUnicode, IconModeAuto, IconModeNerd, IconModeASCII:
	default:
		cfg.IconMode = IconModeUnicode
	}
	switch cfg.CursorStyle {
	case CursorStyleBar, CursorStyleBlock, CursorStyleUnderline:
	default:
		cfg.CursorStyle = CursorStyleBar
	}
	switch cfg.FooterCwdFormat {
	case CwdFormatRelative, CwdFormatBasename, CwdFormatFull:
	default:
		cfg.FooterCwdFormat = CwdFormatRelative
	}
	return cfg
}

func uiConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "eagent", "open-tui.json"), nil
}

// loadUIConfig reads open-tui.json without creating files when absent.
func loadUIConfig() (UIConfig, string) {
	def := defaultUIConfig()
	path, err := uiConfigPath()
	if err != nil {
		return def, ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return def, ""
		}
		return def, "界面配置读取失败，已使用默认设置: " + err.Error()
	}
	cfg := def
	if err := json.Unmarshal(data, &cfg); err != nil {
		return def, "界面配置解析失败，已使用默认设置: " + strings.TrimSpace(err.Error())
	}
	return normalizeUIConfig(cfg), ""
}

// saveUIConfig persists cfg atomically via a temp file and rename.
func saveUIConfig(cfg UIConfig) error {
	cfg = normalizeUIConfig(cfg)
	path, err := uiConfigPath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, "open-tui-*.json.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
