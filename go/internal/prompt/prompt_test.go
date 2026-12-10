package prompt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/extensions/skill"
	"github.com/AraceaeDai/e-agent/go/internal/fileio"
	"github.com/AraceaeDai/e-agent/go/sdk/session"
)

func TestBuildDeduplicatesAgentsMD(t *testing.T) {
	root := t.TempDir()
	s := &session.Session{}
	var warnings []string
	warn := func(msg string) { warnings = append(warnings, msg) }

	v1 := "Rule version 1"
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte(v1), 0600); err != nil {
		t.Fatal(err)
	}
	entry1 := "AGENTS.md " + fileio.Hash(v1)

	msg1 := Build(s, root, warn)
	msg2 := Build(s, root, warn)
	if !strings.Contains(msg1.Text, v1) || !strings.Contains(msg2.Text, v1) {
		t.Fatalf("expected AGENTS.md content in system prompt")
	}
	if len(s.Sources) != 1 || s.Sources[0] != entry1 {
		t.Fatalf("expected deduplicated Sources=[%q], got %v", entry1, s.Sources)
	}

	v2 := "Rule version 2"
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte(v2), 0600); err != nil {
		t.Fatal(err)
	}
	entry2 := "AGENTS.md " + fileio.Hash(v2)

	msg3 := Build(s, root, warn)
	if !strings.Contains(msg3.Text, v2) {
		t.Fatalf("expected updated AGENTS.md content in system prompt")
	}
	if len(s.Sources) != 2 || s.Sources[0] != entry1 || s.Sources[1] != entry2 {
		t.Fatalf("expected ordered Sources=[%q, %q], got %v", entry1, entry2, s.Sources)
	}

	// Repeating v2 or reverting to v1 must not append duplicates.
	Build(s, root, warn)
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte(v1), 0600); err != nil {
		t.Fatal(err)
	}
	Build(s, root, warn)
	if len(s.Sources) != 2 || s.Sources[0] != entry1 || s.Sources[1] != entry2 {
		t.Fatalf("expected Sources unchanged after duplicates, got %v", s.Sources)
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
}

func TestBuildMissingAndUnreadableAgentsMD(t *testing.T) {
	t.Run("missing_ignored", func(t *testing.T) {
		root := t.TempDir()
		s := &session.Session{}
		var warnings []string
		msg := Build(s, root, func(w string) { warnings = append(warnings, w) })
		if msg.Role != "system" || strings.Contains(msg.Text, "Project AGENTS.md:") {
			t.Fatalf("unexpected prompt: %+v", msg)
		}
		if len(s.Sources) != 0 || len(warnings) != 0 {
			t.Fatalf("expected no sources or warnings, got sources=%v warnings=%v", s.Sources, warnings)
		}
	})

	t.Run("unreadable_warns", func(t *testing.T) {
		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, "AGENTS.md"), 0700); err != nil {
			t.Fatal(err)
		}
		s := &session.Session{}
		var warnings []string
		Build(s, root, func(w string) { warnings = append(warnings, w) })
		if len(warnings) == 0 {
			t.Fatal("expected warning when AGENTS.md cannot be read as file")
		}
		// Nil warn callback must not panic.
		Build(s, root, nil)
	})
}

func TestBuildSkillsAndPending(t *testing.T) {
	root := t.TempDir()
	skillDir := filepath.Join(root, ".agents", "skills", "audit")
	if err := os.MkdirAll(skillDir, 0700); err != nil {
		t.Fatal(err)
	}
	content := "---\nname: audit\ndescription: check invariants\n---\nCheck every invariant carefully."
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}

	s := &session.Session{}
	msg := Build(s, root, func(string) {})
	if !strings.Contains(msg.Text, "audit check invariants") {
		t.Fatalf("expected skill catalog entry in prompt: %q", msg.Text)
	}
	if strings.Contains(msg.Text, "Selected skill:") {
		t.Fatalf("did not expect selected skill before Pending is set")
	}

	s.Pending = &skill.Skill{Name: "audit", Description: "check invariants", Body: "Check every invariant carefully."}
	msg2 := Build(s, root, func(string) {})
	if !strings.Contains(msg2.Text, "Selected skill:\nCheck every invariant carefully.") {
		t.Fatalf("expected selected skill body in prompt: %q", msg2.Text)
	}
	if s.Pending != nil {
		t.Fatal("expected Pending to be cleared after Build")
	}
	if len(s.Used) != 1 || s.Used[0].Name != "audit" {
		t.Fatalf("expected Used to record selected skill, got %+v", s.Used)
	}

	msg3 := Build(s, root, func(string) {})
	if strings.Contains(msg3.Text, "Selected skill:") {
		t.Fatalf("selected skill should only be injected once")
	}
}
