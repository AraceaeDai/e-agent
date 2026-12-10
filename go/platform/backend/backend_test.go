package backend

import (
	"errors"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateStart(t *testing.T) {
	fullCaps := Capabilities{
		Streaming: true,
		Cancel:    true,
		Approval:  true,
		Resume:    true,
		Reconnect: true,
		FileDiff:  true,
	}

	cases := []struct {
		name    string
		caps    Capabilities
		spec    RunSpec
		wantErr error
	}{
		{
			name: "valid minimal",
			caps: Capabilities{},
			spec: RunSpec{RunID: "run-1", Input: "hello"},
		},
		{
			name:    "empty run id",
			caps:    fullCaps,
			spec:    RunSpec{RunID: "   ", Input: "hello"},
			wantErr: ErrInvalidSpec,
		},
		{
			name:    "empty input",
			caps:    fullCaps,
			spec:    RunSpec{RunID: "run-1", Input: ""},
			wantErr: ErrInvalidSpec,
		},
		{
			name:    "approval required without capability",
			caps:    Capabilities{Streaming: true, Cancel: true},
			spec:    RunSpec{RunID: "run-1", Input: "edit file", RequireApproval: true},
			wantErr: ErrUnsupportedCapability,
		},
		{
			name: "approval required with capability",
			caps: Capabilities{Approval: true},
			spec: RunSpec{RunID: "run-1", Input: "edit file", RequireApproval: true},
		},
		{
			name:    "resume requested without capability",
			caps:    Capabilities{Streaming: true},
			spec:    RunSpec{RunID: "run-2", Input: "continue", SessionRef: "sess-1"},
			wantErr: ErrUnsupportedCapability,
		},
		{
			name: "resume requested with capability",
			caps: Capabilities{Resume: true},
			spec: RunSpec{RunID: "run-2", Input: "continue", SessionRef: "sess-1"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateStart(tc.caps, tc.spec)
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("ValidateStart returned unexpected error: %v", err)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("ValidateStart error = %v, want errors.Is(_, %v)", err, tc.wantErr)
			}
		})
	}
}

func TestCapabilitiesZeroValueDefaultsFalse(t *testing.T) {
	var caps Capabilities
	if caps.Streaming || caps.Cancel || caps.Approval || caps.Resume || caps.Reconnect || caps.FileDiff {
		t.Fatalf("zero-value Capabilities must default all flags to false: %+v", caps)
	}
}

func TestStatusIsTerminal(t *testing.T) {
	for _, s := range []Status{Completed, Failed, Cancelled, Unknown} {
		if !s.IsTerminal() {
			t.Errorf("Status(%q).IsTerminal() = false, want true", s)
		}
	}
	if Status("").IsTerminal() || Status("running").IsTerminal() {
		t.Errorf("non-terminal status reported IsTerminal() == true")
	}
}

func TestRedactionHelpers(t *testing.T) {
	secret := "sk-platform-secret-999"
	ev := Event{
		RunID:    "run-1",
		Summary:  "used " + secret,
		Detail:   "header Bearer " + secret,
		NativeID: "evt-" + secret,
	}
	redactedEv := RedactEvent(ev, "", secret)
	if redactedEv.Version != SchemaVersion {
		t.Fatalf("Version = %d, want %d", redactedEv.Version, SchemaVersion)
	}
	if strings.Contains(redactedEv.Summary, secret) || strings.Contains(redactedEv.Detail, secret) || strings.Contains(redactedEv.NativeID, secret) {
		t.Fatalf("RedactEvent leaked secret: %+v", redactedEv)
	}
	if !strings.Contains(ev.Summary, secret) {
		t.Fatalf("RedactEvent mutated original event: %+v", ev)
	}

	res := Result{
		RunID:   "run-1",
		Status:  Failed,
		Summary: "saw " + secret,
		Error:   "failed with " + secret,
	}
	redactedRes := RedactResult(res, secret)
	if strings.Contains(redactedRes.Summary, secret) || strings.Contains(redactedRes.Error, secret) {
		t.Fatalf("RedactResult leaked secret: %+v", redactedRes)
	}
	if !strings.Contains(res.Error, secret) {
		t.Fatalf("RedactResult mutated original result: %+v", res)
	}
}

// TestStdlibOnlyImports enforces the architectural boundary that
// go/platform/backend must never import github.com/AraceaeDai/e-agent/go/sdk or any non-stdlib package.
func TestStdlibOnlyImports(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(".", entry.Name()), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", entry.Name(), err)
		}
		for _, imp := range file.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			if strings.HasPrefix(path, "github.com/AraceaeDai/e-agent/go/") || strings.Contains(path, ".") {
				t.Errorf("%s imports forbidden non-stdlib package %q", entry.Name(), path)
			}
		}
	}
}
