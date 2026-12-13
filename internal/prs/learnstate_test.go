package prs

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stephaneHerraiz/ghrun/internal/gh"
)

func TestLearnStateRoundTrip(t *testing.T) {
	l := LearnState{Path: filepath.Join(t.TempDir(), "sub", "learned.json")}
	e := LearnEntry{Cutoff: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), LearnedAt: time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)}
	if err := l.Put(testRepo, 42, e); err != nil {
		t.Fatalf("Put: %v", err)
	}
	got, ok, err := l.Get(testRepo, 42)
	if err != nil || !ok || !got.Cutoff.Equal(e.Cutoff) || !got.LearnedAt.Equal(e.LearnedAt) {
		t.Fatalf("Get = %+v, %v, %v", got, ok, err)
	}
}

func TestLearnStateMissingFileIsEmpty(t *testing.T) {
	l := LearnState{Path: filepath.Join(t.TempDir(), "learned.json")}
	_, ok, err := l.Get(testRepo, 1)
	if err != nil || ok {
		t.Fatalf("Get = ok %v, err %v; want false, nil", ok, err)
	}
}

func TestLearnStatePutKeepsOtherEntries(t *testing.T) {
	l := LearnState{Path: filepath.Join(t.TempDir(), "learned.json")}
	other := gh.RepoRef{Owner: "acme", Name: "gadgets"}
	a := LearnEntry{LearnedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	b := LearnEntry{LearnedAt: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)}
	if err := l.Put(testRepo, 1, a); err != nil {
		t.Fatal(err)
	}
	if err := l.Put(other, 1, b); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		r gh.RepoRef
		e LearnEntry
	}{{testRepo, a}, {other, b}} {
		got, ok, err := l.Get(c.r, 1)
		if err != nil || !ok || !got.LearnedAt.Equal(c.e.LearnedAt) {
			t.Fatalf("Get(%v) = %+v, %v, %v", c.r, got, ok, err)
		}
	}
}
