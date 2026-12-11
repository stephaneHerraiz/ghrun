package prclaude

import (
	"testing"
	"time"

	"github.com/stephaneHerraiz/ghrun/internal/gh"
)

var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func at(h int) time.Time { return t0.Add(time.Duration(h) * time.Hour) }

func cm(author, body string, h int) gh.Comment {
	return gh.Comment{Author: author, Body: body, CreatedAt: at(h)}
}

func TestGatherKeepsEveryHumanRemark(t *testing.T) {
	fb := gh.PRFeedback{
		Author:       "me",
		Reviews:      []gh.ReviewSummary{{Comment: cm("bob", "please split", 1), State: "CHANGES_REQUESTED"}, {Comment: cm("bob", "  ", 2)}},
		Threads:      []gh.Thread{{Path: "a.go", Line: 3, DiffHunk: "@@", Comments: []gh.Comment{cm("alice", "rename", 3)}}},
		Conversation: []gh.Comment{cm("me", "done", 4), cm("carol", "thanks", 5)},
	}
	got := Gather(fb, time.Time{}, nil)
	kinds := make([]string, len(got))
	for i, r := range got {
		kinds[i] = r.Kind + ":" + r.Author
	}
	want := []string{"review:bob", "thread:alice", "conversation:me", "conversation:carol"}
	if len(kinds) != len(want) {
		t.Fatalf("got %v, want %v", kinds, want)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("got %v, want %v", kinds, want)
		}
	}
	if got[1].Path != "a.go" || got[1].Line != 3 || got[1].DiffHunk != "@@" {
		t.Errorf("thread fields: %+v", got[1])
	}
}

// A review the PR's author posted on their own PR (for example a Claude review
// pasted under their account), answered by "fixed in <sha>", is a lesson too.
func TestGatherKeepsTheAuthorsSelfReview(t *testing.T) {
	fb := gh.PRFeedback{
		Author: "dave",
		Threads: []gh.Thread{{Path: "graphql.ts", Line: 9, Comments: []gh.Comment{
			cm("dave", "Important — silent failure", 1), cm("dave", "Fixed in fd3f926", 2)}}},
		Conversation: []gh.Comment{cm("dave", "PR review: needs work", 1)},
	}
	got := Gather(fb, time.Time{}, nil)
	if len(got) != 2 {
		t.Fatalf("got %d remarks, want the thread and the conversation review: %+v", len(got), got)
	}
	if th := got[0]; th.Kind != "thread" || len(th.Replies) != 1 {
		t.Errorf("thread remark with its reply: %+v", th)
	}
}

func TestGatherEmptyWhenOnlyBots(t *testing.T) {
	bot := gh.Comment{Author: "ci", IsBot: true, Body: "x", CreatedAt: at(1)}
	fb := gh.PRFeedback{Author: "me", Conversation: []gh.Comment{bot},
		Threads: []gh.Thread{{Comments: []gh.Comment{bot}}}}
	if got := Gather(fb, time.Time{}, nil); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestGatherHonorsIgnoreAuthorsCaseInsensitive(t *testing.T) {
	fb := gh.PRFeedback{Author: "me", Conversation: []gh.Comment{cm("Copilot", "x", 1), cm("bob", "y", 2)}}
	got := Gather(fb, time.Time{}, []string{"copilot"})
	if len(got) != 1 || got[0].Author != "bob" {
		t.Fatalf("got %+v", got)
	}
}

func TestGatherHonorsCutoff(t *testing.T) {
	fb := gh.PRFeedback{Author: "me", Conversation: []gh.Comment{cm("bob", "old", 1), cm("bob", "at", 2), cm("bob", "new", 3)}}
	got := Gather(fb, at(2), nil)
	if len(got) != 1 || got[0].Body != "new" {
		t.Fatalf("got %+v", got)
	}
}

func TestGatherThreadRepliesAttached(t *testing.T) {
	th := gh.Thread{Path: "a.go", Resolved: true, Comments: []gh.Comment{cm("bob", "why?", 1), cm("me", "because", 2), cm("bob", "ok", 3)}}
	got := Gather(gh.PRFeedback{Author: "me", Threads: []gh.Thread{th}}, time.Time{}, nil)
	if len(got) != 1 {
		t.Fatalf("got %+v", got)
	}
	if len(got[0].Replies) != 2 || got[0].Replies[0].Body != "because" || !got[0].Resolved {
		t.Errorf("remark: %+v", got[0])
	}
	// first comment not qualifying (a bot's) -> no remark
	th2 := gh.Thread{Comments: []gh.Comment{{Author: "sonar", Body: "smell", CreatedAt: at(1), IsBot: true}, cm("bob", "reply", 2)}}
	if got := Gather(gh.PRFeedback{Author: "me", Threads: []gh.Thread{th2}}, time.Time{}, nil); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestGatherDropsIgnoredAuthorsFromReplies(t *testing.T) {
	th := gh.Thread{Path: "a.go", Comments: []gh.Comment{cm("bob", "why?", 1), cm("Copilot", "IGNORED", 2), cm("me", "because", 3)}}
	got := Gather(gh.PRFeedback{Author: "me", Threads: []gh.Thread{th}}, time.Time{}, []string{"copilot"})
	if len(got) != 1 {
		t.Fatalf("got %+v", got)
	}
	if len(got[0].Replies) != 1 || got[0].Replies[0].Body != "because" {
		t.Errorf("replies: %+v", got[0].Replies)
	}
	if len(th.Comments) != 3 {
		t.Errorf("feedback modified: %+v", th.Comments)
	}
}

func TestGatherFollowUpsAfterRemarkCapped(t *testing.T) {
	var commits []gh.PRCommit
	for h := 0; h <= 8; h++ {
		commits = append(commits, gh.PRCommit{OID: string(rune('a' + h)), CommittedAt: at(h)})
	}
	for i, j := 0, len(commits)-1; i < j; i, j = i+1, j-1 { // shuffle: newest first
		commits[i], commits[j] = commits[j], commits[i]
	}
	commits[0], commits[4] = commits[4], commits[0]
	fb := gh.PRFeedback{Author: "me", Conversation: []gh.Comment{cm("bob", "fix", 2)}, Commits: commits}
	got := Gather(fb, time.Time{}, nil)
	if len(got) != 1 || len(got[0].FollowUps) != 5 {
		t.Fatalf("got %+v", got)
	}
	for i, want := range []string{"d", "e", "f", "g", "h"} {
		if got[0].FollowUps[i].OID != want {
			t.Errorf("followups: %+v", got[0].FollowUps)
			break
		}
	}
}

func TestGatherSortedByCreatedAt(t *testing.T) {
	fb := gh.PRFeedback{Author: "me",
		Conversation: []gh.Comment{cm("bob", "first", 1)},
		Threads:      []gh.Thread{{Comments: []gh.Comment{cm("bob", "second", 3)}}},
		Reviews:      []gh.ReviewSummary{{Comment: cm("bob", "third", 5)}}}
	got := Gather(fb, time.Time{}, nil)
	if len(got) != 3 || got[0].Body != "first" || got[1].Body != "second" || got[2].Body != "third" {
		t.Fatalf("got %+v", got)
	}
}

func TestNewestRemark(t *testing.T) {
	if !NewestRemark(nil).IsZero() {
		t.Error("empty should be zero")
	}
	rs := []Remark{{CreatedAt: at(1)}, {CreatedAt: at(5)}, {CreatedAt: at(3)}}
	if !NewestRemark(rs).Equal(at(5)) {
		t.Error("newest wrong")
	}
}
