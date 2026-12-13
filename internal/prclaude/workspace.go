// Package prclaude resolves where Claude runs for a repo and drives the
// headless, read-only PR review.
package prclaude

import (
	"os"

	"github.com/stephaneHerraiz/ghrun/internal/chat"
	"github.com/stephaneHerraiz/ghrun/internal/config"
	"github.com/stephaneHerraiz/ghrun/internal/gh"
)

// WorkspaceKind says how the Claude workspace of a repo was found.
type WorkspaceKind string

const (
	WorkspaceConfigured WorkspaceKind = "configured"
	WorkspaceClone      WorkspaceKind = "clone"
	WorkspaceNone       WorkspaceKind = "none"
)

// Workspace is the directory Claude runs in. Dir is empty when Kind is none.
type Workspace struct {
	Dir  string
	Kind WorkspaceKind
}

// ResolveWorkspace picks the configured workspace if it is an existing
// directory, else a local clone under cloneRoots, else none.
func ResolveWorkspace(repo gh.RepoRef, workspaces map[string]string, cloneRoots []string) Workspace {
	if dir := config.ExpandHome(workspaces[repo.String()]); dir != "" {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			return Workspace{Dir: dir, Kind: WorkspaceConfigured}
		}
	}
	if dir, ok := chat.FindClone(cloneRoots, repo.Owner, repo.Name); ok {
		return Workspace{Dir: dir, Kind: WorkspaceClone}
	}
	return Workspace{Kind: WorkspaceNone}
}
