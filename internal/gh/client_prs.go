package gh

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const prFields = `number title url isDraft state author{login} headRefOid mergedAt updatedAt reviewDecision
commits(last:1){nodes{commit{statusCheckRollup{state}}}}
reviewRequests(first:20){nodes{requestedReviewer{__typename ... on User{login}}}}
reviews(last:30){nodes{author{login} state submittedAt commit{oid}}}
reviewThreads(first:100){nodes{isResolved comments(last:1){nodes{author{__typename login}}}}}`

const prsQuery = `query($owner:String!,$name:String!){repository(owner:$owner,name:$name){
open: pullRequests(states:OPEN, first:50, orderBy:{field:UPDATED_AT, direction:DESC}){nodes{` + prFields + `}}
merged: pullRequests(states:MERGED, first:30, orderBy:{field:UPDATED_AT, direction:DESC}){nodes{` + prFields + `}}
}}`

// prQuery reads one pull request, with every field of prFields: about one
// point of the GraphQL budget.
const prQuery = `query($owner:String!,$name:String!,$number:Int!){repository(owner:$owner,name:$name){
pullRequest(number:$number){` + prFields + `}}}`

type jsonLogin struct {
	Login string `json:"login"`
}

type jsonPR struct {
	Number         int        `json:"number"`
	Title          string     `json:"title"`
	URL            string     `json:"url"`
	IsDraft        bool       `json:"isDraft"`
	State          string     `json:"state"`
	Author         *jsonLogin `json:"author"`
	HeadRefOid     string     `json:"headRefOid"`
	MergedAt       *time.Time `json:"mergedAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
	ReviewDecision *string    `json:"reviewDecision"`
	Commits        struct {
		Nodes []struct {
			Commit struct {
				StatusCheckRollup *struct {
					State string `json:"state"`
				} `json:"statusCheckRollup"`
			} `json:"commit"`
		} `json:"nodes"`
	} `json:"commits"`
	ReviewRequests struct {
		Nodes []struct {
			RequestedReviewer *struct {
				Typename string `json:"__typename"`
				Login    string `json:"login"`
			} `json:"requestedReviewer"`
		} `json:"nodes"`
	} `json:"reviewRequests"`
	Reviews struct {
		Nodes []struct {
			Author      *jsonLogin `json:"author"`
			State       string     `json:"state"`
			SubmittedAt time.Time  `json:"submittedAt"`
			Commit      *struct {
				OID string `json:"oid"`
			} `json:"commit"`
		} `json:"nodes"`
	} `json:"reviews"`
	ReviewThreads struct {
		Nodes []struct {
			IsResolved bool `json:"isResolved"`
			Comments   struct {
				Nodes []struct {
					Author *struct {
						Typename string `json:"__typename"`
						Login    string `json:"login"`
					} `json:"author"`
				} `json:"nodes"`
			} `json:"comments"`
		} `json:"nodes"`
	} `json:"reviewThreads"`
}

func (j jsonPR) toPR(repo RepoRef) PR {
	p := PR{
		Repo: repo, Number: j.Number, Title: j.Title, URL: j.URL, Draft: j.IsDraft,
		State: j.State, HeadSHA: j.HeadRefOid, UpdatedAt: j.UpdatedAt,
	}
	if j.Author != nil {
		p.Author = j.Author.Login
	}
	if j.MergedAt != nil {
		p.MergedAt = *j.MergedAt
	}
	if j.ReviewDecision != nil {
		p.ReviewDecision = *j.ReviewDecision
	}
	if len(j.Commits.Nodes) > 0 {
		c := j.Commits.Nodes[0].Commit
		if c.StatusCheckRollup != nil {
			p.CIState = c.StatusCheckRollup.State
		}
	}
	for _, n := range j.ReviewRequests.Nodes {
		if r := n.RequestedReviewer; r != nil && r.Typename == "User" {
			p.RequestedReviewers = append(p.RequestedReviewers, r.Login)
		}
	}
	for _, n := range j.Reviews.Nodes {
		r := PRReview{State: n.State, SubmittedAt: n.SubmittedAt}
		if n.Author != nil {
			r.Author = n.Author.Login
		}
		if n.Commit != nil {
			r.CommitOID = n.Commit.OID
		}
		p.Reviews = append(p.Reviews, r)
	}
	for _, n := range j.ReviewThreads.Nodes {
		t := PRThreadSummary{Resolved: n.IsResolved}
		if len(n.Comments.Nodes) > 0 {
			if a := n.Comments.Nodes[0].Author; a != nil {
				t.LastAuthor = a.Login
				t.LastAuthorIsBot = a.Typename == "Bot"
			}
		}
		p.Threads = append(p.Threads, t)
	}
	return p
}

// ViewerLogin returns the login of the authenticated user.
func (c *Client) ViewerLogin() (string, error) {
	out, err := c.run.Exec("api", "user", "-q", ".login")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// GetPR reads one pull request, with the same data as a ListPRs row and the
// review threads of any author's PR.
func (c *Client) GetPR(repo RepoRef, number int) (PR, error) {
	out, err := c.graphql("GetPR", prQuery,
		"-F", "owner="+repo.Owner,
		"-F", "name="+repo.Name,
		"-F", "number="+strconv.Itoa(number))
	if err != nil {
		return PR{}, err
	}
	var resp struct {
		Data struct {
			Repository struct {
				PullRequest *jsonPR `json:"pullRequest"`
			} `json:"repository"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		return PR{}, fmt.Errorf("parsing pull request: %w", err)
	}
	if resp.Data.Repository.PullRequest == nil {
		return PR{}, fmt.Errorf("pull request %s#%d not found", repo, number)
	}
	return resp.Data.Repository.PullRequest.toPR(repo), nil
}

// ListPRs returns open PRs and recently merged ones (mergedAt >= mergedSince)
// of repo, using a single GraphQL call.
func (c *Client) ListPRs(repo RepoRef, mergedSince time.Time) ([]PR, error) {
	out, err := c.graphql("ListPRs", prsQuery,
		"-F", "owner="+repo.Owner,
		"-F", "name="+repo.Name)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Data struct {
			Repository struct {
				Open   struct{ Nodes []jsonPR } `json:"open"`
				Merged struct{ Nodes []jsonPR } `json:"merged"`
			} `json:"repository"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		return nil, fmt.Errorf("parsing pull requests: %w", err)
	}
	var prs []PR
	for _, j := range resp.Data.Repository.Open.Nodes {
		prs = append(prs, j.toPR(repo))
	}
	for _, j := range resp.Data.Repository.Merged.Nodes {
		p := j.toPR(repo)
		if p.MergedAt.Before(mergedSince) {
			continue
		}
		prs = append(prs, p)
	}
	return prs, nil
}
