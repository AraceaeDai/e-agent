package history

import (
	"unicode/utf8"

	"github.com/AraceaeDai/e-agent/go/internal/wirefmt"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

// Estimate includes the request envelope, system instructions and tool schemas.
// Request.MarshalJSON omits provider-specific parts, so account for them separately.
func Estimate(r model.Request) int {
	cost := weight(wirefmt.Encode(r))
	for _, m := range r.Messages {
		for _, p := range m.Parts {
			if p.Type == "image" || p.Type == "image_url" {
				// Image tokenization depends on the provider and resolution.
				cost += 8 * 1024
			} else {
				cost += weight(wirefmt.Encode(p))
			}
		}
	}
	return (cost + 7) / 8
}

func weight(s string) int {
	return len(s) + 2*utf8.RuneCountInString(s)
}
