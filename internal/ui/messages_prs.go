package ui

import (
	"fmt"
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
