package event

import (
	"slices"
	"strings"
)

// RedactedPlaceholder replaces matched secret values in event payloads.
const RedactedPlaceholder = "[redacted]"

// Redact returns a copy of e with all non-empty secrets replaced by
// "[redacted]" across text, error, tool, arguments, metadata, and model delta fields.
// If e.Version is 0, it is normalized to SchemaVersion.
func Redact(e Event, secrets ...string) Event {
	if e.Version == 0 {
		e.Version = SchemaVersion
	}
	if len(e.Metadata) > 0 {
		cloned := make(map[string]string, len(e.Metadata))
		for k, v := range e.Metadata {
			cloned[k] = v
		}
		e.Metadata = cloned
	}
	replacer := newSecretReplacer(secrets)
	if replacer == nil {
		return e
	}
	e.Text = replacer.Replace(e.Text)
	e.Error = replacer.Replace(e.Error)
	e.Tool = replacer.Replace(e.Tool)
	e.Arguments = replacer.Replace(e.Arguments)
	e.CallID = replacer.Replace(e.CallID)
	e.ParentCallID = replacer.Replace(e.ParentCallID)
	e.InputKind = replacer.Replace(e.InputKind)
	e.Usage.Model = replacer.Replace(e.Usage.Model)
	e.Delta.Text = replacer.Replace(e.Delta.Text)
	e.Delta.Reasoning = replacer.Replace(e.Delta.Reasoning)
	e.Delta.Arguments = replacer.Replace(e.Delta.Arguments)
	e.Delta.Tool = replacer.Replace(e.Delta.Tool)
	e.Delta.CallID = replacer.Replace(e.Delta.CallID)
	for k, v := range e.Metadata {
		e.Metadata[k] = replacer.Replace(v)
	}
	return e
}

func newSecretReplacer(secrets []string) *strings.Replacer {
	unique := make([]string, 0, len(secrets))
	seen := make(map[string]struct{}, len(secrets))
	for _, s := range secrets {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		unique = append(unique, s)
	}
	if len(unique) == 0 {
		return nil
	}
	// Replace longer secrets first to avoid leaving fragments when one secret
	// contains another as a substring.
	slices.SortFunc(unique, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	pairs := make([]string, 0, len(unique)*2)
	for _, s := range unique {
		pairs = append(pairs, s, RedactedPlaceholder)
	}
	return strings.NewReplacer(pairs...)
}
