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
		if msg.Role != "system" || !strings.Contains(msg.Text, "You are e-agent") || strings.Contains(msg.Text, "Project AGENTS.md:") {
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

func TestBuildAgentsLocalMD(t *testing.T) {
	t.Run("ordering_and_deduplication", func(t *testing.T) {
		root := t.TempDir()
		projRule := "Shared project convention."
		localRule1 := "My personal local preference v1."
		if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte(projRule), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "AGENTS.local.md"), []byte(localRule1), 0600); err != nil {
			t.Fatal(err)
		}

		s := &session.Session{}
		var warnings []string
		warn := func(w string) { warnings = append(warnings, w) }

		msg := Build(s, root, warn)
		Build(s, root, warn)
		if len(warnings) != 0 {
			t.Fatalf("unexpected warnings: %v", warnings)
		}

		idxProj := strings.Index(msg.Text, "Project AGENTS.md:\n"+projRule)
		idxLocal := strings.Index(msg.Text, "Project AGENTS.local.md:\n"+localRule1)
		idxSkills := strings.Index(msg.Text, "Available skills:")
		if idxProj < 0 || idxLocal < 0 || idxSkills < 0 || !(idxProj < idxLocal && idxLocal < idxSkills) {
			t.Fatalf("unexpected section order in prompt:\n%s", msg.Text)
		}

		wantProj := "AGENTS.md " + fileio.Hash(projRule)
		wantLocal1 := "AGENTS.local.md " + fileio.Hash(localRule1)
		if len(s.Sources) != 2 || s.Sources[0] != wantProj || s.Sources[1] != wantLocal1 {
			t.Fatalf("unexpected Sources: %v", s.Sources)
		}

		localRule2 := "My personal local preference v2."
		if err := os.WriteFile(filepath.Join(root, "AGENTS.local.md"), []byte(localRule2), 0600); err != nil {
			t.Fatal(err)
		}
		wantLocal2 := "AGENTS.local.md " + fileio.Hash(localRule2)
		msg2 := Build(s, root, warn)
		if !strings.Contains(msg2.Text, "Project AGENTS.local.md:\n"+localRule2) {
			t.Fatalf("expected updated AGENTS.local.md in prompt:\n%s", msg2.Text)
		}
		if len(s.Sources) != 3 || s.Sources[2] != wantLocal2 {
			t.Fatalf("expected updated Sources with 3 entries, got %v", s.Sources)
		}
	})

	t.Run("unreadable_local_warns", func(t *testing.T) {
		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, "AGENTS.local.md"), 0700); err != nil {
			t.Fatal(err)
		}
		s := &session.Session{}
		var warnings []string
		Build(s, root, func(w string) { warnings = append(warnings, w) })
		if len(warnings) != 1 {
			t.Fatalf("expected 1 warning for unreadable AGENTS.local.md, got %v", warnings)
		}
		Build(s, root, nil)
	})
}

func TestBuildWithDirsOrderingAndDeduplication(t *testing.T) {
	globalDir := t.TempDir()
	parentDir := t.TempDir()
	missingDir := filepath.Join(t.TempDir(), "nonexistent")
	root := t.TempDir()

	globalRule := "Global org rules."
	parentRule := "Monorepo parent rules."
	rootRule := "Subpackage workspace rules."
	localRule := "Developer local override."

	if err := os.WriteFile(filepath.Join(globalDir, "AGENTS.md"), []byte(globalRule), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parentDir, "AGENTS.md"), []byte(parentRule), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte(rootRule), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "AGENTS.local.md"), []byte(localRule), 0600); err != nil {
		t.Fatal(err)
	}

	s := &session.Session{}
	var warnings []string
	warn := func(w string) { warnings = append(warnings, w) }

	extraDirs := []string{"", globalDir, missingDir, parentDir, globalDir, root}
	msg1 := BuildWithDirs(s, extraDirs, root, warn)
	msg2 := BuildWithDirs(s, extraDirs, root, warn)
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	if msg1.Text != msg2.Text {
		t.Fatalf("expected deterministic BuildWithDirs output")
	}

	if strings.Count(msg1.Text, globalRule) != 1 || strings.Count(msg1.Text, rootRule) != 1 {
		t.Fatalf("expected duplicate extraDirs and root in extraDirs to be injected only once:\n%s", msg1.Text)
	}

	idxGlobal := strings.Index(msg1.Text, globalRule)
	idxParent := strings.Index(msg1.Text, parentRule)
	idxRoot := strings.Index(msg1.Text, "Project AGENTS.md:\n"+rootRule)
	idxLocal := strings.Index(msg1.Text, "Project AGENTS.local.md:\n"+localRule)
	idxSkills := strings.Index(msg1.Text, "Available skills:")
	if idxGlobal < 0 || idxParent < 0 || idxRoot < 0 || idxLocal < 0 || idxSkills < 0 {
		t.Fatalf("missing expected prompt section:\n%s", msg1.Text)
	}
	if !(idxGlobal < idxParent && idxParent < idxRoot && idxRoot < idxLocal && idxLocal < idxSkills) {
		t.Fatalf("expected global < parent < workspace < local < skills order:\n%s", msg1.Text)
	}

	wantSources := []string{
		filepath.Join(filepath.Clean(globalDir), "AGENTS.md") + " " + fileio.Hash(globalRule),
		filepath.Join(filepath.Clean(parentDir), "AGENTS.md") + " " + fileio.Hash(parentRule),
		"AGENTS.md " + fileio.Hash(rootRule),
		"AGENTS.local.md " + fileio.Hash(localRule),
	}
	if len(s.Sources) != len(wantSources) {
		t.Fatalf("Sources = %v, want %v", s.Sources, wantSources)
	}
	for i, want := range wantSources {
		if s.Sources[i] != want {
			t.Fatalf("Sources[%d] = %q, want %q", i, s.Sources[i], want)
		}
	}

	// Unreadable AGENTS.md in extraDir warns without panicking.
	badExtra := t.TempDir()
	if err := os.Mkdir(filepath.Join(badExtra, "AGENTS.md"), 0700); err != nil {
		t.Fatal(err)
	}
	BuildWithDirs(s, []string{badExtra}, root, warn)
	if len(warnings) != 1 {
		t.Fatalf("expected 1 warning for unreadable extraDir AGENTS.md, got %v", warnings)
	}
}
