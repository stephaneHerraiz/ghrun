package gh

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

const prsFixture = `{"data":{"viewer":{"login":"me"},"repository":{
"open":{"nodes":[{
  "number":1,"title":"Open one","url":"https://github.com/o/r/pull/1","isDraft":true,"state":"OPEN",
  "author":{"login":"bob"},"headRefOid":"abc123","mergedAt":null,"updatedAt":"2026-12-08T10:00:00Z",
  "reviewDecision":"REVIEW_REQUIRED",
  "commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"FAILURE"}}}]},
  "reviewRequests":{"nodes":[{"requestedReviewer":{"__typename":"User","login":"me"}},{"requestedReviewer":{"__typename":"Team"}}]},
  "reviews":{"nodes":[{"author":{"login":"alice"},"state":"COMMENTED","submittedAt":"2026-12-07T12:00:00Z","commit":{"oid":"abc123"}},
                      {"author":{"login":"carol"},"state":"APPROVED","submittedAt":"2026-12-07T13:00:00Z","commit":null}]},
  "reviewThreads":{"nodes":[{"id":"BOB1","isResolved":false}]}
}]},
"merged":{"nodes":[
 {"number":2,"title":"Merged recent","url":"u2","isDraft":false,"state":"MERGED","author":{"login":"bob"},"headRefOid":"def",
  "mergedAt":"2026-12-05T10:00:00Z","updatedAt":"2026-12-05T10:00:00Z","reviewDecision":"APPROVED","reviews":{"nodes":[]}},
 {"number":3,"title":"Merged old","url":"u3","isDraft":false,"state":"MERGED","author":{"login":"bob"},"headRefOid":"ghi",
  "mergedAt":"2026-10-20T10:00:00Z","updatedAt":"2026-10-20T10:00:00Z","reviewDecision":null,"reviews":{"nodes":[]}}
]}}}}`

var prsSince = time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC)

func TestListPRsParsesOpenAndMerged(t *testing.T) {
	fake := (&fakeRunner{}).push(prsFixture, nil)
	prs, _, err := NewClient(fake).ListPRs(RepoRef{"o", "r"}, prsSince, false)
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
	if len(p.Reviews) != 2 || p.Reviews[0].CommitOID != "abc123" || p.Reviews[1].CommitOID != "" || p.Reviews[1].State != "APPROVED" {
		t.Errorf("reviews: %+v", p.Reviews)
	}
	// Someone else's PR: its threads' last authors are not read, so it has none.
	if p.Threads != nil {
		t.Errorf("threads of another author's PR: %+v", p.Threads)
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
	if _, _, err := NewClient(fake).ListPRs(RepoRef{"o", "r"}, prsSince, false); err != nil {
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

func TestListPRsReadsFilesOnlyWhenAsked(t *testing.T) {
	for _, want := range []bool{false, true} {
		fake := (&fakeRunner{}).push(prsFixture, nil)
		if _, _, err := NewClient(fake).ListPRs(RepoRef{"o", "r"}, prsSince, want); err != nil {
			t.Fatal(err)
		}
		arg := "files=false"
		if want {
			arg = "files=true"
		}
		if !slices.Contains(fake.calls[0], arg) {
			t.Errorf("missing %s: %v", arg, fake.calls[0])
		}
	}
}

func TestListPRsParsesFiles(t *testing.T) {
	fixture := `{"data":{"viewer":{"login":"me"},"repository":{"open":{"nodes":[{"number":4,"state":"OPEN",
"author":{"login":"bob"},"files":{"nodes":[{"path":"libs/a.ts"},{"path":"apps/b.ts"}]}}]},
"merged":{"nodes":[{"number":5,"state":"MERGED","mergedAt":"2026-12-05T10:00:00Z","files":{"nodes":[{"path":"libs/c.ts"}]}}]}}}}`
	fake := (&fakeRunner{}).push(fixture, nil)
	prs, _, err := NewClient(fake).ListPRs(RepoRef{"o", "r"}, prsSince, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(prs) != 2 || !slices.Equal(prs[0].Files, []string{"libs/a.ts", "apps/b.ts"}) || !slices.Equal(prs[1].Files, []string{"libs/c.ts"}) {
		t.Errorf("files: %+v", prs)
	}
}

// ownPRFixture is a list holding one open PR of the viewer with the given
// review threads ({"id":…,"isResolved":…}).
func ownPRFixture(threads string) string {
	return `{"data":{"viewer":{"login":"me"},"repository":{"open":{"nodes":[{"number":4,"state":"OPEN",
"author":{"login":"me"},"commits":{"nodes":[{"commit":{"statusCheckRollup":null}}]},"reviewRequests":{"nodes":[]},
"reviews":{"nodes":[]},"reviewThreads":{"nodes":[` + threads + `]}}]},"merged":{"nodes":[]}}}}`
}

func TestListPRsReadsThreadAuthorsOfOwnOpenPRs(t *testing.T) {
	list := ownPRFixture(`{"id":"T1","isResolved":false},{"id":"T2","isResolved":true},{"id":"T3","isResolved":false}`)
	authors := `{"data":{"nodes":[
{"id":"T1","comments":{"nodes":[{"author":{"__typename":"User","login":"alice"}}]}},
{"id":"T3","comments":{"nodes":[{"author":{"__typename":"Bot","login":"copilot"}}]}}]}}`
	fake := (&fakeRunner{}).push(list, nil).push(authors, nil)
	prs, _, err := NewClient(fake).ListPRs(RepoRef{"o", "r"}, prsSince, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.calls) != 2 {
		t.Fatalf("calls: %d", len(fake.calls))
	}
	// Only the unresolved threads' last authors are asked for.
	c := fake.calls[1]
	if !slices.Contains(c, "ids[]=T1") || !slices.Contains(c, "ids[]=T3") || slices.Contains(c, "ids[]=T2") {
		t.Errorf("thread ids: %v", c)
	}
	th := prs[0].Threads
	if len(th) != 3 {
		t.Fatalf("threads: %+v", th)
	}
	byAuthor := map[string]PRThreadSummary{}
	for _, x := range th {
		byAuthor[x.LastAuthor] = x
	}
	if a := byAuthor["alice"]; a.Resolved || a.LastAuthorIsBot {
		t.Errorf("alice's thread: %+v", a)
	}
	if b := byAuthor["copilot"]; b.Resolved || !b.LastAuthorIsBot {
		t.Errorf("bot thread: %+v", b)
	}
	if r := byAuthor[""]; !r.Resolved {
		t.Errorf("the resolved thread: %+v", r)
	}
}

func TestListPRsSkipsThreadAuthorsWhenAllResolved(t *testing.T) {
	fake := (&fakeRunner{}).push(ownPRFixture(`{"id":"T2","isResolved":true}`), nil)
	prs, _, err := NewClient(fake).ListPRs(RepoRef{"o", "r"}, prsSince, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.calls) != 1 || len(prs[0].Threads) != 1 || !prs[0].Threads[0].Resolved {
		t.Fatalf("calls %d, threads %+v", len(fake.calls), prs[0].Threads)
	}
}

func TestListPRsThreadAuthorsErrorFails(t *testing.T) {
	fake := (&fakeRunner{}).push(ownPRFixture(`{"id":"T1","isResolved":false}`), nil).
		push("", errors.New("gh api graphql: exit status 1: boom"))
	if _, _, err := NewClient(fake).ListPRs(RepoRef{"o", "r"}, prsSince, false); err == nil {
		t.Fatal("want an error")
	}
}

func TestListPRsReturnsTheRateLimit(t *testing.T) {
	list := strings.Replace(ownPRFixture(`{"id":"T1","isResolved":false}`), `{"data":{`,
		`{"data":{"rateLimit":{"remaining":4321,"resetAt":"2026-12-09T17:00:00Z"},`, 1)
	authors := `{"data":{"rateLimit":{"remaining":4320,"resetAt":"2026-12-09T17:00:00Z"},"nodes":[]}}`
	fake := (&fakeRunner{}).push(list, nil).push(authors, nil)
	_, rate, err := NewClient(fake).ListPRs(RepoRef{"o", "r"}, prsSince, false)
	if err != nil {
		t.Fatal(err)
	}
	// The budget left after the last query.
	if rate.Remaining != 4320 || !rate.ResetAt.Equal(time.Date(2026, 12, 9, 17, 0, 0, 0, time.UTC)) {
		t.Errorf("rate: %+v", rate)
	}
	for _, c := range fake.calls {
		if !strings.Contains(strings.Join(c, " "), "rateLimit{remaining resetAt}") {
			t.Errorf("query without rateLimit: %v", c)
		}
	}
}

func TestListPRsNoChecks(t *testing.T) {
	fake := (&fakeRunner{}).push(ownPRFixture(""), nil)
	prs, _, err := NewClient(fake).ListPRs(RepoRef{"o", "r"}, prsSince, false)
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

const onePRFixture = `{"data":{"repository":{"pullRequest":{
  "number":12,"title":"One","url":"u12","isDraft":false,"state":"OPEN","author":{"login":"me"},"headRefOid":"h12",
  "mergedAt":null,"updatedAt":"2026-12-08T10:00:00Z","reviewDecision":"CHANGES_REQUESTED",
  "commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"SUCCESS"}}}]},
  "reviewRequests":{"nodes":[{"requestedReviewer":{"__typename":"User","login":"bob"}}]},
  "reviews":{"nodes":[{"author":{"login":"bob"},"state":"CHANGES_REQUESTED","submittedAt":"2026-12-07T12:00:00Z","commit":{"oid":"h11"}}]},
  "reviewThreads":{"nodes":[{"isResolved":false,"comments":{"nodes":[{"author":{"__typename":"User","login":"bob"}}]}}]}
}}}}`

func TestGetPRReadsOnePullRequest(t *testing.T) {
	fake := (&fakeRunner{}).push(onePRFixture, nil)
	p, err := NewClient(fake).GetPR(RepoRef{"o", "r"}, 12)
	if err != nil {
		t.Fatal(err)
	}
	c := fake.calls[0]
	if len(fake.calls) != 1 || c[0] != "api" || c[1] != "graphql" || !slices.Contains(c, "number=12") ||
		!slices.Contains(c, "owner=o") || !slices.Contains(c, "name=r") {
		t.Fatalf("calls: %v", fake.calls)
	}
	if !strings.Contains(strings.Join(c, " "), "pullRequest(number:$number)") {
		t.Errorf("not a single-PR query: %v", c)
	}
	if p.Number != 12 || p.Repo != (RepoRef{"o", "r"}) || p.HeadSHA != "h12" || p.CIState != "SUCCESS" ||
		p.ReviewDecision != "CHANGES_REQUESTED" || !slices.Equal(p.RequestedReviewers, []string{"bob"}) ||
		len(p.Reviews) != 1 || p.Reviews[0].CommitOID != "h11" ||
		len(p.Threads) != 1 || p.Threads[0].LastAuthor != "bob" || p.Threads[0].Resolved {
		t.Errorf("pr: %+v", p)
	}
}

func TestGetPRNotFound(t *testing.T) {
	fake := (&fakeRunner{}).push(`{"data":{"repository":{"pullRequest":null}}}`, nil)
	if _, err := NewClient(fake).GetPR(RepoRef{"o", "r"}, 12); err == nil {
		t.Fatal("want an error")
	}
}
