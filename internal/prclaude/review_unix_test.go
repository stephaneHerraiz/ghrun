//go:build unix

package prclaude

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stephaneHerraiz/ghrun/internal/prs"
)

// gone reports whether pid no longer runs (absent, or a zombie left to init).
func gone(pid int) bool {
	if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
		return true
	}
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	return err == nil && strings.Contains(string(b), ") Z ")
}

func TestCancelledReviewKillsItsWholeProcessGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	// claude starts a child of its own and waits for it, like a tool call.
	bin := fakeClaude(t, "sleep 30 &\necho $! > "+pidFile+"\nwait")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = RunReview(ctx, bin, Workspace{Dir: t.TempDir(), Kind: WorkspaceClone}, "", "p",
			Target{Repo: repo, Number: 1, HeadSHA: "a"}, prs.ReviewStore{Dir: t.TempDir()})
	}()
	var pid int
	for deadline := time.Now().Add(5 * time.Second); pid == 0; {
		if b, err := os.ReadFile(pidFile); err == nil && strings.TrimSpace(string(b)) != "" {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		}
		if time.Now().After(deadline) {
			t.Fatal("the fake claude did not start its child")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if WaitReviews(50 * time.Millisecond) {
		t.Error("WaitReviews must report the running review")
	}

	start := time.Now()
	cancel()
	if !WaitReviews(2 * time.Second) {
		t.Fatal("the cancelled review did not end within 2s")
	}
	<-done
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("the review took %v to end", d)
	}
	for deadline := time.Now().Add(2 * time.Second); !gone(pid); {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatal("the review's child outlived it")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
