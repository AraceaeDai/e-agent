package workspace

import (
	"context"
	"time"

	"github.com/AraceaeDai/e-agent/go/internal/fileio"
)

// Files provides versioned edits. Implementations must recheck the version on write.
type Files interface {
	Search(context.Context, string) (string, error)
	Read(string) (string, error)
	Edit(path, version, old, next string, write bool) (string, error)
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
