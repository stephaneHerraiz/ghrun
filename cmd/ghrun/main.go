package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/stephaneHerraiz/ghrun/internal/config"
	"github.com/stephaneHerraiz/ghrun/internal/prs"
)

func version() string { return "ghrun dev" }

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// buildPRs resolves where the pull requests area keeps its files: the Claude
// review store (review.storePath, or the cache dir when empty), the state dir
// for per-PR scratch files, and the learned-PR state inside it.
func buildPRs(cfg config.Config) (prs.ReviewStore, prs.LearnState, string, error) {
	storePath := config.ExpandHome(cfg.Review.StorePath)
	if storePath == "" {
		p, err := config.ResolveReviewStorePath()
		if err != nil {
			return prs.ReviewStore{}, prs.LearnState{}, "", err
		}
		storePath = p
	}
	stateDir, err := config.ResolvePRStateDir()
	if err != nil {
		return prs.ReviewStore{}, prs.LearnState{}, "", err
	}
	learned := prs.LearnState{Path: filepath.Join(stateDir, "learned.json")}
	return prs.ReviewStore{Dir: storePath}, learned, stateDir, nil
}
