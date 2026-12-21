package wirefmt

import (
	"encoding/json"
	"unicode/utf8"
)

func Encode(x any) string { b, _ := json.Marshal(x); return string(b) }

const ClipBytes = 16000

func Clip(s string) string {
	return ClipLimit(s, ClipBytes)
}

func ClipLimit(s string, maxBytes int) string {
	if maxBytes < 0 {
		maxBytes = 0
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + " [truncated]"
}
