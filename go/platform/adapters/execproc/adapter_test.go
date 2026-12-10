package execproc_test

import (
	"context"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AraceaeDai/e-agent/go/platform/adapters/execproc"
	"github.com/AraceaeDai/e-agent/go/platform/backend"
	"github.com/AraceaeDai/e-agent/go/platform/backend/contracttest"
)

const helperEnv = "EAGENT_EXECPROC_HELPER_MODE"

// TestExecProcHelper runs as a cross-platform subprocess when helperEnv is set.
func TestExecProcHelper(t *testing.T) {
	mode := os.Getenv(helperEnv)
	if mode == "" {
		return
	}

	inputBytes, _ := io.ReadAll(os.Stdin)
	input := strings.TrimSpace(string(inputBytes))

	switch mode {
	case "success":
		fmt.Printf("processed(%s): %s\n", os.Getenv("EAGENT_RUN_ID"), input)
		os.Exit(0)
	case "fail":
		fmt.Fprintln(os.Stderr, "external engine failed: invalid syntax")
		os.Exit(2)
	case "ambiguous":
		fmt.Fprintln(os.Stderr, "lost remote worker state; outcome unconfirmed")
		os.Exit(42)
	case "sleep":
		time.Sleep(30 * time.Second)
		os.Exit(0)
	case "large":
		fmt.Print(strings.Repeat("A", 4096))
		os.Exit(0)
	default:
		fmt.Fprintf(os.Stderr, "unknown helper mode %q\n", mode)
		os.Exit(99)
	}
}

func helperCmd(mode string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=^TestExecProcHelper$")
	cmd.Env = append(os.Environ(), helperEnv+"="+mode)
	return cmd
}

func TestExecProcContractSuite(t *testing.T) {
	const testSecret = "sk-execproc-secret-9876"

	contracttest.Run(t, contracttest.Suite{
		Success: func(t *testing.T) contracttest.Scenario {
			adapter := execproc.New(execproc.Config{
				BuildCmd: func(backend.RunSpec) (*exec.Cmd, error) {
					return helperCmd("success"), nil
				},
			})
			return contracttest.Scenario{
				Backend: adapter,
				Spec: backend.RunSpec{
					RunID:     "exec-run-ok",
					Input:     "hello with " + testSecret,
					Workspace: t.TempDir(),
					Secrets:   []string{testSecret},
				},
			}
		},
		Failure: func(t *testing.T) contracttest.Scenario {
			adapter := execproc.New(execproc.Config{
				BuildCmd: func(backend.RunSpec) (*exec.Cmd, error) {
					return helperCmd("fail"), nil
				},
			})
			return contracttest.Scenario{
				Backend: adapter,
				Spec: backend.RunSpec{
					RunID:     "exec-run-fail",
					Input:     "broken task",
					Workspace: t.TempDir(),
				},
			}
		},
		Unknown: func(t *testing.T) contracttest.Scenario {
			adapter := execproc.New(execproc.Config{
				AmbiguousExitCodes: []int{42},
				BuildCmd: func(backend.RunSpec) (*exec.Cmd, error) {
					return helperCmd("ambiguous"), nil
				},
			})
			return contracttest.Scenario{
				Backend: adapter,
				Spec: backend.RunSpec{
					RunID:     "exec-run-unknown",
					Input:     "ambiguous task",
					Workspace: t.TempDir(),
				},
			}
		},
		Cancel: func(t *testing.T) contracttest.Scenario {
			adapter := execproc.New(execproc.Config{
				BuildCmd: func(backend.RunSpec) (*exec.Cmd, error) {
					return helperCmd("sleep"), nil
				},
			})
			return contracttest.Scenario{
				Backend: adapter,
				Spec: backend.RunSpec{
					RunID:     "exec-run-cancel",
					Input:     "long running task",
					Workspace: t.TempDir(),
				},
			}
		},
	})
}

func TestExecProcMinimalCapabilities(t *testing.T) {
	adapter := execproc.New(execproc.Config{
		Command: []string{os.Args[0], "-test.run=^TestExecProcHelper$"},
	})
	caps := adapter.Capabilities()
	if !caps.Cancel {
		t.Fatal("expected Cancel == true")
	}
	if caps.Streaming || caps.Approval || caps.Resume || caps.Reconnect || caps.FileDiff {
		t.Fatalf("unexpected extra capabilities declared by minimal execproc adapter: %+v", caps)
	}
}

func TestExecProcExitCodeAndOutputTruncation(t *testing.T) {
	adapter := execproc.New(execproc.Config{
		MaxOutputBytes: 128,
		BuildCmd: func(backend.RunSpec) (*exec.Cmd, error) {
			return helperCmd("large"), nil
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	h, err := adapter.Start(ctx, backend.RunSpec{
		RunID:     "exec-run-large",
		Input:     "generate output",
		Workspace: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	res, err := h.Wait(ctx)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if res.Status != backend.Completed {
		t.Fatalf("Status = %q, want %q", res.Status, backend.Completed)
	}
	if res.ExitCode == nil || *res.ExitCode != 0 {
		t.Fatalf("ExitCode = %v, want 0", res.ExitCode)
	}
	if !strings.Contains(res.Summary, "[output truncated]") {
		t.Fatalf("expected truncated marker in summary, got len=%d", len(res.Summary))
	}

	failAdapter := execproc.New(execproc.Config{
		BuildCmd: func(backend.RunSpec) (*exec.Cmd, error) {
			return helperCmd("fail"), nil
		},
	})
	fh, err := failAdapter.Start(ctx, backend.RunSpec{
		RunID: "exec-run-exit2",
		Input: "fail",
	})
	if err != nil {
		t.Fatalf("Start fail: %v", err)
	}
	fres, err := fh.Wait(ctx)
	if err != nil {
		t.Fatalf("Wait fail: %v", err)
	}
	if fres.Status != backend.Failed || fres.ExitCode == nil || *fres.ExitCode != 2 {
		t.Fatalf("expected Failed with exit code 2, got %+v", fres)
	}
}

func TestExecProcCancelGraceExpiredReturnsUnknown(t *testing.T) {
	adapter := execproc.New(execproc.Config{
		CancelGrace: 50 * time.Millisecond,
		BuildCmd: func(backend.RunSpec) (*exec.Cmd, error) {
			cmd := exec.CommandContext(context.Background(), os.Args[0], "-test.run=^TestExecProcHelper$")
			cmd.Env = append(os.Environ(), helperEnv+"=sleep")
			// Simulate a process that ignores graceful cancellation.
			cmd.Cancel = func() error { return nil }
			return cmd, nil
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	h, err := adapter.Start(ctx, backend.RunSpec{
		RunID: "exec-run-hang",
		Input: "hang past grace",
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	cancelErr := h.Cancel(ctx)
	if !errors.Is(cancelErr, execproc.ErrCancelUnconfirmed) {
		t.Fatalf("Cancel err = %v, want ErrCancelUnconfirmed", cancelErr)
	}

	res, err := h.Wait(ctx)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if res.Status != backend.Unknown {
		t.Fatalf("Result.Status = %q, want %q (error=%q)", res.Status, backend.Unknown, res.Error)
	}
}

func TestExecProcTimeoutReturnsUnknown(t *testing.T) {
	adapter := execproc.New(execproc.Config{
		Timeout:     80 * time.Millisecond,
		CancelGrace: 2 * time.Second,
		BuildCmd: func(backend.RunSpec) (*exec.Cmd, error) {
			return helperCmd("sleep"), nil
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	h, err := adapter.Start(ctx, backend.RunSpec{
		RunID: "exec-run-timeout",
		Input: "exceed timeout",
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	res, err := h.Wait(ctx)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if res.Status != backend.Unknown {
		t.Fatalf("Result.Status = %q, want %q (error=%q)", res.Status, backend.Unknown, res.Error)
	}
}

// TestExecProcDoesNotImportSDK enforces the architectural boundary that the
// minimal external process adapter must never depend on github.com/AraceaeDai/e-agent/go/sdk.
func TestExecProcDoesNotImportSDK(t *testing.T) {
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
			if strings.HasPrefix(path, "github.com/AraceaeDai/e-agent/go/sdk") || strings.HasPrefix(path, "github.com/AraceaeDai/e-agent/go/internal") || strings.HasPrefix(path, "github.com/AraceaeDai/e-agent/go/providers") || strings.HasPrefix(path, "github.com/AraceaeDai/e-agent/go/tools") || strings.HasPrefix(path, "github.com/AraceaeDai/e-agent/go/extensions") {
				t.Errorf("%s imports forbidden package %q", entry.Name(), path)
			}
		}
	}
}
