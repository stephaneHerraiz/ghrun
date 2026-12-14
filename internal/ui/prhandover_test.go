package ui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stephaneHerraiz/ghrun/internal/gh"
	"github.com/stephaneHerraiz/ghrun/internal/prs"
)

// fakeHandoverClient adds the diff calls of the chat and learn hand-overs.
type fakeHandoverClient struct {
	fakePRDetailClient
	diff        string
	commitDiffs map[string]string // keyed by OID; a missing OID fails
	commitCalls []string
}

func (f *fakeHandoverClient) PRDiff(gh.RepoRef, int) (string, error) {
	f.calls = append(f.calls, "diff")
	return f.diff, nil
}

func (f *fakeHandoverClient) CommitDiff(_ gh.RepoRef, sha string) (string, error) {
	f.commitCalls = append(f.commitCalls, sha)
	if d, ok := f.commitDiffs[sha]; ok {
		return d, nil
	}
	return "", errorString("no such commit")
}

var (
	t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t1 = t0.Add(time.Hour)
	t2 = t0.Add(2 * time.Hour)
)

// learnFeedback is "me"'s PR with two remarks by bob, each followed by a commit.
func learnFeedback() gh.PRFeedback {
	return gh.PRFeedback{
		Author: "me",
		Threads: []gh.Thread{{Path: "a.go", Line: 3, Comments: []gh.Comment{
			{Author: "bob", Body: "name it after what it does", CreatedAt: t0}}}},
		Conversation: []gh.Comment{{Author: "bob", Body: "add a test", CreatedAt: t1}},
		Commits: []gh.PRCommit{
			{OID: "c1", Message: "rename", CommittedAt: t0.Add(30 * time.Minute)},
			{OID: "c2", Message: "test", CommittedAt: t2},
		},
	}
}

// newHandoverApp opens the PR list of an app whose claude is a fake binary,
// with o/alpha#12 (pr) loaded. workspace, when non-empty, is configured for
// o/alpha.
func newHandoverApp(t *testing.T, c *fakeHandoverClient, pr gh.PR, workspace string) (App, prs.LearnState) {
	t.Helper()
	dir := t.TempDir()
	claude := fakeClaudeBin(t, "exit 0")
	cfg := prCfg("o/alpha")
	cfg.Chat.ClaudeCmd = claude
	cfg.Learn.ClaudeCmd = claude
	cfg.Chat.CloneRoots = []string{t.TempDir()} // never look for clones under the real home
	if workspace != "" {
		cfg.PRs.Workspaces = map[string]string{"o/alpha": workspace}
	}
	learned := prs.LearnState{Path: filepath.Join(dir, "learned.json")}
	a := NewApp(c, cfg).WithPRs(prs.ReviewStore{Dir: filepath.Join(dir, "reviews")}, learned, dir, context.Background())
	a, _ = step(a, key("P"), viewerLoadedMsg{login: "me"}, prsLoadedMsg{repo: repoA, prs: []gh.PR{pr}})
	return a, learned
}

func TestLearnUnavailableWithoutWorkspace(t *testing.T) {
	c := &fakeHandoverClient{fakePRDetailClient: fakePRDetailClient{feedback: learnFeedback()}}
	a, _ := newHandoverApp(t, c, reviewPR("A"), "")
	_, cmd := step(a, key("L"))
	req := msgOf[learnRequestMsg](t, cmd)
	a, cmd = step(a, req)
	a, _ = step(a, msgOf[errMsg](t, cmd))
	want := `learn: no workspace for o/alpha — set prs.workspaces["o/alpha"] or clone it under chat.cloneRoots`
	if !strings.Contains(a.View(), want) {
		t.Errorf("footer must name the key to set:\n%s", a.View())
	}
	if len(c.calls) != 0 {
		t.Errorf("no gh call may be made without a workspace, got %v", c.calls)
	}
}

func TestLearnAsksWhenThreadsUnanswered(t *testing.T) {
	c := &fakeHandoverClient{fakePRDetailClient: fakePRDetailClient{feedback: learnFeedback()}}
	pr := reviewPR("A")
	pr.Threads = []gh.PRThreadSummary{{LastAuthor: "bob"}, {LastAuthor: "carol"}}
	a, _ := newHandoverApp(t, c, pr, t.TempDir())
	const ask = "2 threads unanswered — L again to learn anyway"

	_, cmd := step(a, key("L"))
	req := msgOf[learnRequestMsg](t, cmd)
	if req.confirmed {
		t.Fatal("a first L must not be confirmed")
	}
	a, cmd = step(a, req)
	a, _ = step(a, msgOf[learnConfirmMsg](t, cmd))
	if !strings.Contains(a.View(), ask) {
		t.Fatalf("the list must ask before learning:\n%s", a.View())
	}
	if len(c.calls) != 0 {
		t.Errorf("nothing may be fetched before the answer, got %v", c.calls)
	}

	// Another key drops the question.
	a, _ = step(a, key("j"))
	if strings.Contains(a.View(), ask) {
		t.Errorf("another key must clear the question:\n%s", a.View())
	}

	// L, L: the second one confirms and the learn starts.
	_, cmd = step(a, key("L"))
	a, cmd = step(a, msgOf[learnRequestMsg](t, cmd))
	a, _ = step(a, msgOf[learnConfirmMsg](t, cmd))
	_, cmd = step(a, key("L"))
	req = msgOf[learnRequestMsg](t, cmd)
	if !req.confirmed {
		t.Fatal("a second L must confirm")
	}
	_, cmd = step(a, req)
	msgOf[learnReadyMsg](t, cmd) // a confirmed learn prepares the session
}

func TestLearnNothingNewDoesNotLaunch(t *testing.T) {
	fb := learnFeedback()
	c := &fakeHandoverClient{fakePRDetailClient: fakePRDetailClient{feedback: fb}}
	a, learned := newHandoverApp(t, c, reviewPR("A"), t.TempDir())
	// Everything was learned already.
	if err := learned.Put(repoA, 12, prs.LearnEntry{Cutoff: t1, LearnedAt: t2}); err != nil {
		t.Fatal(err)
	}
	_, cmd := step(a, key("L"))
	a, cmd = step(a, msgOf[learnRequestMsg](t, cmd))
	msg := cmd()
	if p, ok := msg.(prPreparedMsg); !ok || p.msg != (noteMsg{text: "nothing new to learn on o/alpha#12"}) {
		t.Fatalf("nothing new: want a note and no launch, got %#v", msg)
	}
	a, _ = step(a, msg)
	if !strings.Contains(a.View(), "nothing new to learn on o/alpha#12") {
		t.Errorf("footer must say there is nothing new:\n%s", a.View())
	}
	if a.suspended {
		t.Error("the terminal must stay ours")
	}
}

func TestLearnReadySuspendsTicker(t *testing.T) {
	ws := t.TempDir()
	c := &fakeHandoverClient{
		fakePRDetailClient: fakePRDetailClient{feedback: learnFeedback()},
		commitDiffs:        map[string]string{"c2": "diff --git a/t_test.go b/t_test.go\n"}, // c1 fails: skipped
	}
	a, _ := newHandoverApp(t, c, reviewPR("A"), ws)
	_, cmd := step(a, key("L"))
	a, cmd = step(a, msgOf[learnRequestMsg](t, cmd))
	ready := msgOf[learnReadyMsg](t, cmd)

	if ready.cmd.Dir != ws {
		t.Errorf("claude runs in %q, want the workspace %q", ready.cmd.Dir, ws)
	}
	if !slices.Contains(ready.cmd.Args, "--add-dir") {
		t.Errorf("args = %v, want the context dir added", ready.cmd.Args)
	}
	if !ready.cutoff.Equal(t1) {
		t.Errorf("cutoff = %v, want the newest remark %v", ready.cutoff, t1)
	}
	if ready.key != "o/alpha#12" {
		t.Errorf("key = %q", ready.key)
	}
	slices.Sort(c.commitCalls)
	if !slices.Equal(c.commitCalls, []string{"c1", "c2"}) {
		t.Errorf("commit diffs fetched = %v, want each follow-up once", c.commitCalls)
	}
	// The context was written under the state dir.
	if _, err := os.Stat(filepath.Join(a.prStateDir, "learn", "o", "alpha", "12", "index.md")); err != nil {
		t.Errorf("index.md: %v", err)
	}

	gen := a.tickGen
	a, exec := step(a, ready)
	if !a.suspended || exec == nil {
		t.Fatal("learnReadyMsg must hand the terminal to claude and park the ticker")
	}
	if _, c := step(a, tickMsg{gen: gen}); c != nil {
		t.Error("the ticker must not run while claude owns the terminal")
	}

	a, resume := step(a, learnDoneMsg{key: ready.key, cutoff: ready.cutoff})
	if a.suspended || resume == nil {
		t.Fatal("learnDoneMsg must take the terminal back and restart the ticker")
	}
	if a.tickGen == gen {
		t.Fatal("the resume must start a new tick chain")
	}
	if _, c := step(a, tickMsg{gen: gen}); c != nil {
		t.Error("a beat of the old chain must be dropped")
	}
	if _, c := step(a, tickMsg{gen: a.tickGen}); c == nil {
		t.Error("the new chain must re-arm")
	}
}

func TestLearnDoneRecordsCutoff(t *testing.T) {
	c := &fakeHandoverClient{fakePRDetailClient: fakePRDetailClient{feedback: learnFeedback()}}
	a, learned := newHandoverApp(t, c, reviewPR("A"), t.TempDir())
	if got := lineWith(a.View(), "alpha#12"); strings.Contains(got, "learned") {
		t.Fatalf("an open PR never learned shows no learn state: %q", got)
	}
	a, _ = step(a, learnReadyMsg{key: "o/alpha#12", cutoff: t1}, learnDoneMsg{key: "o/alpha#12", cutoff: t1})

	e, ok, err := learned.Get(repoA, 12)
	if err != nil || !ok {
		t.Fatalf("the PR must be recorded as learned: ok=%v err=%v", ok, err)
	}
	if !e.Cutoff.Equal(t1) || e.LearnedAt.IsZero() {
		t.Errorf("entry = %+v, want cutoff %v and a learn date", e, t1)
	}
	v := a.View()
	if !strings.Contains(v, "learned from o/alpha#12") {
		t.Errorf("footer must report the learn:\n%s", v)
	}
	if !strings.Contains(lineWith(v, "alpha#12"), "learned") {
		t.Errorf("the list row must show learned:\n%s", v)
	}

	// The detail compares the stored cutoff with its feedback.
	a, _ = step(a, openPRDetailMsg{row: prs.Row{PR: reviewPR("A")}},
		prFeedbackLoadedMsg{repo: repoA, number: 12, feedback: learnFeedback()})
	if v := a.View(); !strings.Contains(v, " · learned") || strings.Contains(v, "new remarks since last learn") {
		t.Errorf("the detail must show learned:\n%s", v)
	}
	fb := learnFeedback()
	fb.Conversation = append(fb.Conversation, gh.Comment{Author: "bob", Body: "one more thing", CreatedAt: t2})
	a, _ = step(a, prFeedbackLoadedMsg{repo: repoA, number: 12, feedback: fb})
	if v := a.View(); !strings.Contains(v, "new remarks since last learn") {
		t.Errorf("the detail must show the new remarks:\n%s", v)
	}
}

func TestLearnDoneWithErrorDoesNotRecord(t *testing.T) {
	c := &fakeHandoverClient{fakePRDetailClient: fakePRDetailClient{feedback: learnFeedback()}}
	a, learned := newHandoverApp(t, c, reviewPR("A"), t.TempDir())
	gen := a.tickGen
	a, cmd := step(a, learnReadyMsg{key: "o/alpha#12", cutoff: t1},
		learnDoneMsg{key: "o/alpha#12", cutoff: t1, err: errorString("exit status 1")})
	if _, ok, _ := learned.Get(repoA, 12); ok {
		t.Error("a failed session must not record the PR as learned")
	}
	if !strings.Contains(a.View(), "exit status 1") {
		t.Errorf("the error must reach the footer:\n%s", a.View())
	}
	if a.suspended || cmd == nil || a.tickGen == gen {
		t.Error("a failed session must still resume with a new tick chain")
	}
}

func TestPRChatBuildsCommandInWorkspace(t *testing.T) {
	ws := t.TempDir()
	c := &fakeHandoverClient{diff: "diff --git a/x b/x\n"}
	a, _ := newHandoverApp(t, c, reviewPR("A"), ws)
	if err := a.prStore.Save(repoA, 12, prs.ReviewMeta{HeadSHA: "A", Ended: t1}, []byte("LGTM")); err != nil {
		t.Fatal(err)
	}
	a, _ = step(a, openPRDetailMsg{row: prs.Row{PR: reviewPR("A")}},
		prFeedbackLoadedMsg{repo: repoA, number: 12, feedback: learnFeedback()})
	c.calls = nil

	_, cmd := step(a, key("c"))
	req := msgOf[prChatRequestMsg](t, cmd)
	a, cmd = step(a, req)
	ready := msgOf[chatReadyMsg](t, cmd)

	if ready.cmd.Dir != ws {
		t.Errorf("claude runs in %q, want the workspace %q", ready.cmd.Dir, ws)
	}
	if slices.Contains(c.calls, "feedback") || !slices.Contains(c.calls, "diff") {
		t.Errorf("calls = %v: the detail's feedback must be reused, the diff fetched", c.calls)
	}
	dir := filepath.Join(a.prStateDir, "chat", "o", "alpha", "12")
	for _, f := range []string{"diff.patch", "feedback.md", "review.md"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
	if fb, _ := os.ReadFile(filepath.Join(dir, "feedback.md")); !strings.Contains(string(fb), "add a test") {
		t.Errorf("feedback.md must hold the detail's feedback:\n%s", fb)
	}

	a, _ = step(a, ready)
	if !a.suspended {
		t.Error("the PR chat must park the ticker like the run chat")
	}
}

func TestPRChatAndLearnHintsFollowConfig(t *testing.T) {
	c := &fakeHandoverClient{}
	a, _ := newHandoverApp(t, c, reviewPR("A"), "")
	if v := a.View(); !strings.Contains(v, "c chat") || !strings.Contains(v, "L learn") {
		t.Errorf("the list must offer c and L:\n%s", v)
	}
	a, _ = step(a, key("?"))
	if line := lineWith(a.View(), "PRs:"); !strings.Contains(line, "c chat") || !strings.Contains(line, "L learn") {
		t.Errorf("the PRs help line must mention c and L: %q", line)
	}

	off := false
	cfg := prCfg("o/alpha")
	cfg.Chat.Enabled, cfg.Learn.Enabled = &off, &off
	dir := t.TempDir()
	b := NewApp(c, cfg).WithPRs(prs.ReviewStore{Dir: dir}, prs.LearnState{Path: dir + "/l.json"}, dir, context.Background())
	b, _ = step(b, key("P"), viewerLoadedMsg{login: "me"}, prsLoadedMsg{repo: repoA, prs: []gh.PR{reviewPR("A")}})
	if v := b.View(); strings.Contains(v, "c chat") || strings.Contains(v, "L learn") {
		t.Errorf("disabled features must not be offered:\n%s", v)
	}
	for _, k := range []string{"c", "L"} {
		if _, cmd := step(b, key(k)); cmd != nil {
			t.Errorf("%s must do nothing when disabled, got %#v", k, runBatch(cmd))
		}
	}
	b, _ = step(b, key("?"))
	if line := lineWith(b.View(), "PRs:"); strings.Contains(line, "c chat") || strings.Contains(line, "L learn") {
		t.Errorf("the help line must hide disabled features: %q", line)
	}
}

func TestPRChatAndLearnIgnoreRepeatsWhilePreparing(t *testing.T) {
	c := &fakeHandoverClient{fakePRDetailClient: fakePRDetailClient{feedback: learnFeedback()}, diff: "diff"}
	a, _ := newHandoverApp(t, c, reviewPR("A"), t.TempDir())
	row := prs.Row{PR: reviewPR("A"), Group: prs.GroupMine}

	a, prep := step(a, prChatRequestMsg{row: row})
	if prep == nil {
		t.Fatal("c must start preparing the chat")
	}
	if !strings.Contains(a.View(), "preparing") {
		t.Errorf("a preparing note must be shown:\n%s", a.View())
	}
	// Repeats on the same PR, chat or learn, are ignored until it is ready.
	if _, cmd := step(a, prChatRequestMsg{row: row}); cmd != nil {
		t.Errorf("a second c must be ignored, got %#v", runBatch(cmd))
	}
	if _, cmd := step(a, learnRequestMsg{row: row}); cmd != nil {
		t.Errorf("L must be ignored while the chat is prepared, got %#v", runBatch(cmd))
	}

	a, _ = step(a, prep())
	if !a.suspended {
		t.Fatal("the prepared chat must take the terminal")
	}
	if strings.Contains(a.View(), "preparing") {
		t.Errorf("the note must go once ready:\n%s", a.View())
	}
	a, _ = step(a, chatDoneMsg{})
	if _, cmd := step(a, prChatRequestMsg{row: row}); cmd == nil {
		t.Error("c must work again once the chat was prepared")
	}
}

func TestPRLearnPreparationEndsOnNothingNew(t *testing.T) {
	c := &fakeHandoverClient{fakePRDetailClient: fakePRDetailClient{feedback: gh.PRFeedback{Author: "me"}}}
	a, _ := newHandoverApp(t, c, reviewPR("A"), t.TempDir())
	row := prs.Row{PR: reviewPR("A"), Group: prs.GroupMine}
	a, prep := step(a, learnRequestMsg{row: row})
	a, _ = step(a, prep())
	if !strings.Contains(a.View(), "nothing to learn on o/alpha#12") {
		t.Errorf("the outcome must reach the footer:\n%s", a.View())
	}
	if _, cmd := step(a, learnRequestMsg{row: row}); cmd == nil {
		t.Error("L must work again once the preparation ended")
	}
}

func TestLearnWithoutRemarksLearnsFromThePR(t *testing.T) {
	c := &fakeHandoverClient{
		fakePRDetailClient: fakePRDetailClient{feedback: gh.PRFeedback{Author: "me", Title: "fix: skip", Body: "Skips the publication."}},
		diff:               "diff --git a/a.go b/a.go\n",
	}
	a, _ := newHandoverApp(t, c, reviewPR("A"), t.TempDir())
	row := prs.Row{PR: reviewPR("A"), Group: prs.GroupMine}
	_, prep := step(a, learnRequestMsg{row: row})
	msg := prep()
	p, ok := msg.(prPreparedMsg)
	if !ok {
		t.Fatalf("want a prepared session, got %#v", msg)
	}
	ready, ok := p.msg.(learnReadyMsg)
	if !ok {
		t.Fatalf("a PR never learned from must open a session on its own changes, got %#v", p.msg)
	}
	dir := ready.cmd.Args[2] // claude --add-dir <dir> -- <prompt>
	b, err := os.ReadFile(filepath.Join(dir, "pr.md"))
	if err != nil || !strings.Contains(string(b), "Skips the publication.") {
		t.Errorf("pr.md = %q, %v", b, err)
	}
	if !ready.cutoff.IsZero() {
		t.Errorf("no remark: the cutoff stays zero, got %v", ready.cutoff)
	}
}
