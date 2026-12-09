package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stephaneHerraiz/ghrun/internal/gh"
	"github.com/stephaneHerraiz/ghrun/internal/prs"
)

// fakePRDetailClient adds the PR detail calls to fakePRClient.
type fakePRDetailClient struct {
	fakePRClient
	checks   []gh.PRCheck
	feedback gh.PRFeedback
	calls    []string // "checks" / "feedback", in call order
}

func (f *fakePRDetailClient) PRChecks(gh.RepoRef, int) ([]gh.PRCheck, error) {
	f.calls = append(f.calls, "checks")
	return f.checks, nil
}

func (f *fakePRDetailClient) PRFeedback(gh.RepoRef, int) (gh.PRFeedback, error) {
	f.calls = append(f.calls, "feedback")
	return f.feedback, nil
}

func detailRow() prs.Row {
	return prs.Row{Group: prs.GroupMine, PR: gh.PR{Repo: repoA, Number: 12, Title: "add the thing",
		Author: "me", State: "OPEN", HeadSHA: "abc", CIState: "SUCCESS", ReviewDecision: "APPROVED"}}
}

func newTestPRDetail(t *testing.T, c GHClient, store prs.ReviewStore) *prdetail {
	t.Helper()
	d, _ := newPRDetail(c, prCfg("o/alpha"), detailRow(), store)
	return d
}

func key(s string) tea.KeyMsg {
	switch s {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func TestPRDetailErrorLinesFitTheWidth(t *testing.T) {
	d := newTestPRDetail(t, &fakePRDetailClient{}, prs.ReviewStore{Dir: t.TempDir()})
	long := errorString("gh pr checks: exit status 1: " + strings.Repeat("y", 300))
	s := feed(t, d, tea.WindowSizeMsg{Width: 60, Height: 40},
		prChecksLoadedMsg{repo: repoA, number: 12, err: long},
		prFeedbackLoadedMsg{repo: repoA, number: 12, err: long})
	for _, ln := range strings.Split(s.View(), "\n") {
		if strings.Contains(ln, "could not load") && ansi.StringWidth(ln) > 60 {
			t.Errorf("error line is %d wide, screen is 60: %q", ansi.StringWidth(ln), ln)
		}
	}
}

func TestPRDetailRendersThreadsState(t *testing.T) {
	now := time.Now()
	fb := gh.PRFeedback{
		Author: "me",
		Threads: []gh.Thread{
			{Path: "a.go", Line: 3, Resolved: true, Comments: []gh.Comment{
				{Author: "bob", Body: "rename this", CreatedAt: now},
				{Author: "me", Body: "done", CreatedAt: now}}},
			{Path: "b.go", Line: 7, Comments: []gh.Comment{
				{Author: "bob", Body: "please fix", CreatedAt: now}}},
			{Path: "c.go", Line: 9, Comments: []gh.Comment{
				{Author: "bob", Body: "why?", CreatedAt: now},
				{Author: "me", Body: "because", CreatedAt: now}}},
			{Path: "d.go", Line: 1, Comments: []gh.Comment{
				{Author: "lint-bot", IsBot: true, Body: "style", CreatedAt: now}}},
		},
		Reviews:      []gh.ReviewSummary{{Comment: gh.Comment{Author: "bob", Body: "looks fine"}, State: "COMMENTED"}},
		Conversation: []gh.Comment{{Author: "alice", Body: "ping", CreatedAt: now}},
	}
	d := newTestPRDetail(t, &fakePRDetailClient{}, prs.ReviewStore{Dir: t.TempDir()})
	s := feed(t, d, tea.WindowSizeMsg{Width: 120, Height: 80},
		prFeedbackLoadedMsg{repo: repoA, number: 12, feedback: fb})
	v := s.View()

	for _, want := range []string{"Review threads", "Reviews", "Conversation",
		"bob: please fix", "me: because", "bob: looks fine", "alice: ping", "add the thing"} {
		if !strings.Contains(v, want) {
			t.Errorf("view missing %q:\n%s", want, v)
		}
	}
	if l := lineWith(v, "a.go:3"); !strings.Contains(l, "✓ resolved") {
		t.Errorf("a.go:3 must be resolved: %q", l)
	}
	if l := lineWith(v, "b.go:7"); !strings.Contains(l, "● unanswered") {
		t.Errorf("b.go:7 (last word to a reviewer) must be unanswered: %q", l)
	}
	if l := lineWith(v, "c.go:9"); !strings.Contains(l, "unresolved") || strings.Contains(l, "unanswered") {
		t.Errorf("c.go:9 (author replied) must be plain unresolved: %q", l)
	}
	if l := lineWith(v, "d.go:1"); strings.Contains(l, "unanswered") {
		t.Errorf("a bot's last word must not count as unanswered: %q", l)
	}
	if d.feedback.Author != "me" {
		t.Error("the detail must keep the feedback it loaded")
	}
}

func TestPRDetailEnterOnActionsCheckPushesRunDetail(t *testing.T) {
	d := newTestPRDetail(t, &fakePRDetailClient{}, prs.ReviewStore{Dir: t.TempDir()})
	s := feed(t, d, prChecksLoadedMsg{repo: repoA, number: 12, checks: []gh.PRCheck{
		{Name: "sonar", State: "SUCCESS", Link: "https://sonarcloud.io/x"},
		{Name: "build", State: "FAILURE", Workflow: "CI", RunID: 42,
			Link: "https://github.com/o/alpha/actions/runs/42/job/1"},
	}}, key("down"))

	_, cmd := s.Update(key("enter"))
	if cmd == nil {
		t.Fatal("Enter on an Actions check must emit a command")
	}
	// The run detail's own load (index 1) is not run: the fake has no GetRun.
	cmds, ok := sequenced(cmd)
	if !ok || len(cmds) == 0 {
		t.Fatalf("Enter must sequence the push and the load, got %#v", cmd)
	}
	var pushed Screen
	if pm, ok := cmds[0]().(pushMsg); ok {
		pushed = pm.screen
	}
	rd, ok := pushed.(*rundetail)
	if !ok {
		t.Fatalf("want a pushed *rundetail, got %T", pushed)
	}
	if rd.id != 42 || rd.repo != repoA {
		t.Errorf("run detail = %s #%d, want o/alpha #42", rd.repo, rd.id)
	}
}

func TestPRDetailEnterOnExternalCheckDoesNothing(t *testing.T) {
	d := newTestPRDetail(t, &fakePRDetailClient{}, prs.ReviewStore{Dir: t.TempDir()})
	s := feed(t, d, prChecksLoadedMsg{repo: repoA, number: 12, checks: []gh.PRCheck{
		{Name: "sonar", State: "SUCCESS", Link: "https://sonarcloud.io/x"},
	}})
	if _, cmd := s.Update(key("enter")); cmd != nil {
		t.Errorf("Enter on a non-Actions check must do nothing, got %#v", cmd())
	}
}

func TestPRDetailWOpensReviewWhenPresent(t *testing.T) {
	store := prs.ReviewStore{Dir: t.TempDir()}
	d := newTestPRDetail(t, &fakePRDetailClient{}, store)
	if _, cmd := d.Update(key("w")); cmd != nil {
		t.Fatal("w without a stored review must do nothing")
	}
	if strings.Contains(d.View(), "w Claude review") {
		t.Error("the w hint must be hidden without a stored review")
	}

	if err := store.Save(repoA, 12, prs.ReviewMeta{HeadSHA: "abc", Ended: time.Now()}, []byte("LGTM")); err != nil {
		t.Fatal(err)
	}
	d = newTestPRDetail(t, &fakePRDetailClient{}, store)
	if !strings.Contains(d.View(), "w Claude review") {
		t.Errorf("the w hint must show with a stored review:\n%s", d.View())
	}
	_, cmd := d.Update(key("w"))
	if cmd == nil {
		t.Fatal("w with a stored review must emit a command")
	}
	var pushed Screen
	for _, m := range runBatch(cmd) {
		if pm, ok := m.(pushMsg); ok {
			pushed = pm.screen
		}
	}
	rv, ok := pushed.(*reviewview)
	if !ok {
		t.Fatalf("want a pushed *reviewview, got %T", pushed)
	}
	if rv.path != store.Path(repoA, 12, "abc") {
		t.Errorf("review path = %q", rv.path)
	}
}

func TestReviewViewLoadsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.md")
	if err := os.WriteFile(path, []byte("## Findings\n\x1b[31mnone\x1b[0m\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rv, cmd := newReviewView(path)
	if !strings.Contains(rv.View(), "Loading") {
		t.Errorf("before the file is read: %q", rv.View())
	}
	s := feed(t, rv, tea.WindowSizeMsg{Width: 80, Height: 30}, cmd())
	v := s.View()
	if !strings.Contains(v, "## Findings") || !strings.Contains(v, "none") {
		t.Errorf("review content missing:\n%s", v)
	}
	if strings.Contains(v, "\x1b[31m") {
		t.Errorf("escape sequences from the file must be stripped:\n%q", v)
	}
}

func TestReviewViewReportsMissingFile(t *testing.T) {
	rv, cmd := newReviewView(filepath.Join(t.TempDir(), "gone.md"))
	s := feed(t, rv, cmd())
	if !strings.Contains(s.View(), "gone.md") {
		t.Errorf("a missing file must be reported:\n%s", s.View())
	}
}

func TestPRDetailLoadsChecksAndFeedback(t *testing.T) {
	fc := &fakePRDetailClient{checks: []gh.PRCheck{{Name: "build", State: "SUCCESS", RunID: 1}},
		feedback: gh.PRFeedback{Author: "me"}}
	_, cmd := newPRDetail(fc, prCfg("o/alpha"), detailRow(), prs.ReviewStore{Dir: t.TempDir()})
	var checks, feedback int
	for _, m := range runBatch(cmd) {
		switch m := m.(type) {
		case prChecksLoadedMsg:
			checks++
			if m.repo != repoA || m.number != 12 {
				t.Errorf("checks msg for %s#%d", m.repo, m.number)
			}
		case prFeedbackLoadedMsg:
			feedback++
		}
	}
	if checks != 1 || feedback != 1 {
		t.Errorf("got %d checks and %d feedback loads, want 1 and 1", checks, feedback)
	}
}

func TestPRDetailRefreshUsesInterval(t *testing.T) {
	fc := &fakePRDetailClient{}
	d := newTestPRDetail(t, fc, prs.ReviewStore{Dir: t.TempDir()})
	d.interval = 30 * time.Second
	start := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	clock := start
	d.now = func() time.Time { return clock }
	d.lastLoad = start

	if cmd, next := d.refresh(); cmd != nil || next != 30*time.Second {
		t.Errorf("before the interval: cmd=%v next=%v, want nil and 30s", cmd != nil, next)
	}
	clock = start.Add(31 * time.Second)
	if cmd, _ := d.refresh(); cmd == nil {
		t.Error("a reload is due once the interval elapsed")
	}
	// g reloads now.
	fc.calls = nil
	_, cmd := d.Update(key("g"))
	runBatch(cmd)
	if len(fc.calls) != 2 {
		t.Errorf("g must reload checks and feedback, calls = %v", fc.calls)
	}
}

func TestPRDetailOOpensPRInBrowser(t *testing.T) {
	fc := &fakePRDetailClient{}
	d := newTestPRDetail(t, fc, prs.ReviewStore{Dir: t.TempDir()})
	_, cmd := d.Update(key("o"))
	if cmd == nil {
		t.Fatal("o must emit a command")
	}
	cmd()
	if len(fc.opened) != 1 || fc.opened[0] != "o/alpha#12" {
		t.Errorf("opened = %v, want [o/alpha#12]", fc.opened)
	}
}

func TestPRDetailIgnoresOtherPRsMessages(t *testing.T) {
	d := newTestPRDetail(t, &fakePRDetailClient{}, prs.ReviewStore{Dir: t.TempDir()})
	s := feed(t, d, prChecksLoadedMsg{repo: repoB, number: 12, checks: []gh.PRCheck{{Name: "other"}}})
	if strings.Contains(s.View(), "other") {
		t.Errorf("another PR's checks must be ignored:\n%s", s.View())
	}
}

func TestPRDetailStripsTerminalEscapes(t *testing.T) {
	fb := gh.PRFeedback{Author: "me", Conversation: []gh.Comment{
		{Author: "eve", Body: "hi\x1b]0;pwn\x07 \x1b[2Jthere\r\x00"}}}
	d := newTestPRDetail(t, &fakePRDetailClient{}, prs.ReviewStore{Dir: t.TempDir()})
	s := feed(t, d, tea.WindowSizeMsg{Width: 100, Height: 60},
		prChecksLoadedMsg{repo: repoA, number: 12, checks: []gh.PRCheck{{Name: "x\x1b[31mred"}}},
		prFeedbackLoadedMsg{repo: repoA, number: 12, feedback: fb})
	v := s.View() // lipgloss renders no colour in tests: any ESC came from the data
	for _, bad := range []string{"\x1b", "\x07", "\x00", "\r", "pwn"} {
		if strings.Contains(v, bad) {
			t.Errorf("view contains %q:\n%q", bad, v)
		}
	}
	if !strings.Contains(v, "eve: hi there") {
		t.Errorf("cleaned body missing:\n%s", v)
	}
}

func TestCleanText(t *testing.T) {
	cases := map[string]string{
		"plain":                         "plain",
		"a\tb\nc":                       "a b\nc",
		"\x1b[31mred\x1b]0;pwn\x07!":    "red!",
		"bell\x07 nul\x00 cr\r del\x7f": "bell nul cr del",
	}
	for in, want := range cases {
		if got := cleanText(in); got != want {
			t.Errorf("cleanText(%q) = %q, want %q", in, got, want)
		}
	}
	if got := cleanText("c1\u009b31m"); strings.ContainsRune(got, '\u009b') {
		t.Errorf("cleanText must drop C1 controls, got %q", got)
	}
	if got := cleanLine("one\ntwo"); got != "one two" {
		t.Errorf("cleanLine = %q, want %q", got, "one two")
	}
}

func newTestPRApp(t *testing.T, c GHClient) App {
	t.Helper()
	dir := t.TempDir()
	cfg := prCfg("o/alpha")
	cfg.PRs.RefreshIntervalSeconds = 45
	a := NewApp(c, cfg).
		WithPRs(prs.ReviewStore{Dir: dir}, prs.LearnState{Path: dir + "/l.json"}, dir, context.Background())
	m, _ := a.Update(key("P"))
	return m.(App)
}

func TestAppOpensPRDetail(t *testing.T) {
	a := newTestPRApp(t, &fakePRDetailClient{})
	m, cmd := a.Update(openPRDetailMsg{row: detailRow()})
	got := m.(App)
	d, ok := got.top().(*prdetail)
	if !ok {
		t.Fatalf("top = %T, want *prdetail", got.top())
	}
	if repo, ok := got.currentRepo(); !ok || repo != repoA {
		t.Errorf("repo context = %v, want o/alpha", got.repo)
	}
	if d.interval != 45*time.Second {
		t.Errorf("detail interval = %v, want prs.refreshIntervalSeconds", d.interval)
	}
	if cmd == nil {
		t.Error("opening the detail must start its loads")
	}
	if !strings.Contains(got.breadcrumb(), "PR #12") {
		t.Errorf("breadcrumb = %q", got.breadcrumb())
	}
}

func TestAppRoutesPRListMessagesWhenBuried(t *testing.T) {
	a := newTestPRApp(t, &fakePRDetailClient{})
	m, _ := a.Update(openPRDetailMsg{row: detailRow()})
	m, _ = m.(App).Update(viewerLoadedMsg{login: "me"})
	m, _ = m.(App).Update(prsLoadedMsg{repo: repoA, prs: []gh.PR{detailRow().PR}})
	got := m.(App)
	if _, ok := got.top().(*prdetail); !ok {
		t.Fatalf("top = %T, want the detail to stay on top", got.top())
	}
	l := got.stack[len(got.stack)-2].(*prlist)
	if l.viewer != "me" || len(l.rows) != 1 {
		t.Errorf("buried list: viewer=%q rows=%d, want me and 1", l.viewer, len(l.rows))
	}
}

func TestAppRoutesPRDetailMessagesWhenBuried(t *testing.T) {
	a := newTestPRApp(t, &fakePRDetailClient{})
	m, _ := a.Update(openPRDetailMsg{row: detailRow()})
	m, _ = m.(App).Update(pushMsg{screen: stubScreen{"run"}})
	m, _ = m.(App).Update(prChecksLoadedMsg{repo: repoA, number: 12, checks: []gh.PRCheck{{Name: "build"}}})
	got := m.(App)
	d := got.stack[len(got.stack)-2].(*prdetail)
	if len(d.checks) != 1 {
		t.Errorf("a buried detail must still receive its checks, got %d", len(d.checks))
	}
}
