package workspace

import (
	"context"
	"errors"
	"time"

	"github.com/AraceaeDai/e-agent/go/internal/fileio"
)

// Files provides versioned edits. Implementations must recheck the version on write.
type Files interface {
	Search(context.Context, string) (string, error)
	Read(string) (string, error)
	Edit(path, version, old, next string, write bool) (string, error)
}

// ContextFiles extends Files with context-aware read and edit calls for remote
// RPC workspaces (such as sandbox-daemon) that propagate deadlines and trace spans.
type ContextFiles interface {
	ReadContext(ctx context.Context, path string) (string, error)
	EditContext(ctx context.Context, path, version, old, next string, write bool) (string, error)
}

type Runner interface {
	Run(context.Context, []string) (string, error)
}

// StreamRunner executes commands while streaming incremental stdout/stderr chunks.
type StreamRunner interface {
	RunStream(ctx context.Context, args []string, onOutput func(stream, text string)) (string, error)
}

// CommandOptions configures optional working directory scoping and execution timeout.
type CommandOptions struct {
	Workdir string
	Timeout time.Duration
}

// OptionRunner executes commands with custom CommandOptions and optional streaming output.
type OptionRunner interface {
	RunWithOptions(ctx context.Context, args []string, opts CommandOptions, onOutput func(stream, text string)) (string, error)
}

type Workspace interface {
	Files
	Runner
	Source() string
}

// Version identifies the exact contents passed to Edit by the file tools.
func Version(contents string) string { return fileio.Hash(contents) }

// Writer creates or overwrites files within a workspace.
// When write is false, implementations validate the path and return a diff preview without modifying files.
type Writer interface {
	Write(path, content string, write bool) (string, error)
}

// VersionedWriter extends Writer with context propagation and optional CAS
// optimistic concurrency validation via expectedVersion (empty skips version check).
type VersionedWriter interface {
	WriteContext(ctx context.Context, path, expectedVersion, content string, write bool) (string, error)
}

// Lister enumerates files and directories within a workspace.
type Lister interface {
	List(ctx context.Context, path, pattern string, maxDepth int) (string, error)
}

// SearchOptions configures a scoped or regex workspace search.
type SearchOptions struct {
	Query string
	Path  string
	Regex bool
}

// AdvancedSearcher supports scoped and regex searches in addition to Files.Search.
type AdvancedSearcher interface {
	SearchOptions(ctx context.Context, opts SearchOptions) (string, error)
}

// ReadFile dispatches to ContextFiles when supported and falls back to Files.Read.
func ReadFile(ctx context.Context, ws Files, path string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if cf, ok := ws.(ContextFiles); ok {
		return cf.ReadContext(ctx, path)
	}
	return ws.Read(path)
}

// EditFile dispatches to ContextFiles when supported and falls back to Files.Edit.
func EditFile(ctx context.Context, ws Files, path, version, old, next string, write bool) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if cf, ok := ws.(ContextFiles); ok {
		return cf.EditContext(ctx, path, version, old, next, write)
	}
	return ws.Edit(path, version, old, next, write)
}

// WriteFile dispatches to VersionedWriter when supported and falls back to Writer.Write.
func WriteFile(ctx context.Context, ws any, path, expectedVersion, content string, write bool) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if vw, ok := ws.(VersionedWriter); ok {
		return vw.WriteContext(ctx, path, expectedVersion, content, write)
	}
	w, ok := ws.(Writer)
	if !ok {
		return "", errors.New("workspace does not support file writing")
	}
	if expectedVersion != "" {
		if f, ok := ws.(Files); ok {
			existing, err := ReadFile(ctx, f, path)
			if err != nil {
				return "", errors.New("version conflict (file does not exist), reread")
			}
			if cur := Version(existing); cur != expectedVersion {
				return "", errors.New("version conflict (current " + cur + "), reread")
			}
		}
	}
	return w.Write(path, content, write)
}
