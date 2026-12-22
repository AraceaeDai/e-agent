package stream

import (
	"errors"
	"strings"
)

// Hold only the suffix that could become a credential in the next fragment.
type Field struct {
	value   strings.Builder
	pending string
}

func (f *Field) Append(part, key string, final, redact bool) (string, error) {
	s := f.pending + part
	if strings.Contains(s, key) {
		if !redact {
			return "", errors.New("credential in model tool call")
		}
		s = strings.ReplaceAll(s, key, "[redacted]")
	}
	f.pending = ""
	if !final {
		for n := min(len(key)-1, len(s)); n > 0; n-- {
			if strings.HasSuffix(s, key[:n]) {
				f.pending = s[len(s)-n:]
				s = s[:len(s)-n]
				break
			}
		}
	}
	f.value.WriteString(s)
	return s, nil
}

func (f *Field) String() string { return f.value.String() }
