package event

import (
	"strings"
	"testing"
	"time"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func TestSchemaVersion(t *testing.T) {
	if SchemaVersion != 1 {
		t.Fatalf("SchemaVersion = %d, want 1", SchemaVersion)
	}
}

func TestRedactNormalizesVersionAndNoOp(t *testing.T) {
	now := time.Now().UTC()
	orig := Event{
		Kind:      ModelDelta,
		Timestamp: now,
		Text:      "plain output",
		Error:     "plain error",
		Tool:      "read_file",
		Delta: model.Delta{
			Text:      "delta chunk",
			Tool:      "read_file",
			Arguments: `{"path":"README.md"}`,
		},
	}

	got := Redact(orig)
	if got.Version != SchemaVersion {
		t.Fatalf("got.Version = %d, want %d", got.Version, SchemaVersion)
	}
	if orig.Version != 0 {
		t.Fatalf("orig.Version mutated to %d, want 0", orig.Version)
	}
	if got.Text != orig.Text || got.Error != orig.Error || got.Delta != orig.Delta {
		t.Fatalf("no-op Redact modified payload: got %+v, want %+v", got, orig)
	}

	// Preserve explicit non-zero version and ignore empty secrets.
	orig.Version = 2
	got = Redact(orig, "", "")
	if got.Version != 2 {
		t.Fatalf("got.Version = %d, want 2", got.Version)
	}
	if got.Text != orig.Text {
		t.Fatalf("empty secrets modified text: %q", got.Text)
	}
}

func TestRedactMultipleSecretsAcrossFieldsWithoutMutation(t *testing.T) {
	secretA := "sk-live-secret-token-12345"
	secretB := "ghp_superSecretToken"
	shortSecret := "secret-token"

	orig := Event{
		Kind:      ToolResult,
		Text:      "token=" + secretA + " and gh=" + secretB,
		Error:     "auth failed for " + secretA,
		Tool:      "tool-" + shortSecret,
		Arguments: `{"token":"` + secretA + `","gh":"` + secretB + `"}`,
		CallID:    "call-" + secretB,
		Delta: model.Delta{
			Text:      "stream " + secretB,
			Tool:      "delta-" + shortSecret,
			Arguments: `{"api_key":"` + secretA + `","gh":"` + secretB + `"}`,
			CallID:    "dcall-" + shortSecret,
		},
	}

	got := Redact(orig, "", shortSecret, secretA, secretB, secretA)

	if got.Version != SchemaVersion {
		t.Fatalf("got.Version = %d, want %d", got.Version, SchemaVersion)
	}

	for name, val := range map[string]string{
		"Text":            got.Text,
		"Error":           got.Error,
		"Tool":            got.Tool,
		"Arguments":       got.Arguments,
		"CallID":          got.CallID,
		"Delta.Text":      got.Delta.Text,
		"Delta.Tool":      got.Delta.Tool,
		"Delta.Arguments": got.Delta.Arguments,
		"Delta.CallID":    got.Delta.CallID,
	} {
		for _, sec := range []string{secretA, secretB, shortSecret} {
			if strings.Contains(val, sec) {
				t.Errorf("%s leaked secret %q: %q", name, sec, val)
			}
		}
		if !strings.Contains(val, RedactedPlaceholder) {
			t.Errorf("%s missing placeholder %q: %q", name, RedactedPlaceholder, val)
		}
	}

	// Longest secret must be redacted as a single unit (no leftover prefix like "sk-live-[redacted]-12345").
	if want := "auth failed for [redacted]"; got.Error != want {
		t.Errorf("got.Error = %q, want %q", got.Error, want)
	}
	if want := "token=[redacted] and gh=[redacted]"; got.Text != want {
		t.Errorf("got.Text = %q, want %q", got.Text, want)
	}

	// Original struct must remain untouched.
	if !strings.Contains(orig.Text, secretA) || !strings.Contains(orig.Error, secretA) || !strings.Contains(orig.Arguments, secretA) || !strings.Contains(orig.Delta.Arguments, secretB) {
		t.Fatalf("original Event was mutated: %+v", orig)
	}
	if orig.Version != 0 {
		t.Fatalf("original Version was mutated: %d", orig.Version)
	}
}
