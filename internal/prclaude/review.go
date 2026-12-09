package prclaude

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/stephaneHerraiz/ghrun/internal/gh"
	"github.com/stephaneHerraiz/ghrun/internal/prs"
)

// Target is the pull request being reviewed.
type Target struct {
	Repo    gh.RepoRef
	Number  int
	URL     string
	HeadSHA string
}

// ExpandPrompt substitutes {url}, {repo}, {number} and {headSHA}.
func ExpandPrompt(tpl string, t Target) string {
	return strings.NewReplacer(
		"{url}", t.URL,
		"{repo}", t.Repo.String(),
		"{number}", strconv.Itoa(t.Number),
		"{headSHA}", t.HeadSHA,
	).Replace(tpl)
}

// ReviewArgs is the argv after the claude binary. The read-only guarantee
// comes from these flags, not from the prompt: dontAsk denies anything not
// pre-allowed, and --strict-mcp-config without --mcp-config drops every MCP
// server (some can write elsewhere).
func ReviewArgs(prompt string) []string {
	return []string{
		"-p", prompt,
		"--permission-mode", "dontAsk",
		"--strict-mcp-config",
		"--tools", "Read,Grep,Glob,Bash,Skill,Agent",
		"--allowedTools", "Read", "Grep", "Glob", "Skill", "Agent",
		"Bash(gh pr view:*)", "Bash(gh pr diff:*)", "Bash(gh pr checks:*)",
		"Bash(git log:*)", "Bash(git show:*)", "Bash(git diff:*)",
		"Bash(git grep:*)", "Bash(git ls-files:*)", "Bash(git blame:*)",
		"--disallowedTools", "Edit", "Write", "NotebookEdit",
		"Bash(git push:*)", "Bash(git checkout:*)", "Bash(git switch:*)",
		"Bash(git fetch:*)", "Bash(gh pr comment:*)", "Bash(gh pr review:*)",
		"Bash(gh pr merge:*)", "Bash(gh api:*)",
	}
}

// ReviewCommand builds the headless review command. It runs in the workspace,
// or in tmpDir when there is none. Cancelling ctx kills the process.
func ReviewCommand(ctx context.Context, claudeCmd string, ws Workspace, tmpDir, prompt string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, claudeCmd, ReviewArgs(prompt)...)
	cmd.Dir = ws.Dir
	if ws.Kind == WorkspaceNone {
		cmd.Dir = tmpDir
	}
	return cmd
}

// RunReview runs the review and stores its combined output. A non-zero exit
// is recorded in the returned meta, not returned as an error; an error means
// the process could not start or the result could not be saved.
func RunReview(ctx context.Context, claudeCmd string, ws Workspace, tmpDir string, cfgPrompt string, t Target, store prs.ReviewStore) (prs.ReviewMeta, error) {
	if ws.Kind == WorkspaceNone {
		if err := os.MkdirAll(tmpDir, 0o755); err != nil {
			return prs.ReviewMeta{}, err
		}
	}
	cmd := ReviewCommand(ctx, claudeCmd, ws, tmpDir, ExpandPrompt(cfgPrompt, t))
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out

	meta := prs.ReviewMeta{
		HeadSHA:       t.HeadSHA,
		Started:       time.Now(),
		Command:       append([]string{claudeCmd}, ReviewArgs(ExpandPrompt(cfgPrompt, t))...),
		Workspace:     cmd.Dir,
		WorkspaceKind: string(ws.Kind),
	}
	if err := cmd.Start(); err != nil {
		return prs.ReviewMeta{}, err
	}
	err := cmd.Wait()
	meta.Ended = time.Now()
	if err != nil {
		meta.ExitCode = -1 // killed by signal or wait failure
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			meta.ExitCode = ee.ExitCode()
		}
	}
	if err := store.Save(t.Repo, t.Number, meta, out.Bytes()); err != nil {
		return meta, err
	}
	return meta, nil
}
