package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stephaneHerraiz/ghrun/internal/config"
)

func TestVersionString(t *testing.T) {
	if got := version(); !strings.HasPrefix(got, "ghrun") {
		t.Fatalf("version() = %q, want prefix %q", got, "ghrun")
	}
}

func TestBuildPRsUsesConfiguredStorePath(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Review.StorePath = "~/x"

	store, _, _, err := buildPRs(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, "x"); store.Dir != want {
		t.Errorf("store dir = %q, want %q", store.Dir, want)
	}
}

func TestBuildPRsDefaultsToCache(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	cfg := config.Default()
	cfg.Review.StorePath = ""

	store, learned, stateDir, err := buildPRs(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(cache, "ghrun", "reviews"); store.Dir != want {
		t.Errorf("store dir = %q, want %q", store.Dir, want)
	}
	if want := filepath.Join(cache, "ghrun", "prs"); stateDir != want {
		t.Errorf("state dir = %q, want %q", stateDir, want)
	}
	if want := filepath.Join(stateDir, "learned.json"); learned.Path != want {
		t.Errorf("learned path = %q, want %q", learned.Path, want)
	}
}
