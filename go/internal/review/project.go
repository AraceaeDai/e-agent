package review

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/AraceaeDai/e-agent/go/internal/fileio"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
)

// Project is controlled by the local UI, never by project files or session snapshots.
type Project struct {
	dir, key, root string
	trusted        bool
	mcpHash        string
}

func Load(root string) (*Project, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	p := &Project{dir: filepath.Join(base, "eagent", "trust"), key: fileio.Hash(real), root: real}
	saved, err := fileio.Read(p.dir, p.key)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	hash, path, ok := strings.Cut(saved, "\n")
	p.trusted = ok && path == real && len(hash) == 64
	if p.trusted {
		p.mcpHash = hash
	}
	return p, nil
}

// ProjectMCP returns the exact bytes authorized by the user. A later checkout
// cannot silently add or replace service startup commands.
func (p *Project) ProjectMCP() (string, bool) {
	raw, err := fileio.Read(p.root, ".mcp.json")
	if errors.Is(err, os.ErrNotExist) {
		return "", false
	}
	if err != nil || !p.trusted || fileio.Hash(raw) != p.mcpHash {
		return "", true
	}
	return raw, false
}

func (p *Project) Set(on bool) error {
	if on {
		raw, err := fileio.Read(p.root, ".mcp.json")
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		hash := fileio.Hash(raw)
		if err := os.MkdirAll(p.dir, 0700); err != nil {
			return err
		}
		if err := fileio.Write(p.dir, p.key, hash+"\n"+p.root, 0600); err != nil {
			return err
		}
		p.mcpHash = hash
	} else if err := os.Remove(filepath.Join(p.dir, p.key)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	p.trusted = on
	return nil
}

func (p *Project) Enabled() bool { return p != nil && p.trusted }

// With AI review active, retain prohibitions but do not pre-approve commands
// such as go test, which can execute arbitrary project code.
func (p *Project) Policy(rules ...policy.Rule) *policy.Policy {
	base := policy.NewPolicy(rules...)
	return policy.NewPolicy(func(req policy.Request) policy.RuleEffect {
		effect := base.Evaluate(req)
		if p.Enabled() && effect == policy.RuleAllow {
			return policy.RuleAsk
		}
		return effect
	})
}
