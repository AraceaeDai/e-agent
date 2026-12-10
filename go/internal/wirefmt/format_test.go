package wirefmt

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestClipUTF8Boundaries(t *testing.T) {
	// Each Chinese character is 3 bytes; 6000 chars = 18000 bytes.
	// 16000 % 3 == 1, so naive s[:16000] would cut in the middle of a UTF-8 rune.
	s := strings.Repeat("中", 6000)
	got := Clip(s)
	if !utf8.ValidString(got) {
		t.Fatalf("Clip produced invalid UTF-8")
	}
	if !strings.HasSuffix(got, " [truncated]") {
		t.Fatalf("expected truncated suffix, got tail %q", got[len(got)-20:])
	}
	prefix := strings.TrimSuffix(got, " [truncated]")
	if len(prefix) > 16000 || len(prefix) != 15999 {
		t.Fatalf("unexpected prefix length: got %d, want 15999", len(prefix))
	}
}

func TestClipLimit(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		limit    int
		expected string
	}{
		{name: "shorter than limit", input: "hello", limit: 10, expected: "hello"},
		{name: "exact fit", input: "你好", limit: 6, expected: "你好"},
		{name: "cut mid 3-byte rune", input: "你好世界", limit: 5, expected: "你 [truncated]"},
		{name: "cut mid 4-byte emoji", input: "😀😁😂", limit: 6, expected: "😀 [truncated]"},
		{name: "smaller than first rune", input: "中文", limit: 2, expected: " [truncated]"},
		{name: "zero limit non-empty", input: "abc", limit: 0, expected: " [truncated]"},
		{name: "zero limit empty", input: "", limit: 0, expected: ""},
		{name: "negative limit", input: "abc", limit: -5, expected: " [truncated]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ClipLimit(tc.input, tc.limit)
			if !utf8.ValidString(got) {
				t.Fatalf("invalid UTF-8: %q", got)
			}
			if got != tc.expected {
				t.Fatalf("ClipLimit(%q, %d) = %q, want %q", tc.input, tc.limit, got, tc.expected)
			}
		})
	}
}
