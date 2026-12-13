//go:build unix

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stephaneHerraiz/ghrun/internal/gh"
	"github.com/stephaneHerraiz/ghrun/internal/prclaude"
	"github.com/stephaneHerraiz/ghrun/internal/prs"
)

func TestStopReviewsKillsRunningReviews(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		_, _ = prclaude.RunReview(ctx, bin, prclaude.Workspace{Dir: t.TempDir(), Kind: prclaude.WorkspaceClone}, "", "p",
			prclaude.Target{Repo: gh.RepoRef{Owner: "o", Name: "r"}, Number: 1, HeadSHA: "a"}, prs.ReviewStore{Dir: t.TempDir()})
	}()
	for deadline := time.Now().Add(5 * time.Second); prclaude.WaitReviews(0); {
		if time.Now().After(deadline) {
			t.Fatal("the review did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	start := time.Now()
	stopReviews(cancel)
	if !prclaude.WaitReviews(0) {
		t.Fatal("a review still runs after stopReviews")
	}
	if d := time.Since(start); d > reviewStopWait {
		t.Errorf("stopReviews took %v", d)
	}
}
