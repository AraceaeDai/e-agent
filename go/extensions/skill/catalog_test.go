package skill

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/internal/fileio"
)

func writeSkillFile(t *testing.T, root, name, content string) string {
	t.Helper()
	dir := filepath.Join(root, ".agents", "skills", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	full := filepath.Join(dir, "SKILL.md")
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
	return full
}

func TestCatalogValidDiscoveryAndSelection(t *testing.T) {
	root := t.TempDir()
	alphaRaw := "---\nname: alpha\ndescription: First skill\n---\nRun alpha steps.\n"
	betaRaw := "---\r\nname: \"beta\"\r\ndescription: 'Second skill'\r\n---\r\nLine 1\r\n---\r\nLine 2\r\n"

	writeSkillFile(t, root, "alpha", alphaRaw)
	writeSkillFile(t, root, "beta", betaRaw)

	// Non-directory entries in .agents/skills should be ignored without warnings.
	stray := filepath.Join(root, ".agents", "skills", "README.md")
	if err := os.WriteFile(stray, []byte("ignore me"), 0o644); err != nil {
		t.Fatal(err)
	}

	selected := map[string]Skill{}
	var warnings []string
	out := Catalog(root, func(s Skill) {
		selected[s.Name] = s
	}, func(w string) {
		warnings = append(warnings, w)
	})

	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	if !strings.Contains(out, "alpha First skill\n") || !strings.Contains(out, "beta Second skill\n") {
		t.Fatalf("unexpected catalog output:\n%s", out)
	}
	if len(selected) != 2 {
		t.Fatalf("selected len = %d, want 2", len(selected))
	}

	alpha, ok := selected["alpha"]
	if !ok {
		t.Fatal("missing alpha skill in selected map")
	}
	if alpha.Description != "First skill" {
		t.Fatalf("alpha.Description = %q, want %q", alpha.Description, "First skill")
	}
	if alpha.Path != filepath.Join(".agents", "skills", "alpha", "SKILL.md") {
		t.Fatalf("alpha.Path = %q", alpha.Path)
	}
	if alpha.Version != fileio.Hash(alphaRaw) {
		t.Fatalf("alpha.Version = %q, want %q", alpha.Version, fileio.Hash(alphaRaw))
	}
	if alpha.Body != "Run alpha steps.\n" {
		t.Fatalf("alpha.Body = %q", alpha.Body)
	}

	beta, ok := selected["beta"]
	if !ok {
		t.Fatal("missing beta skill in selected map")
	}
	if beta.Description != "Second skill" {
		t.Fatalf("beta.Description = %q, want %q", beta.Description, "Second skill")
	}
	if beta.Version != fileio.Hash(betaRaw) {
		t.Fatalf("beta.Version = %q, want %q", beta.Version, fileio.Hash(betaRaw))
	}
	if beta.Body != "Line 1\n---\nLine 2\n" {
		t.Fatalf("beta.Body = %q", beta.Body)
	}

	// Nil callbacks should work without panicking.
	if got := Catalog(root, nil, nil); got != out {
		t.Fatalf("Catalog with nil callbacks = %q, want %q", got, out)
	}
}

func TestCatalogMissingDirectories(t *testing.T) {
	t.Run("missing .agents/skills returns empty without warnings", func(t *testing.T) {
		root := t.TempDir()
		var warnings []string
		visited := 0
		out := Catalog(root, func(Skill) { visited++ }, func(w string) { warnings = append(warnings, w) })
		if out != "" || visited != 0 || len(warnings) != 0 {
			t.Fatalf("got out=%q visited=%d warnings=%v, want empty and no warnings", out, visited, warnings)
		}
	})

	t.Run("empty .agents/skills returns empty without warnings", func(t *testing.T) {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, ".agents", "skills"), 0o755); err != nil {
			t.Fatal(err)
		}
		var warnings []string
		out := Catalog(root, nil, func(w string) { warnings = append(warnings, w) })
		if out != "" || len(warnings) != 0 {
			t.Fatalf("got out=%q warnings=%v, want empty and no warnings", out, warnings)
		}
	})

	t.Run("skill directory missing SKILL.md warns and continues", func(t *testing.T) {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, ".agents", "skills", "broken"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeSkillFile(t, root, "good", "---\nname: good\ndescription: Valid skill\n---\nBody\n")

		var warnings []string
		selected := map[string]Skill{}
		out := Catalog(root, func(s Skill) { selected[s.Name] = s }, func(w string) { warnings = append(warnings, w) })
		if len(warnings) != 1 || !strings.Contains(warnings[0], filepath.Join(".agents", "skills", "broken", "SKILL.md")) {
			t.Fatalf("warnings = %v, want missing SKILL.md warning for broken", warnings)
		}
		if _, ok := selected["good"]; !ok || !strings.Contains(out, "good Valid skill\n") {
			t.Fatalf("expected good skill to be loaded despite broken sibling, out=%q", out)
		}
	})
}

func TestCatalogNonDirectoryBasePaths(t *testing.T) {
	t.Run(".agents/skills is a regular file", func(t *testing.T) {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, ".agents"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, ".agents", "skills"), []byte("not a dir"), 0o644); err != nil {
			t.Fatal(err)
		}
		var warnings []string
		out := Catalog(root, nil, func(w string) { warnings = append(warnings, w) })
		if out != "" {
			t.Fatalf("out = %q, want empty", out)
		}
		// On Unix, ReadDir on a regular file returns ENOTDIR (not IsNotExist).
		if runtime.GOOS != "windows" && len(warnings) != 1 {
			t.Fatalf("warnings = %v, want 1 ReadDir error warning on %s", warnings, runtime.GOOS)
		}
	})

	t.Run(".agents is a regular file", func(t *testing.T) {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, ".agents"), []byte("not a dir"), 0o644); err != nil {
			t.Fatal(err)
		}
		var warnings []string
		out := Catalog(root, nil, func(w string) { warnings = append(warnings, w) })
		if out != "" {
			t.Fatalf("out = %q, want empty", out)
		}
		// On Unix, opening a path under a regular file returns ENOTDIR (not IsNotExist).
		if runtime.GOOS != "windows" && len(warnings) != 1 {
			t.Fatalf("warnings = %v, want 1 open error warning on %s", warnings, runtime.GOOS)
		}
	})

	t.Run("invalid root path emits open warning", func(t *testing.T) {
		var warnings []string
		out := Catalog("bad\x00root", nil, func(w string) { warnings = append(warnings, w) })
		if out != "" {
			t.Fatalf("out = %q, want empty", out)
		}
		if len(warnings) != 1 {
			t.Fatalf("warnings = %v, want 1 open error warning", warnings)
		}
	})
}

func TestCatalogMalformedFrontmatterWarnings(t *testing.T) {
	cases := []struct {
		name    string
		dir     string
		content string
	}{
		{
			name:    "no frontmatter",
			dir:     "plain",
			content: "Just plain markdown without frontmatter.\n",
		},
		{
			name:    "unclosed frontmatter",
			dir:     "unclosed",
			content: "---\nname: unclosed\ndescription: Missing closing fence\nBody text\n",
		},
		{
			name:    "prefix before opening fence",
			dir:     "prefixed",
			content: "preamble\n---\nname: prefixed\ndescription: Has preamble\n---\nBody\n",
		},
		{
			name:    "name does not match directory",
			dir:     "actual",
			content: "---\nname: different\ndescription: Mismatched name\n---\nBody\n",
		},
		{
			name:    "missing description",
			dir:     "nodesc",
			content: "---\nname: nodesc\n---\nBody\n",
		},
		{
			name:    "empty quoted description",
			dir:     "emptydesc",
			content: "---\nname: emptydesc\ndescription: \"\"\n---\nBody\n",
		},
		{
			name:    "whitespace only body",
			dir:     "nobody",
			content: "---\nname: nobody\ndescription: No body content\n---\n   \n\t\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeSkillFile(t, root, tc.dir, tc.content)

			var warnings []string
			visited := 0
			out := Catalog(root, func(Skill) { visited++ }, func(w string) { warnings = append(warnings, w) })
			if out != "" {
				t.Fatalf("out = %q, want empty", out)
			}
			if visited != 0 {
				t.Fatalf("visited = %d, want 0", visited)
			}
			wantPath := filepath.Join(".agents", "skills", tc.dir, "SKILL.md")
			if len(warnings) != 1 || warnings[0] != "invalid skill "+wantPath {
				t.Fatalf("warnings = %v, want [%q]", warnings, "invalid skill "+wantPath)
			}
		})
	}
}

func TestCatalogDuplicateSkillNameAndRescan(t *testing.T) {
	root := t.TempDir()
	origRaw := "---\nname: deploy\ndescription: Original deploy skill\n---\nDeploy v1.\n"
	writeSkillFile(t, root, "deploy", origRaw)
	// A second directory claiming the same frontmatter name cannot shadow the valid skill.
	writeSkillFile(t, root, "deploy-dup", "---\nname: deploy\ndescription: Duplicate skill\n---\nShadow attempt.\n")

	selected := map[string]Skill{}
	var warnings []string
	out := Catalog(root, func(s Skill) { selected[s.Name] = s }, func(w string) { warnings = append(warnings, w) })

	if out != "deploy Original deploy skill\n" {
		t.Fatalf("out = %q, want only original deploy skill", out)
	}
	if len(selected) != 1 || selected["deploy"].Body != "Deploy v1.\n" {
		t.Fatalf("selected = %+v, want intact original deploy skill", selected)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "deploy-dup") {
		t.Fatalf("warnings = %v, want invalid skill warning for deploy-dup", warnings)
	}

	// Updating the skill changes its Version hash and updates the selected map on rescan.
	updatedRaw := "---\nname: deploy\ndescription: Updated deploy skill\n---\nDeploy v2.\n"
	writeSkillFile(t, root, "deploy", updatedRaw)
	prevVersion := selected["deploy"].Version
	Catalog(root, func(s Skill) { selected[s.Name] = s }, nil)
	if selected["deploy"].Version == prevVersion || selected["deploy"].Version != fileio.Hash(updatedRaw) {
		t.Fatalf("expected updated version hash after edit: prev=%s got=%s", prevVersion, selected["deploy"].Version)
	}
	if selected["deploy"].Body != "Deploy v2.\n" {
		t.Fatalf("updated body = %q, want %q", selected["deploy"].Body, "Deploy v2.\n")
	}
}

func TestCatalogSizeLimitsAndNonRegularSkillFile(t *testing.T) {
	root := t.TempDir()

	// Exactly 4 MiB is allowed by fileio.Read.
	header := "---\nname: exact\ndescription: At limit\n---\n"
	exactBody := strings.Repeat("a", (4<<20)-len(header))
	writeSkillFile(t, root, "exact", header+exactBody)

	// Over 4 MiB must be rejected with a warning.
	oversizeHeader := "---\nname: huge\ndescription: Too big\n---\n"
	oversizeBody := strings.Repeat("b", (4<<20)-len(oversizeHeader)+1)
	writeSkillFile(t, root, "huge", oversizeHeader+oversizeBody)

	// SKILL.md as a directory instead of a regular file must be rejected with a warning.
	dirAsFile := filepath.Join(root, ".agents", "skills", "dirskill", "SKILL.md")
	if err := os.MkdirAll(dirAsFile, 0o755); err != nil {
		t.Fatal(err)
	}

	selected := map[string]Skill{}
	var warnings []string
	out := Catalog(root, func(s Skill) { selected[s.Name] = s }, func(w string) { warnings = append(warnings, w) })

	if out != "exact At limit\n" {
		t.Fatalf("out = %q, want only exact skill", out)
	}
	if len(selected) != 1 {
		t.Fatalf("selected len = %d, want 1", len(selected))
	}
	if len(warnings) != 2 {
		t.Fatalf("warnings = %v, want 2 warnings (oversize + non-regular)", warnings)
	}
	joined := strings.Join(warnings, "\n")
	if !strings.Contains(joined, "huge") || !strings.Contains(joined, "<=4 MiB") {
		t.Fatalf("expected size limit warning for huge, got:\n%s", joined)
	}
	if !strings.Contains(joined, "dirskill") {
		t.Fatalf("expected non-regular file warning for dirskill, got:\n%s", joined)
	}
}
