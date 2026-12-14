package gh

import (
	"errors"
	"slices"
	"testing"
)

var prRepo = RepoRef{Owner: "o", Name: "r"}

func TestPRChecksParsesRunID(t *testing.T) {
	f := (&fakeRunner{}).push(`[
{"name":"build","state":"SUCCESS","workflow":"CI","link":"https://github.com/o/r/actions/runs/123/job/9"},
{"name":"sonar","state":"FAILURE","workflow":"","link":"https://sonarcloud.io/x"}]`, nil)
	checks, err := NewClient(f).PRChecks(prRepo, 7)
	if err != nil || len(checks) != 2 {
		t.Fatalf("checks=%v err=%v", checks, err)
	}
	if checks[0].RunID != 123 || checks[0].Name != "build" || checks[0].Workflow != "CI" || checks[0].State != "SUCCESS" {
		t.Errorf("check 0 = %+v", checks[0])
	}
	if checks[1].RunID != 0 {
		t.Errorf("non-Actions RunID = %d, want 0", checks[1].RunID)
	}
	want := []string{"pr", "checks", "7", "-R", "o/r", "--json", "name,state,link,workflow"}
	if !slices.Equal(f.lastCall(), want) {
		t.Errorf("argv = %v", f.lastCall())
	}
}

func TestPRChecksPendingExitIsNotError(t *testing.T) {
	f := (&fakeRunner{}).push(`[{"name":"build","state":"PENDING","workflow":"CI","link":""}]`,
		errors.New("gh pr checks: exit status 8: "))
	checks, err := NewClient(f).PRChecks(prRepo, 7)
	if err != nil || len(checks) != 1 || checks[0].State != "PENDING" {
		t.Fatalf("checks=%v err=%v", checks, err)
	}
	f = (&fakeRunner{}).push("", errors.New("gh pr checks: exit status 1: boom"))
	if _, err := NewClient(f).PRChecks(prRepo, 7); err == nil {
		t.Error("other exit codes must stay errors")
	}
}

const feedbackFixture = `{"data":{"repository":{"pullRequest":{
"title":"fix: skip","body":"Skips the publication.",
"author":{"__typename":"User","login":"bob"},
"reviews":{"nodes":[{"author":{"__typename":"User","login":"alice"},"state":"CHANGES_REQUESTED","body":"please fix","submittedAt":"2026-12-07T12:00:00Z"}]},
"reviewThreads":{"nodes":[
 {"isResolved":false,"isOutdated":false,"path":"a.go","line":12,"originalLine":10,
  "comments":{"nodes":[{"author":{"__typename":"Bot","login":"copilot"},"body":"nit","createdAt":"2026-12-07T12:00:00Z","diffHunk":"@@ -1 +1 @@"},
                       {"author":{"__typename":"User","login":"bob"},"body":"done","createdAt":"2026-12-07T13:00:00Z","diffHunk":"@@ -1 +1 @@"}]}},
 {"isResolved":true,"isOutdated":true,"path":"b.go","line":null,"originalLine":33,
  "comments":{"nodes":[{"author":null,"body":"gone","createdAt":"2026-12-07T12:00:00Z","diffHunk":"h"}]}}]},
"comments":{"nodes":[{"author":{"__typename":"User","login":"carol"},"body":"hello","createdAt":"2026-12-07T14:00:00Z"}]},
"commits":{"nodes":[{"commit":{"oid":"abc","message":"feat: x","committedDate":"2026-12-06T09:00:00Z"}}]}
}}}}`

func TestPRChecksNoChecksIsEmpty(t *testing.T) {
	// gh exits 1 when a PR has no checks at all.
	f := (&fakeRunner{}).push("", errors.New("gh pr checks 5 -R o/r --json name,state,link,workflow: exit status 1: no checks reported on the 'feat/x' branch"))
	got, err := NewClient(f).PRChecks(RepoRef{"o", "r"}, 5)
	if err != nil {
		t.Fatalf("want no error, got %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("want no checks, got %+v", got)
	}
}

func TestPRFeedbackParsesThreadsAndBots(t *testing.T) {
	f := (&fakeRunner{}).push(feedbackFixture, nil)
	fb, err := NewClient(f).PRFeedback(prRepo, 7)
	if err != nil {
		t.Fatal(err)
	}
	if fb.Author != "bob" {
		t.Errorf("Author = %q", fb.Author)
	}
	if fb.Title != "fix: skip" || fb.Body != "Skips the publication." {
		t.Errorf("Title, Body = %q, %q", fb.Title, fb.Body)
	}
	if len(fb.Reviews) != 1 || fb.Reviews[0].State != "CHANGES_REQUESTED" || fb.Reviews[0].Author != "alice" || fb.Reviews[0].Body != "please fix" {
		t.Errorf("reviews = %+v", fb.Reviews)
	}
	if len(fb.Threads) != 2 {
		t.Fatalf("threads = %+v", fb.Threads)
	}
	t0, t1 := fb.Threads[0], fb.Threads[1]
	if t0.Path != "a.go" || t0.Line != 12 || t0.DiffHunk != "@@ -1 +1 @@" || t0.Resolved || t0.Outdated || len(t0.Comments) != 2 {
		t.Errorf("thread 0 = %+v", t0)
	}
	if !t0.Comments[0].IsBot || t0.Comments[1].IsBot {
		t.Errorf("bot flags = %+v", t0.Comments)
	}
	if t1.Line != 33 || !t1.Resolved || !t1.Outdated {
		t.Errorf("thread 1 = %+v", t1)
	}
	if c := t1.Comments[0]; c.Author != "ghost" || c.IsBot {
		t.Errorf("null author = %+v", c)
	}
	if len(fb.Conversation) != 1 || fb.Conversation[0].Author != "carol" {
		t.Errorf("conversation = %+v", fb.Conversation)
	}
	if len(fb.Commits) != 1 || fb.Commits[0].OID != "abc" || fb.Commits[0].Message != "feat: x" || fb.Commits[0].CommittedAt.IsZero() {
		t.Errorf("commits = %+v", fb.Commits)
	}
}

func TestPRFeedbackSingleCall(t *testing.T) {
	f := (&fakeRunner{}).push(feedbackFixture, nil)
	if _, err := NewClient(f).PRFeedback(prRepo, 7); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(f.calls))
	}
	for _, want := range []string{"owner=o", "name=r", "number=7"} {
		if !slices.Contains(f.calls[0], want) {
			t.Errorf("argv lacks %q: %v", want, f.calls[0])
		}
	}
}

func TestPRDiffArgs(t *testing.T) {
	f := (&fakeRunner{}).push("diff --git", nil)
	out, err := NewClient(f).PRDiff(prRepo, 7)
	if err != nil || out != "diff --git" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if want := []string{"pr", "diff", "7", "-R", "o/r"}; !slices.Equal(f.lastCall(), want) {
		t.Errorf("argv = %v", f.lastCall())
	}
}

func TestCommitDiffUsesDiffAccept(t *testing.T) {
	f := (&fakeRunner{}).push("diff", nil)
	if _, err := NewClient(f).CommitDiff(prRepo, "abc"); err != nil {
		t.Fatal(err)
	}
	want := []string{"api", "repos/o/r/commits/abc", "-H", "Accept: application/vnd.github.diff"}
	if !slices.Equal(f.lastCall(), want) {
		t.Errorf("argv = %v", f.lastCall())
	}
}

func TestOpenPRWebArgs(t *testing.T) {
	f := (&fakeRunner{}).push("", nil)
	if err := NewClient(f).OpenPRWeb(prRepo, 7); err != nil {
		t.Fatal(err)
	}
	if want := []string{"pr", "view", "7", "-R", "o/r", "--web"}; !slices.Equal(f.lastCall(), want) {
		t.Errorf("argv = %v", f.lastCall())
	}
}
