package prs

import (
	"testing"
	"time"

	"github.com/stephaneHerraiz/ghrun/internal/gh"
)

var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func open(author string) gh.PR {
	return gh.PR{Number: 1, Author: author, State: "OPEN", HeadSHA: "new"}
}

func TestClassifyMineCIFailing(t *testing.T) {
	pr := open("me")
	pr.CIState = "FAILURE"
	r := Classify(pr, "me")
	if r.Group != GroupMine || !r.NeedsMe || len(r.Reasons) != 1 || r.Reasons[0] != "CI failing" {
		t.Fatalf("got %+v", r)
	}
	pr.CIState = "ERROR"
	pr.ReviewDecision = "CHANGES_REQUESTED"
	r = Classify(pr, "me")
	if len(r.Reasons) != 2 || r.Reasons[1] != "changes requested" {
		t.Fatalf("got %+v", r.Reasons)
	}
	pr.CIState, pr.ReviewDecision = "SUCCESS", ""
	if r = Classify(pr, "me"); r.NeedsMe || r.Group != GroupMine {
		t.Fatalf("got %+v", r)
	}
}

func TestClassifyMineUnansweredIgnoresAuthorAndBots(t *testing.T) {
	pr := open("me")
	pr.Threads = []gh.PRThreadSummary{
		{LastAuthor: "me"},
		{LastAuthor: "bot", LastAuthorIsBot: true},
		{LastAuthor: "alice"},
		{LastAuthor: "bob", Resolved: true},
	}
	if n := Unanswered(pr); n != 1 {
		t.Fatalf("Unanswered=%d", n)
	}
	r := Classify(pr, "me")
	if !r.NeedsMe || r.Unanswered != 1 || r.Reasons[0] != "1 unanswered" {
		t.Fatalf("got %+v", r)
	}
}

func TestClassifyReviewRequested(t *testing.T) {
	pr := open("alice")
	pr.RequestedReviewers = []string{"me"}
	r := Classify(pr, "me")
	if r.Group != GroupToReview || !r.NeedsMe || r.Reasons[0] != "review requested" {
		t.Fatalf("got %+v", r)
	}
}

func TestClassifyChangesRequestedThenNewCommits(t *testing.T) {
	pr := open("alice")
	pr.Reviews = []gh.PRReview{
		{Author: "me", State: "APPROVED", SubmittedAt: t0, CommitOID: "a"},
		{Author: "me", State: "CHANGES_REQUESTED", SubmittedAt: t0.Add(time.Hour), CommitOID: "old"},
		{Author: "me", State: "PENDING", SubmittedAt: t0.Add(2 * time.Hour), CommitOID: "new"},
	}
	r := Classify(pr, "me")
	if r.Group != GroupToReview || !r.NeedsMe || r.Reasons[0] != "new commits since changes requested" {
		t.Fatalf("got %+v", r)
	}
	pr.HeadSHA = "old"
	if r = Classify(pr, "me"); r.NeedsMe {
		t.Fatalf("same commit should not flag: %+v", r)
	}
}

func TestClassifyApprovedThenNewCommitsListedNotFlagged(t *testing.T) {
	pr := open("alice")
	pr.Reviews = []gh.PRReview{{Author: "me", State: "APPROVED", SubmittedAt: t0, CommitOID: "old"}}
	r := Classify(pr, "me")
	if r.Group != GroupToReview || r.NeedsMe {
		t.Fatalf("got %+v", r)
	}
}

func TestClassifyMergedNeverNeedsMe(t *testing.T) {
	pr := gh.PR{State: "MERGED", Author: "me", CIState: "FAILURE", Threads: []gh.PRThreadSummary{{LastAuthor: "x"}}}
	r := Classify(pr, "me")
	if r.Group != GroupMerged || r.NeedsMe {
		t.Fatalf("got %+v", r)
	}
	pr = gh.PR{State: "MERGED", Author: "bob", Reviews: []gh.PRReview{{Author: "me", State: "COMMENTED", SubmittedAt: t0}}}
	if r = Classify(pr, "me"); r.Group != GroupMerged {
		t.Fatalf("got %+v", r)
	}
}

func TestClassifyOthersPRsAreListed(t *testing.T) {
	if r := Classify(open("alice"), "me"); r.Group != GroupOthers || r.NeedsMe {
		t.Fatalf("an open PR that doesn't involve me: got %+v, want Others, not needing me", r)
	}
	pr := gh.PR{State: "MERGED", Author: "alice"}
	if r := Classify(pr, "me"); r.Group != GroupMerged || r.NeedsMe {
		t.Fatalf("a merged PR that doesn't involve me: got %+v, want Merged", r)
	}
	// a pending-only review is not a review given
	pr = open("alice")
	pr.Reviews = []gh.PRReview{{Author: "me", State: "PENDING", SubmittedAt: t0}}
	if r := Classify(pr, "me"); r.Group != GroupOthers {
		t.Fatalf("got %+v", r)
	}
}

func TestClassifyClosedIsNone(t *testing.T) {
	if r := Classify(gh.PR{State: "CLOSED", Author: "me"}, "me"); r.Group != GroupNone {
		t.Fatalf("got %+v", r)
	}
}

func TestClassifyAllSortsAndDropsDrafts(t *testing.T) {
	mk := func(n int, author string, upd time.Time) gh.PR {
		p := open(author)
		p.Number, p.UpdatedAt = n, upd
		return p
	}
	calm := mk(1, "me", t0.Add(5*time.Hour))
	failing := mk(2, "me", t0)
	failing.CIState = "FAILURE"
	review := mk(3, "alice", t0.Add(time.Hour))
	review.RequestedReviewers = []string{"me"}
	merged := mk(4, "me", t0.Add(9*time.Hour))
	merged.State = "MERGED"
	draft := mk(5, "me", t0)
	draft.Draft, draft.CIState = true, "FAILURE"
	none := mk(6, "alice", t0)

	all := []gh.PR{calm, merged, none, draft, review, failing}
	rows := ClassifyAll(all, "me", false)
	var got []int
	for _, r := range rows {
		got = append(got, r.PR.Number)
	}
	// NeedsMe first (2 mine, 3 to review), then Group, then UpdatedAt desc.
	want := []int{2, 3, 1, 6, 4}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
	if rows = ClassifyAll(all, "me", true); len(rows) != 6 {
		t.Fatalf("with drafts got %d rows", len(rows))
	}
}
