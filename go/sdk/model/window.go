package model

import "strings"

const defaultContextWindow = 32768

// DefaultWindow returns a default context window size (in tokens) for a model name.
// Unknown or empty model names fall back to 32768.
func DefaultWindow(modelName string) int {
	name := strings.ToLower(strings.TrimSpace(modelName))
	if idx := strings.LastIndexByte(name, '/'); idx >= 0 {
		name = strings.TrimSpace(name[idx+1:])
	}
	if name == "" {
		return defaultContextWindow
	}
	for _, prefix := range []string{"gpt-5", "gpt-4.1", "gemini-"} {
		if strings.HasPrefix(name, prefix) {
			return 256000
		}
	}
	if strings.HasPrefix(name, "claude-") {
		return 200000
	}
	for _, prefix := range []string{
		"gpt-4o",
		"gpt-4-turbo",
		"o1",
		"o3",
		"o4",
		"deepseek-",
		"qwen",
		"kimi",
		"glm-4",
	} {
		if strings.HasPrefix(name, prefix) {
			return 128000
		}
	}
	return defaultContextWindow
}
