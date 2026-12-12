package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/AraceaeDai/e-agent/go/internal/fileio"
)

type ServerConfig struct {
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	Cwd     string            `json:"cwd,omitempty"`
}

func ParseConfig(raw string) (map[string]ServerConfig, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &top); err != nil || top == nil {
		return nil, errors.New("EAGENT_MCP expects JSON server to argv map or mcpServers object")
	}
	if _, ok := top["mcpServers"]; ok {
		var std struct {
			MCPServers map[string]*ServerConfig `json:"mcpServers"`
		}
		dec := json.NewDecoder(strings.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&std); err != nil {
			return nil, fmt.Errorf("invalid mcpServers config: %w", err)
		}
		if std.MCPServers == nil {
			return nil, errors.New("invalid mcpServers config: mcpServers must be an object")
		}
		out := make(map[string]ServerConfig, len(std.MCPServers))
		for name, srv := range std.MCPServers {
			if strings.TrimSpace(name) == "" {
				return nil, errors.New("invalid MCP server name")
			}
			if srv == nil || strings.TrimSpace(srv.Command) == "" {
				return nil, fmt.Errorf("missing server command for %q", name)
			}
			out[name] = *srv
		}
		return out, nil
	}

	var legacy map[string][]string
	if err := json.Unmarshal([]byte(raw), &legacy); err != nil || legacy == nil {
		return nil, errors.New("EAGENT_MCP expects JSON server to argv map or mcpServers object")
	}
	out := make(map[string]ServerConfig, len(legacy))
	for name, argv := range legacy {
		if strings.TrimSpace(name) == "" {
			return nil, errors.New("invalid MCP server name")
		}
		if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
			return nil, errors.New("missing server command")
		}
		var args []string
		if len(argv) > 1 {
			args = append([]string(nil), argv[1:]...)
		}
		out[name] = ServerConfig{
			Command: argv[0],
			Args:    args,
		}
	}
	return out, nil
}

func resolveServerCwd(root, cwd string) (string, error) {
	if cwd == "" {
		return "", nil
	}
	if strings.TrimSpace(cwd) == "" {
		return "", errors.New("invalid server cwd")
	}
	if root != "" {
		r, err := os.OpenRoot(root)
		if err != nil {
			return "", err
		}
		defer r.Close()

		var clean string
		if !filepath.IsAbs(cwd) && filepath.Clean(cwd) == "." {
			clean = "."
		} else {
			trimmed := strings.TrimRight(cwd, `/\`)
			if trimmed == "" || filepath.IsAbs(cwd) {
				return "", errors.New("path escapes workspace root")
			}
			clean, err = fileio.CleanLocal(trimmed)
			if err != nil {
				return "", err
			}
		}
		info, err := r.Stat(clean)
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", fmt.Errorf("server cwd %q is not a directory", cwd)
		}
		return filepath.Join(root, clean), nil
	}

	clean := filepath.Clean(cwd)
	if !filepath.IsAbs(cwd) && clean != "." && !filepath.IsLocal(clean) {
		return "", errors.New("path escapes workspace root")
	}
	info, err := os.Stat(clean)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("server cwd %q is not a directory", cwd)
	}
	return clean, nil
}
