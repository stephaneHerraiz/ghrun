package gh

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// GitHub prices a GraphQL query by the nodes it may return: every nested
// connection costs one request per parent node, 100 requests = 1 point, out
// of 5000 points an hour shared with the user's own gh. Measured with
// rateLimit(dryRun:true){cost} on cli/cli: prsQuery 2, threadAuthorsQuery 1
// (up to 100 threads), prQuery 1.

// prFields is every field a row needs, review threads' last authors included.
// A comments(last:1) under reviewThreads(first:100) is 100 requests per PR,
// which is why the list reads them only where they matter (threadAuthorsQuery).
const prFields = `number title url isDraft state author{login} headRefOid mergedAt updatedAt reviewDecision
commits(last:1){nodes{commit{statusCheckRollup{state}}}}
reviewRequests(first:20){nodes{requestedReviewer{__typename ... on User{login}}}}
reviews(last:30){nodes{author{login} state submittedAt commit{oid}}}
reviewThreads(first:100){nodes{isResolved comments(last:1){nodes{author{__typename login}}}}}`

// filesField lists the paths a PR changes, only when $files is true: it costs
// one point more per list (measured on a repo with 50 open PRs). A PR changing
// more than 100 files is only seen through its first 100.
const filesField = `
files(first:100) @include(if:$files){nodes{path}}`

// openFields lists an open PR's review threads without their comments.
const openFields = `number title url isDraft state author{login} headRefOid mergedAt updatedAt reviewDecision
commits(last:1){nodes{commit{statusCheckRollup{state}}}}
reviewRequests(first:20){nodes{requestedReviewer{__typename ... on User{login}}}}
reviews(last:30){nodes{author{login} state submittedAt commit{oid}}}
reviewThreads(first:100){nodes{id isResolved}}` + filesField

// mergedFields is what classifies a merged PR: its author and reviews.
const mergedFields = `number title url isDraft state author{login} headRefOid mergedAt updatedAt reviewDecision
reviews(last:30){nodes{author{login} state submittedAt commit{oid}}}` + filesField

const prsQuery = `query($owner:String!,$name:String!,$files:Boolean!){rateLimit{remaining resetAt} viewer{login} repository(owner:$owner,name:$name){
open: pullRequests(states:OPEN, first:50, orderBy:{field:UPDATED_AT, direction:DESC}){nodes{` + openFields + `}}
merged: pullRequests(states:MERGED, first:30, orderBy:{field:UPDATED_AT, direction:DESC}){nodes{` + mergedFields + `}}
}}`

// threadAuthorsQuery reads the last comment's author of review threads by id;
// nodes(ids:) takes at most maxNodeIDs ids.
const threadAuthorsQuery = `query($ids:[ID!]!){rateLimit{remaining resetAt} nodes(ids:$ids){... on PullRequestReviewThread{
id comments(last:1){nodes{author{__typename login}}}}}}`

const maxNodeIDs = 100

// prQuery reads one pull request with every field of prFields.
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
		Nodes []jsonThread `json:"nodes"`
	} `json:"reviewThreads"`
	Files *struct {
		Nodes []struct {
			Path string `json:"path"`
		} `json:"nodes"`
	} `json:"files"`
}

// jsonThread is a review thread: id and isResolved in the list, the last
// comment in prQuery and threadAuthorsQuery.
type jsonThread struct {
	ID         string `json:"id"`
	IsResolved bool   `json:"isResolved"`
	Comments   struct {
		Nodes []struct {
			Author *jsonActor `json:"author"`
		} `json:"nodes"`
	} `json:"comments"`
}

// lastAuthor returns the login of the thread's last comment and whether it is
// a bot; "" when there is none.
func (t jsonThread) lastAuthor() (string, bool) {
	if len(t.Comments.Nodes) == 0 || t.Comments.Nodes[0].Author == nil {
		return "", false
	}
	a := t.Comments.Nodes[0].Author
	return a.Login, a.Typename == "Bot"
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
		t.LastAuthor, t.LastAuthorIsBot = n.lastAuthor()
		p.Threads = append(p.Threads, t)
	}
	if j.Files != nil {
		for _, f := range j.Files.Nodes {
			p.Files = append(p.Files, f.Path)
		}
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
// of repo, and the GraphQL budget left after reading them. Review threads are
// only filled for the viewer's own open PRs, the only ones whose unanswered
// threads need the viewer: one list query, plus one query for the last authors
// of their unresolved threads when there are any. withFiles also reads the
// paths each PR changes (PR.Files).
func (c *Client) ListPRs(repo RepoRef, mergedSince time.Time, withFiles bool) ([]PR, RateLimit, error) {
	out, err := c.graphql("ListPRs", prsQuery,
		"-F", "owner="+repo.Owner,
		"-F", "name="+repo.Name,
		"-F", "files="+strconv.FormatBool(withFiles))
	if err != nil {
		return nil, RateLimit{}, err
	}
	var resp struct {
		Data struct {
			RateLimit  RateLimit `json:"rateLimit"`
			Viewer     jsonLogin `json:"viewer"`
			Repository struct {
				Open   struct{ Nodes []jsonPR } `json:"open"`
				Merged struct{ Nodes []jsonPR } `json:"merged"`
			} `json:"repository"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		return nil, RateLimit{}, fmt.Errorf("parsing pull requests: %w", err)
	}
	viewer, rate := resp.Data.Viewer.Login, resp.Data.RateLimit

	var prs []PR
	var unresolved []string // thread ids on the viewer's own open PRs
	for _, j := range resp.Data.Repository.Open.Nodes {
		p := j.toPR(repo)
		p.Threads = nil
		if viewer != "" && p.Author == viewer {
			for _, t := range j.ReviewThreads.Nodes {
				if !t.IsResolved {
					unresolved = append(unresolved, t.ID)
				}
			}
		}
		prs = append(prs, p)
	}
	authors, err := c.threadAuthors(unresolved, &rate)
	if err != nil {
		return nil, RateLimit{}, err
	}
	for i, j := range resp.Data.Repository.Open.Nodes {
		if viewer == "" || prs[i].Author != viewer {
			continue
		}
		for _, t := range j.ReviewThreads.Nodes {
			if t.IsResolved {
				prs[i].Threads = append(prs[i].Threads, PRThreadSummary{Resolved: true})
				continue
			}
			prs[i].Threads = append(prs[i].Threads, authors[t.ID])
		}
	}
	for _, j := range resp.Data.Repository.Merged.Nodes {
		p := j.toPR(repo)
		if p.MergedAt.Before(mergedSince) {
			continue
		}
		prs = append(prs, p)
	}
	return prs, rate, nil
}

// threadAuthors returns, by thread id, the unresolved summary of each thread
// with its last comment's author, maxNodeIDs ids per query. rate is updated
// with the budget each query reports.
func (c *Client) threadAuthors(ids []string, rate *RateLimit) (map[string]PRThreadSummary, error) {
	got := map[string]PRThreadSummary{}
	for len(ids) > 0 {
		n := min(len(ids), maxNodeIDs)
		args := make([]string, 0, 2*n)
		for _, id := range ids[:n] {
			args = append(args, "-f", "ids[]="+id)
		}
		ids = ids[n:]
		out, err := c.graphql("ListPRs threads", threadAuthorsQuery, args...)
		if err != nil {
			return nil, err
		}
		var resp struct {
			Data struct {
				RateLimit RateLimit     `json:"rateLimit"`
				Nodes     []*jsonThread `json:"nodes"`
			} `json:"data"`
		}
		if err := json.Unmarshal(out, &resp); err != nil {
			return nil, fmt.Errorf("parsing review threads: %w", err)
		}
		*rate = resp.Data.RateLimit
		for _, t := range resp.Data.Nodes {
			if t == nil {
				continue
			}
			s := PRThreadSummary{}
			s.LastAuthor, s.LastAuthorIsBot = t.lastAuthor()
			got[t.ID] = s
		}
	}
	return got, nil
}
