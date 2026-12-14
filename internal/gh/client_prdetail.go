package gh

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const feedbackQuery = `query($owner:String!,$name:String!,$number:Int!){repository(owner:$owner,name:$name){pullRequest(number:$number){
title body author{__typename login}
reviews(first:100){nodes{author{__typename login} state body submittedAt}}
reviewThreads(first:100){nodes{isResolved isOutdated path line originalLine
comments(first:50){nodes{author{__typename login} body createdAt diffHunk}}}}
comments(first:100){nodes{author{__typename login} body createdAt}}
commits(first:250){nodes{commit{oid message committedDate}}}
}}}`

var actionsRunRE = regexp.MustCompile(`/actions/runs/(\d+)`)

// PRChecks returns the CI checks of a pull request. gh exits with status 8
// while checks are pending, and with status 1 and "no checks reported" when
// the PR has none; neither is an error.
func (c *Client) PRChecks(repo RepoRef, number int) ([]PRCheck, error) {
	out, err := c.run.Exec("pr", "checks", strconv.Itoa(number), "-R", repo.String(),
		"--json", "name,state,link,workflow")
	if err != nil && strings.Contains(err.Error(), "no checks reported") {
		return []PRCheck{}, nil
	}
	if err != nil && !(strings.Contains(err.Error(), "exit status 8") && len(out) > 0) {
		return nil, err
	}
	var raw []struct {
		Name, State, Link, Workflow string
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("parsing checks: %w", err)
	}
	checks := make([]PRCheck, 0, len(raw))
	for _, r := range raw {
		ck := PRCheck{Name: r.Name, State: r.State, Workflow: r.Workflow, Link: r.Link}
		if m := actionsRunRE.FindStringSubmatch(r.Link); m != nil {
			ck.RunID, _ = strconv.ParseInt(m[1], 10, 64)
		}
		checks = append(checks, ck)
	}
	return checks, nil
}

type jsonActor struct {
	Typename string `json:"__typename"`
	Login    string `json:"login"`
}

func toComment(a *jsonActor, body string, at time.Time) Comment {
	cm := Comment{Author: "ghost", Body: body, CreatedAt: at}
	if a != nil {
		cm.Author = a.Login
		cm.IsBot = a.Typename == "Bot"
	}
	return cm
}

// PRFeedback fetches reviews, review threads, conversation and commits of a
// pull request in a single GraphQL call.
func (c *Client) PRFeedback(repo RepoRef, number int) (PRFeedback, error) {
	out, err := c.graphql("PRFeedback", feedbackQuery,
		"-F", "owner="+repo.Owner,
		"-F", "name="+repo.Name,
		"-F", "number="+strconv.Itoa(number))
	if err != nil {
		return PRFeedback{}, err
	}
	var resp struct {
		Data struct {
			Repository struct {
				PullRequest *struct {
					Title   string     `json:"title"`
					Body    string     `json:"body"`
					Author  *jsonActor `json:"author"`
					Reviews struct {
						Nodes []struct {
							Author      *jsonActor `json:"author"`
							State       string     `json:"state"`
							Body        string     `json:"body"`
							SubmittedAt time.Time  `json:"submittedAt"`
						} `json:"nodes"`
					} `json:"reviews"`
					ReviewThreads struct {
						Nodes []struct {
							IsResolved   bool   `json:"isResolved"`
							IsOutdated   bool   `json:"isOutdated"`
							Path         string `json:"path"`
							Line         *int   `json:"line"`
							OriginalLine *int   `json:"originalLine"`
							Comments     struct {
								Nodes []struct {
									Author    *jsonActor `json:"author"`
									Body      string     `json:"body"`
									CreatedAt time.Time  `json:"createdAt"`
									DiffHunk  string     `json:"diffHunk"`
								} `json:"nodes"`
							} `json:"comments"`
						} `json:"nodes"`
					} `json:"reviewThreads"`
					Comments struct {
						Nodes []struct {
							Author    *jsonActor `json:"author"`
							Body      string     `json:"body"`
							CreatedAt time.Time  `json:"createdAt"`
						} `json:"nodes"`
					} `json:"comments"`
					Commits struct {
						Nodes []struct {
							Commit struct {
								OID           string    `json:"oid"`
								Message       string    `json:"message"`
								CommittedDate time.Time `json:"committedDate"`
							} `json:"commit"`
						} `json:"nodes"`
					} `json:"commits"`
				} `json:"pullRequest"`
			} `json:"repository"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		return PRFeedback{}, fmt.Errorf("parsing pull request feedback: %w", err)
	}
	pr := resp.Data.Repository.PullRequest
	if pr == nil {
		return PRFeedback{}, errors.New("pull request not found")
	}
	fb := PRFeedback{Title: pr.Title, Body: pr.Body}
	if pr.Author != nil {
		fb.Author = pr.Author.Login
	}
	for _, n := range pr.Reviews.Nodes {
		fb.Reviews = append(fb.Reviews, ReviewSummary{Comment: toComment(n.Author, n.Body, n.SubmittedAt), State: n.State})
	}
	for _, n := range pr.ReviewThreads.Nodes {
		t := Thread{Path: n.Path, Resolved: n.IsResolved, Outdated: n.IsOutdated}
		switch {
		case n.Line != nil:
			t.Line = *n.Line
		case n.OriginalLine != nil:
			t.Line = *n.OriginalLine
		}
		for i, cn := range n.Comments.Nodes {
			if i == 0 {
				t.DiffHunk = cn.DiffHunk
			}
			t.Comments = append(t.Comments, toComment(cn.Author, cn.Body, cn.CreatedAt))
		}
		fb.Threads = append(fb.Threads, t)
	}
	for _, n := range pr.Comments.Nodes {
		fb.Conversation = append(fb.Conversation, toComment(n.Author, n.Body, n.CreatedAt))
	}
	for _, n := range pr.Commits.Nodes {
		fb.Commits = append(fb.Commits, PRCommit{OID: n.Commit.OID, Message: n.Commit.Message, CommittedAt: n.Commit.CommittedDate})
	}
	return fb, nil
}

// PRDiff returns the unified diff of a pull request.
func (c *Client) PRDiff(repo RepoRef, number int) (string, error) {
	out, err := c.run.Exec("pr", "diff", strconv.Itoa(number), "-R", repo.String())
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// CommitDiff returns the unified diff of one commit.
func (c *Client) CommitDiff(repo RepoRef, sha string) (string, error) {
	out, err := c.run.Exec("api", fmt.Sprintf("repos/%s/%s/commits/%s", repo.Owner, repo.Name, sha),
		"-H", "Accept: application/vnd.github.diff")
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// OpenPRWeb opens a pull request in the browser.
func (c *Client) OpenPRWeb(repo RepoRef, number int) error {
	_, err := c.run.Exec("pr", "view", strconv.Itoa(number), "-R", repo.String(), "--web")
	return err
}
