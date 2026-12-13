package prclaude

import (
	"sort"
	"strings"
	"time"

	"github.com/stephaneHerraiz/ghrun/internal/gh"
)

const maxFollowUps = 5

// Remark is one human review remark, with the commits that followed it.
type Remark struct {
	Kind         string // "review" | "thread" | "conversation"
	Author, Body string
	CreatedAt    time.Time
	Path         string
	Line         int
	DiffHunk     string
	Replies      []gh.Comment
	Resolved     bool
	FollowUps    []gh.PRCommit // commits after CreatedAt, oldest first
}

// Gather extracts the human review remarks of a pull request, whoever wrote
// them: reviewers, the viewer, or the author reviewing their own PR. Bots,
// ignored authors, comments not after cutoff and empty bodies are dropped;
// ignored authors are dropped from thread replies too.
// Remarks are sorted by CreatedAt ascending.
func Gather(fb gh.PRFeedback, cutoff time.Time, ignore []string) []Remark {
	ignored := func(author string) bool {
		for _, ig := range ignore {
			if strings.EqualFold(ig, author) {
				return true
			}
		}
		return false
	}
	ok := func(c gh.Comment) bool {
		return !c.IsBot && c.CreatedAt.After(cutoff) && strings.TrimSpace(c.Body) != "" && !ignored(c.Author)
	}
	var out []Remark
	for _, r := range fb.Reviews {
		if ok(r.Comment) {
			out = append(out, Remark{Kind: "review", Author: r.Author, Body: r.Body, CreatedAt: r.CreatedAt})
		}
	}
	for _, th := range fb.Threads {
		if len(th.Comments) == 0 || !ok(th.Comments[0]) {
			continue
		}
		c := th.Comments[0]
		var replies []gh.Comment
		for _, r := range th.Comments[1:] {
			if !ignored(r.Author) {
				replies = append(replies, r)
			}
		}
		out = append(out, Remark{Kind: "thread", Author: c.Author, Body: c.Body, CreatedAt: c.CreatedAt,
			Path: th.Path, Line: th.Line, DiffHunk: th.DiffHunk, Replies: replies, Resolved: th.Resolved})
	}
	for _, c := range fb.Conversation {
		if ok(c) {
			out = append(out, Remark{Kind: "conversation", Author: c.Author, Body: c.Body, CreatedAt: c.CreatedAt})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	commits := append([]gh.PRCommit(nil), fb.Commits...)
	sort.SliceStable(commits, func(i, j int) bool { return commits[i].CommittedAt.Before(commits[j].CommittedAt) })
	for i := range out {
		for _, c := range commits {
			if len(out[i].FollowUps) == maxFollowUps {
				break
			}
			if c.CommittedAt.After(out[i].CreatedAt) {
				out[i].FollowUps = append(out[i].FollowUps, c)
			}
		}
	}
	return out
}

// NewestRemark returns the latest CreatedAt of rs, or the zero time when empty.
func NewestRemark(rs []Remark) time.Time {
	var newest time.Time
	for _, r := range rs {
		if r.CreatedAt.After(newest) {
			newest = r.CreatedAt
		}
	}
	return newest
}
