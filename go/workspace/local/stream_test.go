package local

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestRunStreamCapturesIncrementalAndFinalOutput(t *testing.T) {
	dir := Dir(t.TempDir())
	var streams []string
	var stdoutChunks, stderrChunks strings.Builder

	res, err := dir.RunStream(context.Background(), []string{"go", "version"}, func(stream, text string) {
		streams = append(streams, stream)
		if stream == "stdout" {
			stdoutChunks.WriteString(text)
		} else if stream == "stderr" {
			stderrChunks.WriteString(text)
		}
	})
	if err != nil {
		t.Fatalf("RunStream failed: %v", err)
	}

	var parsed struct {
		Exit   int    `json:"exit"`
		Stdout string `json:"stdout"`
		Stderr string `json:"stderr"`
	}
	if err := json.Unmarshal([]byte(res), &parsed); err != nil {
		t.Fatalf("invalid JSON result %q: %v", res, err)
	}
	if parsed.Exit != 0 {
		t.Fatalf("exit = %d, want 0", parsed.Exit)
	}
	if !strings.Contains(parsed.Stdout, "go version") {
		t.Fatalf("unexpected stdout: %q", parsed.Stdout)
	}
	if stdoutChunks.String() != parsed.Stdout {
		t.Fatalf("streamed stdout %q != buffered stdout %q", stdoutChunks.String(), parsed.Stdout)
	}
	if len(streams) == 0 {
		t.Fatal("expected at least one streamed chunk")
	}
}

func TestRunStreamEmptyCommandAndNonZeroExit(t *testing.T) {
	dir := Dir(t.TempDir())
	if _, err := dir.RunStream(context.Background(), nil, nil); err == nil {
		t.Fatal("expected error for empty command")
	}

	var stderrSeen strings.Builder
	res, err := dir.RunStream(context.Background(), []string{"go", "tool", "nonexistent-subcommand-xyz"}, func(stream, text string) {
		if stream == "stderr" {
			stderrSeen.WriteString(text)
		}
	})
	if err != nil {
		t.Fatalf("non-zero exit should return JSON result, got err: %v", err)
	}
	var parsed struct {
		Exit   int    `json:"exit"`
		Stderr string `json:"stderr"`
	}
	if err := json.Unmarshal([]byte(res), &parsed); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if parsed.Exit == 0 {
		t.Fatalf("expected non-zero exit code, got %d", parsed.Exit)
	}
	if stderrSeen.Len() == 0 || parsed.Stderr == "" {
		t.Fatalf("expected stderr output; streamed=%q buffered=%q", stderrSeen.String(), parsed.Stderr)
	}
}
