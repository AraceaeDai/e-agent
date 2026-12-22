// Package models keeps CLI startup, line mode and the TUI on the same provider.
package models

import (
	"fmt"
	"os"
	"strings"

	"github.com/AraceaeDai/e-agent/go/providers/codex"
	"github.com/AraceaeDai/e-agent/go/providers/native"
	"github.com/AraceaeDai/e-agent/go/providers/openai"
	"github.com/AraceaeDai/e-agent/go/sdk"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func provider(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "openai", "responses", "anthropic", "gemini", "chatgpt":
		return strings.ToLower(strings.TrimSpace(s))
	case "codex", "openai-codex":
		return "chatgpt"
	}
	return ""
}

func Qualified(name string) bool {
	prefix, _, ok := strings.Cut(name, "/")
	return ok && provider(prefix) != ""
}

func env(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

// Resolve keeps unknown prefixes (vendor/model) as model IDs on the current provider.
func Resolve(flag, current, name string) (string, error) {
	p := provider(flag)
	if flag != "" && p == "" {
		return "", fmt.Errorf("unknown provider %q", flag)
	}
	prefix, rest, qualified := strings.Cut(name, "/")
	if qualified && provider(prefix) != "" {
		if p != "" && p != provider(prefix) {
			return "", fmt.Errorf("conflicting provider and model prefix")
		}
		p, name = provider(prefix), rest
	}
	if p == "" {
		if prev, _, ok := strings.Cut(current, "/"); ok {
			p = provider(prev)
		}
		if p == "" && current != "" {
			p = "openai"
		}
		if p == "" {
			selected := env("EAGENT_PROVIDER", "openai")
			p = provider(selected)
			if p == "" {
				return "", fmt.Errorf("unknown provider %q", selected)
			}
		}
	}
	if name == "" {
		switch p {
		case "chatgpt":
			name = env("CHATGPT_MODEL", "auto")
		case "responses":
			name = env("OPENAI_RESPONSES_MODEL", "gpt-5.4")
		case "anthropic":
			name = env("ANTHROPIC_MODEL", "claude-sonnet-5-6")
		case "gemini":
			name = env("GEMINI_MODEL", "gemini-3.5-flash")
		default:
			name = env("OPENAI_MODEL", "")
		}
	}
	if p != "openai" || Qualified(name) {
		name = p + "/" + name
	}
	return name, nil
}

func split(name string) (string, string) {
	if Qualified(name) {
		p, id, _ := strings.Cut(name, "/")
		return provider(p), id
	}
	return "openai", name
}

// Keep discovery and inference on exactly the same endpoint and credentials.
func apiClient(p string) native.Client {
	c := native.Client{Provider: p}
	switch p {
	case "openai":
		cfg := openai.ConfigFromEnv()
		c.BaseURL, c.Key = cfg.BaseURL, cfg.APIKey
	case "responses":
		// Never send a dedicated Responses key to a legacy compatibility proxy.
		base := "https://api.openai.com/v1"
		c.Key = env("OPENAI_RESPONSES_API_KEY", "")
		if c.Key == "" {
			c.Key = os.Getenv("OPENAI_API_KEY")
			base = env("OPENAI_BASE_URL", base)
		}
		c.BaseURL = env("OPENAI_RESPONSES_BASE_URL", base)
	case "anthropic":
		c.BaseURL = env("ANTHROPIC_BASE_URL", "https://api.anthropic.com/v1")
		c.Key = env("ANTHROPIC_API_KEY", "")
	case "gemini":
		c.BaseURL = env("GEMINI_BASE_URL", "https://generativelanguage.googleapis.com/v1beta")
		c.Key = env("GEMINI_API_KEY", os.Getenv("GOOGLE_API_KEY"))
	}
	return c
}

func (s *State) bind(a *sdk.Agent) {
	p, name := split(s.Name)
	reasoning := s.Level
	var online model.Model
	var streaming model.Stream
	switch p {
	case "openai":
		cfg := openai.ConfigFromEnv()
		cfg.Model, cfg.Reasoning = name, reasoning
		client := openai.NewClient(cfg)
		online, streaming = client.Online, client.Stream
	case "chatgpt":
		client := codex.Client{Model: name, Reasoning: reasoning}
		online, streaming = client.Online, client.Stream
	default:
		c := apiClient(p)
		c.Model, c.Reasoning = name, reasoning
		online, streaming = c.Online, c.Stream
	}
	a.Model, streaming = s.prices.wrap(p+"/"+name, online, streaming)
	a.Stream = nil
	if s.Stream {
		a.Stream = streaming
	}
	if os.Getenv("EAGENT_WINDOW") == "" {
		a.Window = model.DefaultWindow(s.Actual())
	}
}
