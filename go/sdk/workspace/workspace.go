package workspace

import (
	"context"

	"eagent/internal/fileio"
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
type Workspace interface {
	Files
	Runner
	Source() string
}

// Version identifies the exact contents passed to Edit by the file tools.
func Version(contents string) string { return fileio.Hash(contents) }
