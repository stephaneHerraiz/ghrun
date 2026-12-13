package prclaude

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stephaneHerraiz/ghrun/internal/gh"
)

var repo = gh.RepoRef{Owner: "o", Name: "r"}

func mkClone(t *testing.T, root string) string {
	t.Helper()
	d := filepath.Join(root, "r")
	if err := os.MkdirAll(filepath.Join(d, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestResolveWorkspaceConfiguredWins(t *testing.T) {
	cfg := t.TempDir()
	roots := t.TempDir()
	mkClone(t, roots)
	ws := ResolveWorkspace(repo, map[string]string{"o/r": cfg}, []string{roots})
	if ws.Kind != WorkspaceConfigured || ws.Dir != cfg {
		t.Fatalf("got %+v", ws)
	}
}

func TestResolveWorkspaceConfiguredMissingFallsBackToClone(t *testing.T) {
	roots := t.TempDir()
	clone := mkClone(t, roots)
	ws := ResolveWorkspace(repo, map[string]string{"o/r": filepath.Join(t.TempDir(), "nope")}, []string{roots})
	if ws.Kind != WorkspaceClone || ws.Dir != clone {
		t.Fatalf("got %+v", ws)
	}
}

func TestResolveWorkspaceNone(t *testing.T) {
	ws := ResolveWorkspace(repo, nil, []string{t.TempDir()})
	if ws.Kind != WorkspaceNone || ws.Dir != "" {
		t.Fatalf("got %+v", ws)
	}
}
