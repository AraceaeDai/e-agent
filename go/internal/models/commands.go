package models

import "strings"

func IsThinking(s string) bool {
	return s == "/thinking" || s == "/reasoning" || strings.HasPrefix(s, "/thinking ") || strings.HasPrefix(s, "/reasoning ")
}

func ThinkingArgs(s string) (string, bool) {
	args := strings.Fields(s)[1:]
	save := len(args) > 0 && args[len(args)-1] == "--save"
	if save {
		args = args[:len(args)-1]
	}
	return strings.ToLower(strings.Join(args, " ")), save
}

func (s *State) Summary(saved bool) string {
	level := s.Level
	if level == "" {
		level = "auto"
	}
	msg := s.Actual() + " · 推理强度 " + level
	if saved {
		msg += "（已保存为此模型默认值）"
	}
	return msg
}

func (s *State) Describe() string {
	if s.Name == "" {
		return "请先使用 /model 选择模型"
	}
	if len(s.Levels()) == 0 {
		return "当前接口不支持调整推理强度"
	}
	return s.Summary(false) + "\n可选 " + strings.Join(s.Levels(), " ") + "\n/thinking <档位> [--save]，auto --save 清除默认值"
}
