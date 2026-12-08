package wirefmt

import "encoding/json"

func Encode(x any) string { b, _ := json.Marshal(x); return string(b) }

func Clip(s string) string {
	if len(s) > 16000 {
		return s[:16000] + " [truncated]"
	}
	return s
}
