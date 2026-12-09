package ui

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stephaneHerraiz/ghrun/internal/gh"
	"github.com/stephaneHerraiz/ghrun/internal/prclaude"
	"github.com/stephaneHerraiz/ghrun/internal/prs"
)

const confirmRerun = "A review for this head exists — v again to re-run"

// fakeClaudeBin writes an executable shell script standing in for claude.
func fakeClaudeBin(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func reviewPR(head string) gh.PR {
	return gh.PR{Repo: repoA, Number: 12, Title: "add the thing", URL: "https://github.com/o/alpha/pull/12",
		Author: "me", State: "OPEN", HeadSHA: head}
}

// newReviewApp opens the PR list of an app whose claude is claudeCmd, with
// o/alpha#12 loaded at head "A".
func newReviewApp(t *testing.T, claudeCmd string) (App, prs.ReviewStore) {
	t.Helper()
	dir := t.TempDir()
	cfg := prCfg("o/alpha")
	cfg.Review.ClaudeCmd = claudeCmd
	cfg.Chat.CloneRoots = []string{t.TempDir()} // never look for clones under the real home
	store := prs.ReviewStore{Dir: filepath.Join(dir, "reviews")}
	a := NewApp(&fakePRDetailClient{}, cfg).
		WithPRs(store, prs.LearnState{Path: dir + "/l.json"}, dir, context.Background())
	a, _ = step(a, key("P"), viewerLoadedMsg{login: "me"}, prsLoadedMsg{repo: repoA, prs: []gh.PR{reviewPR("A")}})
	return a, store
}

// step feeds msgs to the app in order and returns the last command.
func step(a App, msgs ...tea.Msg) (App, tea.Cmd) {
	var cmd tea.Cmd
	for _, msg := range msgs {
		var m tea.Model
		m, cmd = a.Update(msg)
		a = m.(App)
	}
	return a, cmd
}

// msgOf runs cmd and returns its first message of type T.
func msgOf[T tea.Msg](t *testing.T, cmd tea.Cmd) T {
	t.Helper()
	for _, m := range runBatch(cmd) {
		if v, ok := m.(T); ok {
			return v
		}
	}
	var zero T
	t.Fatalf("no %T in %#v", zero, runBatch(cmd))
	return zero
}

func TestReviewRequestMarksRunning(t *testing.T) {
	a, _ := newReviewApp(t, fakeClaudeBin(t, "echo LGTM"))
	_, cmd := step(a, key("v"))
	req := msgOf[reviewRequestMsg](t, cmd)
	if req.force || req.row.PR.HeadSHA != "A" {
		t.Errorf("request = %+v, want head A without force", req)
	}

	a, cmd = step(a, req)
	k := prKey(repoA, 12)
	if !a.reviewing[k] {
		t.Fatal("the App must mark the review running")
	}
	if l := a.top().(*prlist); !l.running[k] || !strings.Contains(lineWith(l.View(), "alpha#12"), "…") {
		t.Errorf("the list must show the review running:\n%s", l.View())
	}
	if cmd == nil {
		t.Fatal("a review must be started")
	}
}

func TestReviewRequestRefusesWhileRunning(t *testing.T) {
	a, _ := newReviewApp(t, fakeClaudeBin(t, "echo LGTM"))
	req := reviewRequestMsg{row: prs.Row{PR: reviewPR("A")}}
	a, _ = step(a, req)
	a, cmd := step(a, req)
	a, _ = step(a, msgOf[errMsg](t, cmd))
	if !strings.Contains(a.View(), "review already running") {
		t.Errorf("a second request must be refused in the footer:\n%s", a.View())
	}
	if !a.reviewing[prKey(repoA, 12)] {
		t.Error("the first review must stay running")
	}
}

func TestReviewRequestAsksBeforeRerunningCurrent(t *testing.T) {
	claude := fakeClaudeBin(t, "echo LGTM")
	dir := t.TempDir()
	store := prs.ReviewStore{Dir: dir}
	if err := store.Save(repoA, 12, prs.ReviewMeta{HeadSHA: "A"}, []byte("ok")); err != nil {
		t.Fatal(err)
	}
	cfg := prCfg("o/alpha")
	cfg.Review.ClaudeCmd = claude
	cfg.Chat.CloneRoots = []string{t.TempDir()}
	a := NewApp(&fakePRDetailClient{}, cfg).
		WithPRs(store, prs.LearnState{Path: dir + "/l.json"}, dir, context.Background())
	a, _ = step(a, key("P"), viewerLoadedMsg{login: "me"}, prsLoadedMsg{repo: repoA, prs: []gh.PR{reviewPR("A")}})
	k := prKey(repoA, 12)

	// First v: the App finds a current review and asks the list to confirm.
	_, cmd := step(a, key("v"))
	a, cmd = step(a, msgOf[reviewRequestMsg](t, cmd))
	if a.reviewing[k] {
		t.Fatal("a current review must not be re-run without confirmation")
	}
	a, _ = step(a, msgOf[reviewConfirmMsg](t, cmd))
	if !strings.Contains(a.View(), confirmRerun) {
		t.Fatalf("the list must ask before re-running:\n%s", a.View())
	}

	// Any other key drops the question; v then asks again.
	a, _ = step(a, key("j"))
	if strings.Contains(a.View(), confirmRerun) {
		t.Errorf("another key must clear the question:\n%s", a.View())
	}
	_, cmd = step(a, key("v"))
	if msgOf[reviewRequestMsg](t, cmd).force {
		t.Error("after the question was cleared, v must not force")
	}

	// v, then v again: the second one forces the re-run.
	_, cmd = step(a, key("v"))
	a, cmd = step(a, msgOf[reviewRequestMsg](t, cmd))
	a, _ = step(a, msgOf[reviewConfirmMsg](t, cmd))
	_, cmd = step(a, key("v"))
	req := msgOf[reviewRequestMsg](t, cmd)
	if !req.force {
		t.Fatal("a second v must force the re-run")
	}
	a, _ = step(a, req)
	if !a.reviewing[k] {
		t.Error("a forced request must start the review")
	}
	if strings.Contains(a.View(), confirmRerun) {
		t.Errorf("the question must be gone once answered:\n%s", a.View())
	}
}

func TestReviewDoneStoresUnderReviewedSHA(t *testing.T) {
	a, store := newReviewApp(t, fakeClaudeBin(t, "echo LGTM"))
	_, cmd := step(a, key("v"))
	a, run := step(a, msgOf[reviewRequestMsg](t, cmd)) // requested at head A

	// The list reloads: the PR moved to head B while the review was running.
	a, _ = step(a, prsLoadedMsg{repo: repoA, prs: []gh.PR{reviewPR("B")}})
	done := msgOf[reviewDoneMsg](t, run)
	a, _ = step(a, done)

	if got := store.State(repoA, 12, "A"); got != prs.ReviewCurrent {
		t.Errorf("state at the reviewed head A = %v, want current", got)
	}
	if got := store.State(repoA, 12, "B"); got != prs.ReviewStale {
		t.Errorf("state at the new head B = %v, want stale", got)
	}
	if a.reviewing[prKey(repoA, 12)] {
		t.Error("the review must no longer be running")
	}
	v := a.View()
	if !strings.Contains(lineWith(v, "alpha#12"), "stale") {
		t.Errorf("the list must re-read the store and show stale:\n%s", v)
	}
	if !strings.Contains(v, "review of o/alpha#12 done") {
		t.Errorf("footer must report the review done:\n%s", v)
	}
}

func TestReviewDoneClearsRunningAndReportsError(t *testing.T) {
	a, _ := newReviewApp(t, fakeClaudeBin(t, "echo LGTM"))
	k := prKey(repoA, 12)
	req := reviewRequestMsg{row: prs.Row{PR: reviewPR("A")}}

	a, _ = step(a, req, reviewDoneMsg{key: k, err: errorString("claude would not start")})
	if a.reviewing[k] || a.top().(*prlist).running[k] {
		t.Error("a finished review must no longer be running")
	}
	if !strings.Contains(a.View(), "claude would not start") {
		t.Errorf("the error must reach the footer:\n%s", a.View())
	}

	a, _ = step(a, req, reviewDoneMsg{key: k, meta: prs.ReviewMeta{HeadSHA: "A", ExitCode: 3}})
	if !strings.Contains(a.View(), "review of o/alpha#12 failed (exit 3)") {
		t.Errorf("a non-zero exit must be reported:\n%s", a.View())
	}
}

func TestReviewUnavailableWithoutClaude(t *testing.T) {
	a, _ := newReviewApp(t, "definitely-not-on-path")
	_, cmd := step(a, key("v"))
	a, cmd = step(a, msgOf[reviewRequestMsg](t, cmd))
	if a.reviewing[prKey(repoA, 12)] {
		t.Fatal("nothing must start without claude")
	}
	a, _ = step(a, msgOf[errMsg](t, cmd))
	if !strings.Contains(a.View(), "definitely-not-on-path") {
		t.Errorf("the footer must say claude is missing:\n%s", a.View())
	}
}

func TestReviewDisabledHidesV(t *testing.T) {
	off := false
	a, _ := newReviewApp(t, fakeClaudeBin(t, "echo LGTM"))
	a.cfg.Review.Enabled = &off
	l := a.top().(*prlist)
	l.cfg.Review.Enabled = &off
	if _, cmd := step(a, key("v")); cmd != nil {
		t.Errorf("v must do nothing when review is disabled, got %#v", runBatch(cmd))
	}
	if strings.Contains(l.View(), "v review") {
		t.Errorf("the v hint must be hidden when review is disabled:\n%s", l.View())
	}
}

func TestPRDetailReviewOnDemand(t *testing.T) {
	a, _ := newReviewApp(t, fakeClaudeBin(t, "echo LGTM"))
	a, _ = step(a, openPRDetailMsg{row: prs.Row{PR: reviewPR("A")}})
	d := a.top().(*prdetail)
	if !strings.Contains(d.View(), "v review with Claude") {
		t.Errorf("the detail must offer v:\n%s", d.View())
	}
	if !strings.Contains(d.View(), "Claude workspace: none — no project skills") {
		t.Errorf("the detail must show the workspace kind:\n%s", d.View())
	}

	_, cmd := step(a, key("v"))
	a, _ = step(a, msgOf[reviewRequestMsg](t, cmd))
	d = a.top().(*prdetail)
	if !d.running || !strings.Contains(d.View(), "Claude review "+runStyle.Render("…")) {
		t.Errorf("the detail must show the review running:\n%s", d.View())
	}
	// The buried list is stamped too.
	if !a.stack[len(a.stack)-2].(*prlist).running[prKey(repoA, 12)] {
		t.Error("the buried list must know the review is running")
	}
}

func TestPRDetailShowsWorkspaceKind(t *testing.T) {
	d := newTestPRDetail(t, &fakePRDetailClient{}, prs.ReviewStore{Dir: t.TempDir()})
	d.workspace = prclaude.Workspace{Dir: "/w/skills", Kind: prclaude.WorkspaceConfigured}
	if !strings.Contains(d.View(), "Claude workspace: configured /w/skills") {
		t.Errorf("configured workspace missing:\n%s", d.View())
	}
	d.workspace = prclaude.Workspace{Dir: "/dev/alpha", Kind: prclaude.WorkspaceClone}
	if !strings.Contains(d.View(), "Claude workspace: clone /dev/alpha") {
		t.Errorf("clone workspace missing:\n%s", d.View())
	}
}

func TestReviewHelpLineMentionsV(t *testing.T) {
	a, _ := newReviewApp(t, "claude")
	a, _ = step(a, key("?"))
	if !strings.Contains(lineWith(a.View(), "PRs:"), "v review with Claude") {
		t.Errorf("the PRs help line must mention v:\n%s", a.View())
	}
}

func TestHelpLineHidesDisabledPRActions(t *testing.T) {
	off := false
	a, _ := newReviewApp(t, "claude")
	a.cfg.Review.Enabled, a.cfg.Chat.Enabled, a.cfg.Learn.Enabled = &off, &off, &off
	a, _ = step(a, key("?"))
	line := lineWith(a.View(), "PRs:")
	if line == "" {
		t.Fatalf("no PRs help line:\n%s", a.View())
	}
	for _, hint := range []string{"v review", "c chat", "L learn"} {
		if strings.Contains(line, hint) {
			t.Errorf("disabled %q in the help line: %q", hint, line)
		}
	}
}

// sequenced unrolls a tea.Sequence command: its commands, in order, not yet
// run. ok is false when cmd is not a sequence (e.g. a tea.Batch).
func sequenced(cmd tea.Cmd) ([]tea.Cmd, bool) {
	if cmd == nil {
		return nil, false
	}
	return sequenceCmds(cmd())
}

// sequenceCmds reads the commands out of the message a tea.Sequence command
// returns (an unexported []tea.Cmd type).
func sequenceCmds(msg tea.Msg) ([]tea.Cmd, bool) {
	if _, ok := msg.(tea.BatchMsg); ok || msg == nil {
		return nil, false
	}
	v := reflect.ValueOf(msg)
	cmdsT := reflect.TypeOf([]tea.Cmd(nil))
	if v.Kind() != reflect.Slice || !v.Type().ConvertibleTo(cmdsT) {
		return nil, false
	}
	return v.Convert(cmdsT).Interface().([]tea.Cmd), true
}

func TestPRDetailEnterPushesRunDetailBeforeLoading(t *testing.T) {
	d := newTestPRDetail(t, &fakePRDetailClient{}, prs.ReviewStore{Dir: t.TempDir()})
	s := feed(t, d, prChecksLoadedMsg{repo: repoA, number: 12, checks: []gh.PRCheck{
		{Name: "build", State: "FAILURE", Workflow: "CI", RunID: 42},
	}})
	_, cmd := s.Update(key("enter"))
	cmds, ok := sequenced(cmd)
	if !ok || len(cmds) != 2 {
		t.Fatalf("Enter must sequence the push before the load, got %#v", cmd)
	}
	if _, ok := cmds[0]().(pushMsg); !ok {
		t.Error("the run detail must be pushed first, so its load reaches it")
	}
}

func TestPRDetailWPushesReviewBeforeLoading(t *testing.T) {
	store := prs.ReviewStore{Dir: t.TempDir()}
	if err := store.Save(repoA, 12, prs.ReviewMeta{HeadSHA: "abc", Ended: time.Now()}, []byte("LGTM")); err != nil {
		t.Fatal(err)
	}
	d := newTestPRDetail(t, &fakePRDetailClient{}, store)
	_, cmd := d.Update(key("w"))
	cmds, ok := sequenced(cmd)
	if !ok || len(cmds) != 2 {
		t.Fatalf("w must sequence the push before the load, got %#v", cmd)
	}
	if _, ok := cmds[0]().(pushMsg); !ok {
		t.Error("the review view must be pushed first, so its load reaches it")
	}
	if _, ok := cmds[1]().(reviewLoadedMsg); !ok {
		t.Error("the review file must be loaded second")
	}
}

func TestPRListKeepsViewerErrorAcrossAutoRefresh(t *testing.T) {
	l := newTestPRList(t, &fakePRClient{}, prCfg("o/alpha"))
	s := feed(t, l, viewerLoadedMsg{err: errorString("401")}, prsLoadedMsg{repo: repoA})
	l.now = func() time.Time { return time.Now().Add(time.Hour) } // the interval has elapsed
	if cmd, _ := l.refresh(); cmd == nil {
		t.Fatal("the refresh must reload")
	}
	if v := s.View(); !strings.Contains(v, "could not read your GitHub login — g to retry") {
		t.Errorf("an automatic refresh must not hide the viewer error:\n%s", v)
	}
}

func TestPRDetailRowRefreshMakesReviewStale(t *testing.T) {
	store := prs.ReviewStore{Dir: t.TempDir()}
	if err := store.Save(repoA, 12, prs.ReviewMeta{HeadSHA: "A"}, []byte("ok")); err != nil {
		t.Fatal(err)
	}
	fc := &fakePRDetailClient{fakePRClient: fakePRClient{prs: map[string][]gh.PR{
		"o/alpha": {{Repo: repoA, Number: 3, HeadSHA: "Z"}, reviewPR("B")},
	}}}
	d, cmd := newPRDetail(fc, prCfg("o/alpha"), prs.Row{Group: prs.GroupMine, PR: reviewPR("A")}, store)
	d.viewer, d.reviewEnabled = "me", true
	if !strings.Contains(d.View(), "up to date") {
		t.Fatalf("the review of head A must be up to date at first:\n%s", d.View())
	}

	// The detail's load also refreshes its own PR: the author pushed B.
	s := feed(t, d, msgOf[prRowLoadedMsg](t, cmd))
	if v := s.View(); !strings.Contains(v, "stale") || strings.Contains(v, "up to date") {
		t.Errorf("a review of an older head must show stale:\n%s", v)
	}
	_, vcmd := s.Update(key("v"))
	if got := msgOf[reviewRequestMsg](t, vcmd).row.PR.HeadSHA; got != "B" {
		t.Errorf("v must review the current head B, got %q", got)
	}

	// A load that fails keeps the row.
	s = feed(t, s, prRowLoadedMsg{repo: repoA, number: 12, err: errorString("boom")})
	if got := s.(*prdetail).pr().HeadSHA; got != "B" {
		t.Errorf("head = %q, want B kept", got)
	}
	// The row is read alone, not through the repo's whole PR list.
	if fc.lists != 0 {
		t.Errorf("the detail listed the repo's PRs %d times", fc.lists)
	}
}

func TestAppRoutesPRRowToBuriedDetail(t *testing.T) {
	a, _ := newReviewApp(t, "claude")
	a, _ = step(a, openPRDetailMsg{row: prs.Row{PR: reviewPR("A")}}, pushMsg{screen: stubScreen{"run"}},
		prRowLoadedMsg{repo: repoA, number: 12, pr: reviewPR("B")})
	if got := a.stack[len(a.stack)-2].(*prdetail).pr().HeadSHA; got != "B" {
		t.Errorf("a buried detail must receive its row, head = %q", got)
	}
}

func TestPRListReusesTheCachedViewer(t *testing.T) {
	a, _ := newReviewApp(t, "claude") // the viewer "me" is now cached
	a, cmd := step(a, key("P"))
	for _, m := range runBatch(cmd) {
		if _, ok := m.(viewerLoadedMsg); ok {
			t.Error("P must not fetch the viewer again")
		}
	}
	a, _ = step(a, prsLoadedMsg{repo: repoA, prs: []gh.PR{reviewPR("A")}})
	if v := a.View(); !strings.Contains(v, "alpha#12") {
		t.Errorf("the list must show its rows without a viewer load:\n%s", v)
	}
}

func TestPRDetailConfirmationFitsTheTerminal(t *testing.T) {
	a, store := newReviewApp(t, fakeClaudeBin(t, "echo LGTM"))
	if err := store.Save(repoA, 12, prs.ReviewMeta{HeadSHA: "A"}, []byte("ok")); err != nil {
		t.Fatal(err)
	}
	const height = 30
	a, _ = step(a, tea.WindowSizeMsg{Width: 100, Height: height}, openPRDetailMsg{row: prs.Row{PR: reviewPR("A")}})
	before := strings.Count(a.View(), "\n") + 1
	_, cmd := step(a, key("v"))
	a, cmd = step(a, msgOf[reviewRequestMsg](t, cmd))
	a, _ = step(a, msgOf[reviewConfirmMsg](t, cmd))
	v := a.View()
	if !strings.Contains(v, confirmRerun) {
		t.Fatalf("the detail must ask before re-running:\n%s", v)
	}
	// The question takes its line from the viewport: the view does not grow,
	// so it still fits once the footer carries its banner lines too.
	if n := strings.Count(v, "\n") + 1; n > height || n != before {
		t.Errorf("view is %d lines with the question, %d without, terminal %d:\n%s", n, before, height, v)
	}
	a, _ = step(a, key("j"))
	if n := strings.Count(a.View(), "\n") + 1; n != before {
		t.Errorf("the viewport must grow back once the question is gone: %d lines, want %d", n, before)
	}
}
