package prs

import (
	"os"
	"testing"
	"time"

	"github.com/stephaneHerraiz/ghrun/internal/gh"
)

var testRepo = gh.RepoRef{Owner: "acme", Name: "widgets"}

func saveReview(t *testing.T, s ReviewStore, sha string, exit int, ended time.Time) {
	t.Helper()
	meta := ReviewMeta{HeadSHA: sha, Started: ended.Add(-time.Minute), Ended: ended, ExitCode: exit, Command: []string{"claude", "-p"}}
	if err := s.Save(testRepo, 7, meta, []byte("review of "+sha)); err != nil {
		t.Fatalf("Save: %v", err)
	}
}

func TestReviewStoreCurrentAfterSave(t *testing.T) {
	s := ReviewStore{Dir: t.TempDir()}
	saveReview(t, s, "aaa", 0, time.Now())
	if got := s.State(testRepo, 7, "aaa"); got != ReviewCurrent {
		t.Fatalf("State = %v, want ReviewCurrent", got)
	}
	b, err := os.ReadFile(s.Path(testRepo, 7, "aaa"))
	if err != nil || string(b) != "review of aaa" {
		t.Fatalf("output = %q, %v", b, err)
	}
}

func TestReviewStoreStaleForOtherHead(t *testing.T) {
	s := ReviewStore{Dir: t.TempDir()}
	saveReview(t, s, "aaa", 0, time.Now())
	if got := s.State(testRepo, 7, "bbb"); got != ReviewStale {
		t.Fatalf("State = %v, want ReviewStale", got)
	}
}

func TestReviewStoreFailedOnNonZeroExit(t *testing.T) {
	s := ReviewStore{Dir: t.TempDir()}
	saveReview(t, s, "aaa", 1, time.Now())
	if got := s.State(testRepo, 7, "aaa"); got != ReviewFailed {
		t.Fatalf("State = %v, want ReviewFailed", got)
	}
}

func TestReviewStoreNoneWhenEmpty(t *testing.T) {
	s := ReviewStore{Dir: t.TempDir()}
	if got := s.State(testRepo, 7, "aaa"); got != ReviewNone {
		t.Fatalf("State = %v, want ReviewNone", got)
	}
	if _, _, ok := s.Latest(testRepo, 7); ok {
		t.Fatal("Latest ok on empty store")
	}
}

func TestReviewStoreLatestPicksMostRecent(t *testing.T) {
	s := ReviewStore{Dir: t.TempDir()}
	now := time.Now()
	saveReview(t, s, "old", 0, now.Add(-time.Hour))
	saveReview(t, s, "new", 0, now)
	saveReview(t, s, "mid", 0, now.Add(-time.Minute))
	path, meta, ok := s.Latest(testRepo, 7)
	if !ok || meta.HeadSHA != "new" || path != s.Path(testRepo, 7, "new") {
		t.Fatalf("Latest = %q, %+v, %v", path, meta, ok)
	}
}
