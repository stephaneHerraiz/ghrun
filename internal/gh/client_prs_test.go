package gh

import (
	"slices"
	"testing"
	"time"
)

const prsFixture = `{"data":{"repository":{
"open":{"nodes":[{
  "number":1,"title":"Open one","url":"https://github.com/o/r/pull/1","isDraft":true,"state":"OPEN",
  "author":{"login":"bob"},"headRefOid":"abc123","mergedAt":null,"updatedAt":"2026-12-08T10:00:00Z",
  "reviewDecision":"REVIEW_REQUIRED",
  "commits":{"nodes":[{"commit":{"committedDate":"2026-12-07T09:00:00Z","statusCheckRollup":{"state":"FAILURE"}}}]},
  "reviewRequests":{"nodes":[{"requestedReviewer":{"__typename":"User","login":"me"}},{"requestedReviewer":{"__typename":"Team"}}]},
  "reviews":{"nodes":[{"author":{"login":"alice"},"state":"COMMENTED","submittedAt":"2026-12-07T12:00:00Z","commit":{"oid":"abc123"}},
                      {"author":{"login":"carol"},"state":"APPROVED","submittedAt":"2026-12-07T13:00:00Z","commit":null}]},
  "reviewThreads":{"nodes":[{"isResolved":false,"comments":{"nodes":[{"author":{"__typename":"User","login":"alice"}}]}}]}
}]},
"merged":{"nodes":[
 {"number":2,"title":"Merged recent","url":"u2","isDraft":false,"state":"MERGED","author":{"login":"bob"},"headRefOid":"def",
  "mergedAt":"2026-12-05T10:00:00Z","updatedAt":"2026-12-05T10:00:00Z","reviewDecision":"APPROVED",
  "commits":{"nodes":[]},"reviewRequests":{"nodes":[]},"reviews":{"nodes":[]},"reviewThreads":{"nodes":[]}},
 {"number":3,"title":"Merged old","url":"u3","isDraft":false,"state":"MERGED","author":{"login":"bob"},"headRefOid":"ghi",
  "mergedAt":"2026-10-20T10:00:00Z","updatedAt":"2026-10-20T10:00:00Z","reviewDecision":null,
  "commits":{"nodes":[]},"reviewRequests":{"nodes":[]},"reviews":{"nodes":[]},"reviewThreads":{"nodes":[]}}
]}}}}`

var prsSince = time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC)

func TestListPRsParsesOpenAndMerged(t *testing.T) {
	fake := (&fakeRunner{}).push(prsFixture, nil)
	prs, err := NewClient(fake).ListPRs(RepoRef{"o", "r"}, prsSince)
	if err != nil {
		t.Fatal(err)
	}
	if len(prs) != 2 {
		t.Fatalf("want 2 PRs, got %d", len(prs))
	}
	p := prs[0]
	if p.Number != 1 || p.State != "OPEN" || !p.Draft || p.Author != "bob" || p.HeadSHA != "abc123" {
		t.Errorf("unexpected open PR: %+v", p)
	}
	if p.CIState != "FAILURE" || p.ReviewDecision != "REVIEW_REQUIRED" {
		t.Errorf("ci/decision: %+v", p)
	}
	if !slices.Equal(p.RequestedReviewers, []string{"me"}) {
		t.Errorf("reviewers: %v", p.RequestedReviewers)
	}
	if len(p.Threads) != 1 || p.Threads[0].Resolved || p.Threads[0].LastAuthor != "alice" {
		t.Errorf("threads: %+v", p.Threads)
	}
	if !p.HeadCommittedAt.Equal(time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)) {
		t.Errorf("HeadCommittedAt: %v", p.HeadCommittedAt)
	}
	if len(p.Reviews) != 2 || p.Reviews[0].CommitOID != "abc123" || p.Reviews[1].CommitOID != "" || p.Reviews[1].State != "APPROVED" {
		t.Errorf("reviews: %+v", p.Reviews)
	}
	if prs[1].Number != 2 || prs[1].State != "MERGED" || prs[1].MergedAt.IsZero() {
		t.Errorf("merged: %+v", prs[1])
	}
	if p.Repo != (RepoRef{"o", "r"}) {
		t.Errorf("repo: %v", p.Repo)
	}
}

func TestListPRsSingleGraphQLCall(t *testing.T) {
	fake := (&fakeRunner{}).push(prsFixture, nil)
	if _, err := NewClient(fake).ListPRs(RepoRef{"o", "r"}, prsSince); err != nil {
		t.Fatal(err)
	}
	if len(fake.calls) != 1 {
		t.Fatalf("calls: %d", len(fake.calls))
	}
	c := fake.calls[0]
	if c[0] != "api" || c[1] != "graphql" {
		t.Errorf("argv: %v", c)
	}
	if !slices.Contains(c, "owner=o") || !slices.Contains(c, "name=r") {
		t.Errorf("missing variables: %v", c)
	}
}

func prFixtureWith(commits, thread string) string {
	return `{"data":{"repository":{"open":{"nodes":[{"number":1,"state":"OPEN","author":null,
"commits":{"nodes":[` + commits + `]},"reviewRequests":{"nodes":[]},"reviews":{"nodes":[]},
"reviewThreads":{"nodes":[` + thread + `]}}]},"merged":{"nodes":[]}}}}`
}

func TestListPRsBotThreadAuthor(t *testing.T) {
	thread := `{"isResolved":true,"comments":{"nodes":[{"author":{"__typename":"Bot","login":"copilot"}}]}}`
	fake := (&fakeRunner{}).push(prFixtureWith("", thread), nil)
	prs, err := NewClient(fake).ListPRs(RepoRef{"o", "r"}, prsSince)
	if err != nil {
		t.Fatal(err)
	}
	th := prs[0].Threads[0]
	if !th.LastAuthorIsBot || th.LastAuthor != "copilot" || !th.Resolved {
		t.Errorf("thread: %+v", th)
	}
}

func TestListPRsNoChecks(t *testing.T) {
	commits := `{"commit":{"committedDate":"2026-12-07T09:00:00Z","statusCheckRollup":null}}`
	fake := (&fakeRunner{}).push(prFixtureWith(commits, ""), nil)
	prs, err := NewClient(fake).ListPRs(RepoRef{"o", "r"}, prsSince)
	if err != nil {
		t.Fatal(err)
	}
	if prs[0].CIState != "" {
		t.Errorf("CIState: %q", prs[0].CIState)
	}
}

func TestViewerLogin(t *testing.T) {
	fake := (&fakeRunner{}).push("me\n", nil)
	got, err := NewClient(fake).ViewerLogin()
	if err != nil || got != "me" {
		t.Fatalf("got %q, %v", got, err)
	}
	if !slices.Equal(fake.calls[0], []string{"api", "user", "-q", ".login"}) {
		t.Errorf("argv: %v", fake.calls[0])
	}
}
