package prs

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"time"

	"github.com/stephaneHerraiz/ghrun/internal/gh"
)

// LearnEntry records that a PR was learned from, up to Cutoff.
type LearnEntry struct {
	Cutoff    time.Time
	LearnedAt time.Time
}

// LearnState is a JSON file mapping "owner/name#number" to its LearnEntry.
type LearnState struct{ Path string }

func learnKey(repo gh.RepoRef, number int) string {
	return fmt.Sprintf("%s#%d", repo, number)
}

func (l LearnState) read() (map[string]LearnEntry, error) {
	m := map[string]LearnEntry{}
	b, err := os.ReadFile(l.Path)
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("parse %s: %w", l.Path, err)
	}
	return m, nil
}

// Get returns the entry for a PR; a missing file is an empty state.
func (l LearnState) Get(repo gh.RepoRef, number int) (LearnEntry, bool, error) {
	m, err := l.read()
	if err != nil {
		return LearnEntry{}, false, err
	}
	e, ok := m[learnKey(repo, number)]
	return e, ok, nil
}

// Put read-modifies-writes the file, preserving other entries.
func (l LearnState) Put(repo gh.RepoRef, number int, e LearnEntry) error {
	m, err := l.read()
	if err != nil {
		return err
	}
	m[learnKey(repo, number)] = e
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(l.Path), 0o755); err != nil {
		return err
	}
	return writeFileAtomic(l.Path, b)
}
