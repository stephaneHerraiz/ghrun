package ui

import (
	"context"
	"fmt"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stephaneHerraiz/ghrun/internal/config"
	"github.com/stephaneHerraiz/ghrun/internal/gh"
	"github.com/stephaneHerraiz/ghrun/internal/prclaude"
	"github.com/stephaneHerraiz/ghrun/internal/prs"
)

// prsLoadedMsg carries one favorite's pull requests. Loads are per repo so a
// failing repo leaves the others (and its own previous rows) on screen.
type prsLoadedMsg struct {
	repo gh.RepoRef
	prs  []gh.PR
	err  error
}

// viewerLoadedMsg carries the authenticated user's login. The App caches it
// before forwarding the message to the top screen.
type viewerLoadedMsg struct {
	login string
	err   error
}

// openPRDetailMsg asks the App to open the detail of a pull request.
type openPRDetailMsg struct{ row prs.Row }

// prKey identifies a pull request as "owner/name#number".
func prKey(repo gh.RepoRef, number int) string {
	return fmt.Sprintf("%s#%d", repo, number)
}

func loadViewerCmd(c GHClient) tea.Cmd {
	return func() tea.Msg {
		login, err := c.ViewerLogin()
		return viewerLoadedMsg{login: login, err: err}
	}
}

func loadPRsCmd(c GHClient, repo gh.RepoRef, mergedSince time.Time) tea.Cmd {
	return func() tea.Msg {
		list, err := c.ListPRs(repo, mergedSince)
		return prsLoadedMsg{repo: repo, prs: list, err: err}
	}
}

func openPRWebCmd(c GHClient, repo gh.RepoRef, number int) tea.Cmd {
	return func() tea.Msg { return actionDoneMsg{err: c.OpenPRWeb(repo, number)} }
}

// prChecksLoadedMsg carries a pull request's CI checks for its detail screen.
type prChecksLoadedMsg struct {
	repo   gh.RepoRef
	number int
	checks []gh.PRCheck
	err    error
}

// prFeedbackLoadedMsg carries a pull request's reviews, threads and
// conversation for its detail screen.
type prFeedbackLoadedMsg struct {
	repo     gh.RepoRef
	number   int
	feedback gh.PRFeedback
	err      error
}

// reviewLoadedMsg carries the text of a stored Claude review.
type reviewLoadedMsg struct {
	path string
	text string
	err  error
}

func loadPRChecksCmd(c GHClient, repo gh.RepoRef, number int) tea.Cmd {
	return func() tea.Msg {
		checks, err := c.PRChecks(repo, number)
		return prChecksLoadedMsg{repo: repo, number: number, checks: checks, err: err}
	}
}

func loadPRFeedbackCmd(c GHClient, repo gh.RepoRef, number int) tea.Cmd {
	return func() tea.Msg {
		fb, err := c.PRFeedback(repo, number)
		return prFeedbackLoadedMsg{repo: repo, number: number, feedback: fb, err: err}
	}
}

func loadReviewCmd(path string) tea.Cmd {
	return func() tea.Msg {
		b, err := os.ReadFile(path)
		return reviewLoadedMsg{path: path, text: string(b), err: err}
	}
}

// reviewRequestMsg asks the App to run a Claude review of row's PR at the
// head SHA the row holds. force skips the "a review for this head exists"
// confirmation.
type reviewRequestMsg struct {
	row   prs.Row
	force bool
}

// reviewConfirmMsg tells the screen that sent a request that an up-to-date
// review exists: it asks the user before re-running.
type reviewConfirmMsg struct{ key string }

// reviewDoneMsg reports a finished review of the PR keyed "owner/name#n".
type reviewDoneMsg struct {
	key  string
	meta prs.ReviewMeta
	err  error
}

// runReviewCmd runs a headless Claude review of row's PR at the head SHA the
// row holds (captured now, not when the review ends). ctx kills the run.
func runReviewCmd(ctx context.Context, cfg config.Config, store prs.ReviewStore, tmpDir string, row prs.Row) tea.Cmd {
	pr := row.PR
	t := prclaude.Target{Repo: pr.Repo, Number: pr.Number, URL: pr.URL, HeadSHA: pr.HeadSHA}
	k := prKey(pr.Repo, pr.Number)
	return func() tea.Msg {
		ws := prclaude.ResolveWorkspace(pr.Repo, cfg.PRs.Workspaces, cfg.Chat.CloneRoots)
		meta, err := prclaude.RunReview(ctx, cfg.Review.ClaudeCmd, ws, tmpDir, cfg.Review.Prompt, t, store)
		return reviewDoneMsg{key: k, meta: meta, err: err}
	}
}

// prRowLoadedMsg carries a fresh copy of one pull request for its detail
// screen; found is false when the repo's list no longer has it.
type prRowLoadedMsg struct {
	repo   gh.RepoRef
	number int
	pr     gh.PR
	found  bool
	err    error
}

// loadPRRowCmd re-reads one pull request through the repo's PR list.
func loadPRRowCmd(c GHClient, repo gh.RepoRef, number int, mergedSince time.Time) tea.Cmd {
	return func() tea.Msg {
		list, err := c.ListPRs(repo, mergedSince)
		msg := prRowLoadedMsg{repo: repo, number: number, err: err}
		for _, pr := range list {
			if pr.Number == number {
				msg.pr, msg.found = pr, true
				break
			}
		}
		return msg
	}
}
