package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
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
	rate gh.RateLimit // the GraphQL budget left after the load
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

func loadPRsCmd(c GHClient, repo gh.RepoRef, mergedSince time.Time, withFiles bool) tea.Cmd {
	return func() tea.Msg {
		list, rate, err := c.ListPRs(repo, mergedSince, withFiles)
		return prsLoadedMsg{repo: repo, prs: list, rate: rate, err: err}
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
// screen.
type prRowLoadedMsg struct {
	repo   gh.RepoRef
	number int
	pr     gh.PR
	err    error
}

// loadPRRowCmd re-reads one pull request alone: a single-PR query costs a
// fraction of the repo's whole list.
func loadPRRowCmd(c GHClient, repo gh.RepoRef, number int) tea.Cmd {
	return func() tea.Msg {
		pr, err := c.GetPR(repo, number)
		return prRowLoadedMsg{repo: repo, number: number, pr: pr, err: err}
	}
}

// prPreparedMsg ends the preparation of a PR chat or learn: msg is its
// outcome (the session to launch, an error or a note), note the footer notice
// shown meanwhile.
type prPreparedMsg struct {
	key  string
	note string
	msg  tea.Msg
}

// noteMsg puts a non-error notice in the footer.
type noteMsg struct{ text string }

// prChatRequestMsg asks the App to hand the terminal to claude to discuss
// row's pull request.
type prChatRequestMsg struct{ row prs.Row }

// learnRequestMsg asks the App to learn from the human review remarks of
// row's pull request. confirmed answers the "threads unanswered" question.
type learnRequestMsg struct {
	row       prs.Row
	confirmed bool
}

// learnConfirmMsg tells the screen that sent a learn request that the PR
// still has unanswered threads: it asks the user before learning.
type learnConfirmMsg struct {
	key        string
	unanswered int
}

// learnReadyMsg carries the claude learn session the App hands to
// tea.ExecProcess; cutoff is the newest remark it was given.
type learnReadyMsg struct {
	cmd    *exec.Cmd
	key    string
	cutoff time.Time
}

// learnDoneMsg reports that the learn session of the PR keyed "owner/name#n"
// ended; a nil err records the PR as learned up to cutoff.
type learnDoneMsg struct {
	key    string
	cutoff time.Time
	err    error
}

// learnConfirmText asks before learning from a PR whose threads are still
// being discussed.
func learnConfirmText(unanswered int) string {
	threads := "threads"
	if unanswered == 1 {
		threads = "thread"
	}
	return fmt.Sprintf("%d %s unanswered — L again to learn anyway", unanswered, threads)
}

// maxLearnCommits bounds the follow-up commits whose diff a learn fetches.
const maxLearnCommits = 20

// prChatCmd gathers a pull request's diff and feedback (best effort: a failed
// piece is passed empty) and builds the claude chat about it. feedback, when
// non-nil, is reused instead of fetched.
func prChatCmd(c GHClient, cfg config.Config, store prs.ReviewStore, baseDir, tmpDir string,
	row prs.Row, ws prclaude.Workspace, feedback *gh.PRFeedback) tea.Cmd {
	pr := row.PR
	t := prclaude.Target{Repo: pr.Repo, Number: pr.Number, URL: pr.URL, HeadSHA: pr.HeadSHA}
	return func() tea.Msg {
		diff, _ := c.PRDiff(pr.Repo, pr.Number)
		var fb gh.PRFeedback
		if feedback != nil {
			fb = *feedback
		} else if got, err := c.PRFeedback(pr.Repo, pr.Number); err == nil {
			fb = got
		}
		reviewPath, _, _ := store.Latest(pr.Repo, pr.Number)
		s, err := prclaude.PrepareChat(baseDir, t, ws, diff, fb, reviewPath)
		if err != nil {
			return errMsg{err: fmt.Errorf("chat: %w", err)}
		}
		cmd, err := prclaude.Command(cfg.Chat.ClaudeCmd, s, tmpDir)
		if err != nil {
			return errMsg{err: fmt.Errorf("chat: %w", err)}
		}
		return chatReadyMsg{cmd: cmd}
	}
}

// prLearnCmd gathers the PR's description and diff, the remarks newer than
// its learn cutoff and the diffs of the commits that followed them, and builds
// the claude learn session. A PR already learned from with no new remark has
// nothing new; one never learned from is learned from its own changes.
// feedback, when non-nil, is reused instead of fetched.
func prLearnCmd(c GHClient, cfg config.Config, learned prs.LearnState, baseDir, tmpDir string,
	row prs.Row, ws prclaude.Workspace, feedback *gh.PRFeedback) tea.Cmd {
	pr := row.PR
	t := prclaude.Target{Repo: pr.Repo, Number: pr.Number, URL: pr.URL, HeadSHA: pr.HeadSHA}
	k := prKey(pr.Repo, pr.Number)
	return func() tea.Msg {
		fail := func(err error) tea.Msg { return errMsg{err: fmt.Errorf("learn: %w", err)} }
		var fb gh.PRFeedback
		if feedback != nil {
			fb = *feedback
		} else {
			got, err := c.PRFeedback(pr.Repo, pr.Number)
			if err != nil {
				return fail(err)
			}
			fb = got
		}
		entry, learnedBefore, err := learned.Get(pr.Repo, pr.Number)
		if err != nil {
			return fail(err)
		}
		remarks := prclaude.Gather(fb, entry.Cutoff, cfg.Learn.IgnoreAuthors)
		if len(remarks) == 0 && learnedBefore {
			return noteMsg{text: "nothing new to learn on " + k}
		}
		prDiff, _ := c.PRDiff(pr.Repo, pr.Number) // as for chat: a missing diff leaves the description and remarks
		diffs := map[string]string{}
		for _, r := range remarks {
			for _, fu := range r.FollowUps {
				if _, seen := diffs[fu.OID]; seen || len(diffs) == maxLearnCommits {
					continue
				}
				d, err := c.CommitDiff(pr.Repo, fu.OID)
				if err != nil {
					d = "" // skipped, not fatal; still counted so it is fetched once
				}
				diffs[fu.OID] = d
			}
		}
		changes := prclaude.PRChanges{Title: fb.Title, Author: pr.Author, State: pr.State, Body: fb.Body, Diff: prDiff}
		s, err := prclaude.PrepareLearn(baseDir, t, ws, changes, remarks, diffs, 0)
		if errors.Is(err, prclaude.ErrNothingToLearn) {
			return noteMsg{text: "nothing to learn on " + k}
		}
		if err != nil {
			return fail(err)
		}
		cmd, err := prclaude.Command(cfg.Learn.ClaudeCmd, s, tmpDir)
		if err != nil {
			return fail(err)
		}
		cutoff := entry.Cutoff
		if n := prclaude.NewestRemark(remarks); n.After(cutoff) {
			cutoff = n
		}
		return learnReadyMsg{cmd: cmd, key: k, cutoff: cutoff}
	}
}

// parsePRKey splits a prKey back into its repo and number.
func parsePRKey(k string) (gh.RepoRef, int, error) {
	repo, num, ok := strings.Cut(k, "#")
	if !ok {
		return gh.RepoRef{}, 0, fmt.Errorf("invalid pull request key %q", k)
	}
	r, err := gh.ParseRepoRef(repo)
	if err != nil {
		return gh.RepoRef{}, 0, err
	}
	n, err := strconv.Atoi(num)
	if err != nil {
		return gh.RepoRef{}, 0, fmt.Errorf("invalid pull request key %q", k)
	}
	return r, n, nil
}
