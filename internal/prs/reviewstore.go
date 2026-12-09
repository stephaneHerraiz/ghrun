package prs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/stephaneHerraiz/ghrun/internal/gh"
)

// ReviewMeta describes one headless Claude review run, stored next to its output.
type ReviewMeta struct {
	HeadSHA       string
	Started       time.Time
	Ended         time.Time
	ExitCode      int
	Command       []string
	Workspace     string
	WorkspaceKind string
}

// ReviewState is the review status of a PR at a given head SHA.
type ReviewState int

const (
	ReviewNone ReviewState = iota
	ReviewStale
	ReviewCurrent
	ReviewFailed
	ReviewRunning // set by the UI while a review runs, never stored
)

// ReviewStore keeps review outputs under <Dir>/<owner>/<name>/<number>/<headSHA>.md
// with a <headSHA>.json sidecar holding the ReviewMeta.
type ReviewStore struct{ Dir string }

func (s ReviewStore) prDir(repo gh.RepoRef, number int) string {
	return filepath.Join(s.Dir, repo.Owner, repo.Name, strconv.Itoa(number))
}

// Path returns where the review output for headSHA is (or would be) stored.
func (s ReviewStore) Path(repo gh.RepoRef, number int, headSHA string) string {
	return filepath.Join(s.prDir(repo, number), headSHA+".md")
}

// Save writes the output, then the sidecar; a review without a sidecar is ignored.
func (s ReviewStore) Save(repo gh.RepoRef, number int, meta ReviewMeta, output []byte) error {
	md := s.Path(repo, number, meta.HeadSHA)
	if err := os.MkdirAll(filepath.Dir(md), 0o755); err != nil {
		return err
	}
	if err := writeFileAtomic(md, output); err != nil {
		return err
	}
	b, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(strings.TrimSuffix(md, ".md")+".json", b)
}

func (s ReviewStore) readMeta(sidecar string) (ReviewMeta, bool) {
	b, err := os.ReadFile(sidecar)
	if err != nil {
		return ReviewMeta{}, false
	}
	var m ReviewMeta
	if json.Unmarshal(b, &m) != nil {
		return ReviewMeta{}, false
	}
	return m, true
}

// State reports whether a stored review exists for headSHA, only for other heads, or at all.
func (s ReviewStore) State(repo gh.RepoRef, number int, headSHA string) ReviewState {
	if m, ok := s.readMeta(strings.TrimSuffix(s.Path(repo, number, headSHA), ".md") + ".json"); ok {
		if m.ExitCode == 0 {
			return ReviewCurrent
		}
		return ReviewFailed
	}
	if len(s.all(repo, number)) > 0 {
		return ReviewStale
	}
	return ReviewNone
}

type storedReview struct {
	path string
	meta ReviewMeta
}

// all lists reviews that have a readable sidecar and an output file.
func (s ReviewStore) all(repo gh.RepoRef, number int) []storedReview {
	sidecars, _ := filepath.Glob(filepath.Join(s.prDir(repo, number), "*.json"))
	var out []storedReview
	for _, sc := range sidecars {
		m, ok := s.readMeta(sc)
		if !ok {
			continue
		}
		md := strings.TrimSuffix(sc, ".json") + ".md"
		if _, err := os.Stat(md); err != nil {
			continue
		}
		out = append(out, storedReview{md, m})
	}
	return out
}

// Latest returns the stored review with the most recent Ended time.
func (s ReviewStore) Latest(repo gh.RepoRef, number int) (string, ReviewMeta, bool) {
	var best storedReview
	found := false
	for _, r := range s.all(repo, number) {
		if !found || r.meta.Ended.After(best.meta.Ended) {
			best, found = r, true
		}
	}
	return best.path, best.meta, found
}

// writeFileAtomic writes via a temp file in the same directory, then renames.
func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
