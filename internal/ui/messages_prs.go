package ui

import (
	"fmt"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stephaneHerraiz/ghrun/internal/gh"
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
