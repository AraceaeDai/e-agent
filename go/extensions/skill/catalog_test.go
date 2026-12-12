package skill

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/internal/fileio"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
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

func TestLookup(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "workspace")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}

	raw := "---\nname: review\ndescription: Code review checklist\n---\n  Check edge cases and tests.  \n"
	writeSkillFile(t, root, "review", raw)
	writeSkillFile(t, root, "badmeta", "---\nname: wrong\ndescription: mismatch\n---\nbody\n")
	// Outside root decoy to ensure traversal cannot reach parent/SKILL.md or sibling skills.
	if err := os.WriteFile(filepath.Join(parent, "SKILL.md"), []byte("---\nname: ..\ndescription: escape\n---\nhack\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeSkillFile(t, parent, "outside", "---\nname: outside\ndescription: outside root\n---\nhack\n")

	sk, ok := Lookup(root, "review")
	if !ok {
		t.Fatal("expected Lookup to find valid skill 'review'")
	}
	wantPath := filepath.Join(".agents", "skills", "review", "SKILL.md")
	if sk.Name != "review" || sk.Description != "Code review checklist" || sk.Path != wantPath || sk.Version != fileio.Hash(raw) {
		t.Fatalf("unexpected Skill metadata: %+v", sk)
	}
	if sk.Body != "  Check edge cases and tests.  \n" {
		t.Fatalf("unexpected Skill body: %q", sk.Body)
	}

	invalidNames := []string{
		"",
		".",
		"..",
		"../outside",
		"..\\outside",
		"../../outside",
		"review/..",
		"sub/review",
		"sub\\review",
		"/review",
		"\\review",
		"review\x00",
		"missing",
		"badmeta",
	}
	for _, bad := range invalidNames {
		if got, ok := Lookup(root, bad); ok {
			t.Fatalf("Lookup(%q) = (%+v, true), want false", bad, got)
		}
	}
}

func TestRegisterToolReadSkill(t *testing.T) {
	root := t.TempDir()
	writeSkillFile(t, root, "migrate", "---\nname: migrate\ndescription: Run DB migration\n---\n\nStep 1: Backup.\nStep 2: Apply.\n\n")

	// Nil registry must not panic.
	RegisterTool(nil, root)

	reg := tool.Registry{}
	RegisterTool(reg, root)

	spec, ok := reg["read_skill"]
	if !ok {
		t.Fatal("expected read_skill tool to be registered")
	}
	if spec.Source != root || spec.Risk || spec.Description != "Load full instructions of an available skill by name on demand" {
		t.Fatalf("unexpected read_skill spec: Source=%q Risk=%v Description=%q", spec.Source, spec.Risk, spec.Description)
	}

	neverApprove := policy.Approve(func(string) bool {
		t.Fatal("read_skill has Risk=false and must not request approval")
		return false
	})

	// Valid execution (with surrounding whitespace trimmed).
	res := reg.Exec(context.Background(), model.Call{
		ID:   "call-1",
		Type: "function",
		Fn:   model.Function{Name: "read_skill", Arguments: `{"name":"  migrate  "}`},
	}, neverApprove)
	wantPath := filepath.Join(".agents", "skills", "migrate", "SKILL.md")
	wantText := "skill migrate (" + wantPath + ")\nStep 1: Backup.\nStep 2: Apply."
	if res.Role != "tool" || res.ID != "call-1" || res.Text != wantText {
		t.Fatalf("Exec valid read_skill = %+v, want Text=%q", res, wantText)
	}

	// Unknown skill returns clean error message.
	missingRes := reg.Exec(context.Background(), model.Call{
		ID:   "call-2",
		Type: "function",
		Fn:   model.Function{Name: "read_skill", Arguments: `{"name":"nonexistent"}`},
	}, neverApprove)
	if missingRes.Text != "error: unknown skill: nonexistent" {
		t.Fatalf("Exec unknown skill = %q, want %q", missingRes.Text, "error: unknown skill: nonexistent")
	}

	// Path traversal attempt via tool execution is rejected.
	travRes := reg.Exec(context.Background(), model.Call{
		ID:   "call-3",
		Type: "function",
		Fn:   model.Function{Name: "read_skill", Arguments: `{"name":"../secret"}`},
	}, neverApprove)
	if travRes.Text != "error: unknown skill: ../secret" {
		t.Fatalf("Exec traversal skill = %q, want %q", travRes.Text, "error: unknown skill: ../secret")
	}

	// Schema validation rejects missing required 'name' or extra fields.
	badArgsRes := reg.Exec(context.Background(), model.Call{
		ID:   "call-4",
		Type: "function",
		Fn:   model.Function{Name: "read_skill", Arguments: `{}`},
	}, neverApprove)
	if badArgsRes.Text != "error: invalid arguments" {
		t.Fatalf("Exec invalid args = %q, want %q", badArgsRes.Text, "error: invalid arguments")
	}
}
