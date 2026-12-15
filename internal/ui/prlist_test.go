package ui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stephaneHerraiz/ghrun/internal/config"
	"github.com/stephaneHerraiz/ghrun/internal/gh"
	"github.com/stephaneHerraiz/ghrun/internal/prs"
)

// fakePRClient implements GHClient for the PR screens: the embedded interface
// is nil, so only the PR methods below may be called.
type fakePRClient struct {
	GHClient
	viewer string
	prs    map[string][]gh.PR // keyed "owner/name"
	errs   map[string]error
	opened []string        // "owner/name#number" passed to OpenPRWeb
	lists  int             // ListPRs calls
	files  map[string]bool // withFiles of the last ListPRs, keyed "owner/name"
	rate   gh.RateLimit
}

func (f *fakePRClient) ViewerLogin() (string, error) { return f.viewer, nil }

func (f *fakePRClient) GetPR(repo gh.RepoRef, number int) (gh.PR, error) {
	if err := f.errs[repo.String()]; err != nil {
		return gh.PR{}, err
	}
	for _, pr := range f.prs[repo.String()] {
		if pr.Number == number {
			return pr, nil
		}
	}
	return gh.PR{}, errorString("not found")
}

func (f *fakePRClient) ListPRs(repo gh.RepoRef, _ time.Time, withFiles bool) ([]gh.PR, gh.RateLimit, error) {
	f.lists++
	if f.files == nil {
		f.files = map[string]bool{}
	}
	f.files[repo.String()] = withFiles
	if err := f.errs[repo.String()]; err != nil {
		return nil, gh.RateLimit{}, err
	}
	return f.prs[repo.String()], f.rate, nil
}

func (f *fakePRClient) OpenPRWeb(repo gh.RepoRef, number int) error {
	f.opened = append(f.opened, prKey(repo, number))
	return nil
}

var (
	repoA = gh.RepoRef{Owner: "o", Name: "alpha"}
	repoB = gh.RepoRef{Owner: "o", Name: "beta"}
)

func prCfg(favs ...string) config.Config {
	cfg := config.Default()
	cfg.DefaultOrg = "o"
	cfg.Favorites = favs
	return cfg
}

func newTestPRList(t *testing.T, c GHClient, cfg config.Config) *prlist {
	t.Helper()
	dir := t.TempDir()
	l, _ := newPRList(c, cfg, prs.ReviewStore{Dir: dir}, prs.LearnState{Path: dir + "/learned.json"}, "", nil)
	return l
}

func feed(t *testing.T, s Screen, msgs ...tea.Msg) Screen {
	t.Helper()
	for _, m := range msgs {
		s, _ = s.Update(m)
	}
	return s
}

func TestPRListGroupsAndFlags(t *testing.T) {
	now := time.Now()
	mine := gh.PR{Repo: repoA, Number: 1, Title: "my change", Author: "me", State: "OPEN",
		CIState: "FAILURE", UpdatedAt: now}
	toReview := gh.PR{Repo: repoB, Number: 2, Title: "their change", Author: "bob", State: "OPEN",
		CIState: "SUCCESS", RequestedReviewers: []string{"me"}, UpdatedAt: now}
	merged := gh.PR{Repo: repoB, Number: 3, Title: "old change", Author: "me", State: "MERGED",
		MergedAt: now.Add(-48 * time.Hour), UpdatedAt: now.Add(-48 * time.Hour)}
	quiet := gh.PR{Repo: repoA, Number: 4, Title: "quiet change", Author: "me", State: "OPEN",
		CIState: "SUCCESS", UpdatedAt: now}

	l := newTestPRList(t, &fakePRClient{}, prCfg("o/alpha", "o/beta"))
	s := feed(t, l,
		viewerLoadedMsg{login: "me"},
		prsLoadedMsg{repo: repoA, prs: []gh.PR{mine, quiet}},
		prsLoadedMsg{repo: repoB, prs: []gh.PR{toReview, merged}},
	)
	v := s.View()
	for _, want := range []string{"Mine", "To review", "Recently merged", "alpha#1", "beta#2", "beta#3", "not learned"} {
		if !strings.Contains(v, want) {
			t.Errorf("view missing %q:\n%s", want, v)
		}
	}
	if strings.Index(v, "Mine") > strings.Index(v, "To review") ||
		strings.Index(v, "To review") > strings.Index(v, "Recently merged") {
		t.Errorf("groups out of order:\n%s", v)
	}
	if !strings.Contains(lineWith(v, "alpha#1"), "●") {
		t.Errorf("CI-failing own PR must be flagged:\n%s", v)
	}
	if strings.Contains(lineWith(v, "alpha#4"), "●") {
		t.Errorf("a PR needing nothing must not be flagged:\n%s", v)
	}
	// The cursor starts on the first row: its reasons are shown under the list.
	if !strings.Contains(v, "CI failing") {
		t.Errorf("cursor row reasons missing:\n%s", v)
	}
}

func lineWith(view, needle string) string {
	for _, ln := range strings.Split(view, "\n") {
		if strings.Contains(ln, needle) {
			return ln
		}
	}
	return ""
}

func TestPRListKeepsOtherReposOnRepoError(t *testing.T) {
	a1 := gh.PR{Repo: repoA, Number: 1, Title: "alpha one", Author: "me", State: "OPEN"}
	b1 := gh.PR{Repo: repoB, Number: 7, Title: "beta seven", Author: "me", State: "OPEN"}

	l := newTestPRList(t, &fakePRClient{}, prCfg("o/alpha", "o/beta"))
	s := feed(t, l,
		viewerLoadedMsg{login: "me"},
		prsLoadedMsg{repo: repoA, prs: []gh.PR{a1}},
		prsLoadedMsg{repo: repoB, prs: []gh.PR{b1}},
	)
	// A later refresh of alpha fails: its previous rows stay, the error goes
	// to the footer, beta is untouched.
	s, cmd := s.Update(prsLoadedMsg{repo: repoA, err: errorString("rate limited")})
	if cmd == nil {
		t.Fatal("a repo error must be reported")
	}
	em, ok := cmd().(errMsg)
	if !ok || !strings.Contains(em.err.Error(), "rate limited") || !strings.Contains(em.err.Error(), "o/alpha") {
		t.Fatalf("want an errMsg naming the repo, got %#v", cmd())
	}
	v := s.View()
	if !strings.Contains(v, "alpha#1") || !strings.Contains(v, "beta#7") {
		t.Errorf("both repos' rows must remain:\n%s", v)
	}
	if !strings.Contains(v, "could not load o/alpha — g to retry") {
		t.Errorf("the failing repo must be named in the list:\n%s", v)
	}
}

func TestPRListNoAllClearWhileARepoFails(t *testing.T) {
	l := newTestPRList(t, &fakePRClient{}, prCfg("o/alpha", "o/beta"))
	s := feed(t, l,
		viewerLoadedMsg{login: "me"},
		prsLoadedMsg{repo: repoA, err: errorString("boom")},
		prsLoadedMsg{repo: repoB},
	)
	v := s.View()
	if strings.Contains(v, "No open or recently merged pull requests") {
		t.Errorf("no all-clear while a repo could not be loaded:\n%s", v)
	}
	if !strings.Contains(v, "could not load o/alpha — g to retry") || strings.Contains(v, "o/beta") {
		t.Errorf("only the failing repo must be named:\n%s", v)
	}
	// alpha loads on the next try: the error goes, the all-clear shows.
	s = feed(t, s, prsLoadedMsg{repo: repoA})
	if v := s.View(); strings.Contains(v, "could not load") || !strings.Contains(v, "No open or recently merged pull requests") {
		t.Errorf("after a successful load:\n%s", v)
	}
}

func TestPRListRefreshUsesPRInterval(t *testing.T) {
	l := newTestPRList(t, &fakePRClient{}, prCfg("o/alpha"))
	start := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	clock := start
	l.now = func() time.Time { return clock }
	l.lastLoad = start

	cmd, next := l.refresh()
	if next != 60*time.Second {
		t.Errorf("next = %v, want 60s (prs.refreshIntervalSeconds)", next)
	}
	if cmd != nil {
		t.Error("no reload before the interval elapsed")
	}

	clock = start.Add(61 * time.Second)
	cmd, next = l.refresh()
	if cmd == nil {
		t.Error("a reload is due once the interval elapsed")
	}
	if next != 60*time.Second {
		t.Errorf("next = %v, want 60s", next)
	}
}

func TestPRListEnterEmitsOpenDetail(t *testing.T) {
	pr := gh.PR{Repo: repoA, Number: 9, Title: "x", Author: "me", State: "OPEN"}
	l := newTestPRList(t, &fakePRClient{}, prCfg("o/alpha"))
	s := feed(t, l, viewerLoadedMsg{login: "me"}, prsLoadedMsg{repo: repoA, prs: []gh.PR{pr}})

	_, cmd := s.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("Enter on a row must emit a command")
	}
	m, ok := cmd().(openPRDetailMsg)
	if !ok {
		t.Fatalf("want openPRDetailMsg, got %T", cmd())
	}
	if m.row.PR.Number != 9 || m.row.Group != prs.GroupMine {
		t.Errorf("wrong row: %+v", m.row)
	}
}

func TestPRListOOpensPRInBrowser(t *testing.T) {
	pr := gh.PR{Repo: repoA, Number: 9, Title: "x", Author: "me", State: "OPEN"}
	fc := &fakePRClient{}
	l := newTestPRList(t, fc, prCfg("o/alpha"))
	s := feed(t, l, viewerLoadedMsg{login: "me"}, prsLoadedMsg{repo: repoA, prs: []gh.PR{pr}})

	_, cmd := s.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("o")})
	if cmd == nil {
		t.Fatal("o must emit a command")
	}
	cmd()
	if len(fc.opened) != 1 || fc.opened[0] != "o/alpha#9" {
		t.Errorf("opened = %v, want [o/alpha#9]", fc.opened)
	}
}

func TestPRListLoadsViewerAndEveryFavorite(t *testing.T) {
	fc := &fakePRClient{viewer: "me", prs: map[string][]gh.PR{
		"o/alpha": {{Repo: repoA, Number: 1, Author: "me", State: "OPEN"}},
	}}
	dir := t.TempDir()
	_, cmd := newPRList(fc, prCfg("o/alpha", "o/beta"), prs.ReviewStore{Dir: dir}, prs.LearnState{Path: dir + "/l.json"}, "", nil)
	msgs := runBatch(cmd)
	var viewers, loads int
	for _, m := range msgs {
		switch m.(type) {
		case viewerLoadedMsg:
			viewers++
		case prsLoadedMsg:
			loads++
		}
	}
	if viewers != 1 || loads != 2 {
		t.Errorf("got %d viewer and %d PR loads, want 1 and 2 (%#v)", viewers, loads, msgs)
	}
}

// runBatch executes a (possibly batched or sequenced) command and collects
// its messages.
func runBatch(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if p, ok := msg.(prPreparedMsg); ok {
		return append([]tea.Msg{msg}, p.msg) // tests look for the outcome too
	}
	if cmds, ok := sequenceCmds(msg); ok {
		var out []tea.Msg
		for _, c := range cmds {
			out = append(out, runBatch(c)...)
		}
		return out
	}
	if b, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, c := range b {
			out = append(out, runBatch(c)...)
		}
		return out
	}
	return []tea.Msg{msg}
}

func TestPRListReadsFilesOnlyForReposWithALibDir(t *testing.T) {
	fc := &fakePRClient{viewer: "me"}
	cfg := prCfg("o/alpha", "o/beta")
	cfg.PRs.LibDirs = map[string]string{"o/alpha": "libs/"}
	dir := t.TempDir()
	_, cmd := newPRList(fc, cfg, prs.ReviewStore{Dir: dir}, prs.LearnState{Path: dir + "/l.json"}, "", nil)
	runBatch(cmd)
	if !fc.files["o/alpha"] || fc.files["o/beta"] {
		t.Errorf("withFiles per repo: %v", fc.files)
	}
}

func TestPRListMarksPRsTouchingTheLibDir(t *testing.T) {
	touches := gh.PR{Repo: repoA, Number: 1, Title: "x", Author: "me", State: "OPEN",
		Files: []string{"apps/a.ts", "libs/core/b.ts"}}
	other := gh.PR{Repo: repoA, Number: 2, Title: "y", Author: "me", State: "OPEN",
		Files: []string{"apps/a.ts"}}
	cfg := prCfg("o/alpha")
	cfg.PRs.LibDirs = map[string]string{"o/alpha": "libs"}
	l := newTestPRList(t, &fakePRClient{}, cfg)
	s := feed(t, l, tea.WindowSizeMsg{Width: 120, Height: 30}, viewerLoadedMsg{login: "me"},
		prsLoadedMsg{repo: repoA, prs: []gh.PR{touches, other}})
	v := s.View()
	if !strings.Contains(lineWith(v, "alpha#1"), " lib ") {
		t.Errorf("a PR touching libs/ must be marked:\n%s", v)
	}
	if strings.Contains(lineWith(v, "alpha#2"), "lib") {
		t.Errorf("a PR outside libs/ must not be marked:\n%s", v)
	}
}

func TestPRListNoLibColumnWithoutLibDirs(t *testing.T) {
	pr := gh.PR{Repo: repoA, Number: 1, Title: "x", Author: "me", State: "OPEN", Files: []string{"libs/b.ts"}}
	l := newTestPRList(t, &fakePRClient{}, prCfg("o/alpha"))
	s := feed(t, l, tea.WindowSizeMsg{Width: 120, Height: 30}, viewerLoadedMsg{login: "me"},
		prsLoadedMsg{repo: repoA, prs: []gh.PR{pr}})
	if strings.Contains(lineWith(s.View(), "alpha#1"), "lib") {
		t.Errorf("no lib marker without prs.libDirs:\n%s", s.View())
	}
}

func TestPRListNoFavoritesHint(t *testing.T) {
	l := newTestPRList(t, &fakePRClient{}, prCfg())
	if v := l.View(); !strings.Contains(v, "No favorites: add repos with f on the home screen.") {
		t.Errorf("missing hint:\n%s", v)
	}
}

func TestPRListShowsClaudeReviewState(t *testing.T) {
	pr := gh.PR{Repo: repoA, Number: 5, Title: "x", Author: "me", State: "OPEN", HeadSHA: "abc"}
	dir := t.TempDir()
	store := prs.ReviewStore{Dir: dir}
	if err := store.Save(repoA, 5, prs.ReviewMeta{HeadSHA: "abc"}, []byte("ok")); err != nil {
		t.Fatal(err)
	}
	l, _ := newPRList(&fakePRClient{}, prCfg("o/alpha"), store, prs.LearnState{Path: dir + "/l.json"}, "", nil)
	s := feed(t, l, viewerLoadedMsg{login: "me"}, prsLoadedMsg{repo: repoA, prs: []gh.PR{pr}})
	if !strings.Contains(lineWith(s.View(), "alpha#5"), "✓") {
		t.Errorf("an up-to-date review must show ✓:\n%s", s.View())
	}
	l.running[prKey(repoA, 5)] = true
	if !strings.Contains(lineWith(s.View(), "alpha#5"), "…") {
		t.Errorf("a running review must show …:\n%s", s.View())
	}
}

func TestPRListStripsTerminalEscapes(t *testing.T) {
	pr := gh.PR{Repo: repoA, Number: 1, Title: "\x1b[31mred\x1b]0;pwn\x07", Author: "me", State: "OPEN"}
	l := newTestPRList(t, &fakePRClient{}, prCfg("o/alpha"))
	s := feed(t, l, viewerLoadedMsg{login: "me"}, prsLoadedMsg{repo: repoA, prs: []gh.PR{pr}})
	v := s.View()
	if strings.ContainsAny(v, "\x1b\x07") {
		t.Errorf("view must carry no ESC/BEL from GitHub data:\n%q", v)
	}
	if !strings.Contains(v, "red") {
		t.Errorf("the title's text must remain:\n%s", v)
	}
}

func TestPRListPausesAutoRefreshOnLowBudget(t *testing.T) {
	l := newTestPRList(t, &fakePRClient{}, prCfg("o/alpha"))
	start := time.Date(2026, 12, 9, 10, 0, 0, 0, time.Local)
	clock := start
	l.now = func() time.Time { return clock }
	l.lastLoad = start
	pr := gh.PR{Repo: repoA, Number: 1, Title: "one", Author: "me", State: "OPEN"}
	reset := start.Add(40 * time.Minute)
	s := feed(t, l, viewerLoadedMsg{login: "me"},
		prsLoadedMsg{repo: repoA, prs: []gh.PR{pr}, rate: gh.RateLimit{Remaining: 299, ResetAt: reset}})

	if v := s.View(); !strings.Contains(v, "GitHub API budget low — auto-refresh paused until 10:40") {
		t.Errorf("the pause must be shown:\n%s", v)
	}
	clock = start.Add(5 * time.Minute)
	if cmd, _ := l.refresh(); cmd != nil {
		t.Error("an automatic refresh must be skipped while the budget is low")
	}
	if _, cmd := s.Update(key("g")); cmd == nil {
		t.Error("g must still refresh")
	}

	clock = reset.Add(time.Second)
	if cmd, _ := l.refresh(); cmd == nil {
		t.Error("once the budget is reset, the refresh must resume")
	}
	if strings.Contains(s.View(), "budget low") {
		t.Errorf("no pause after the reset:\n%s", s.View())
	}
}

func TestPRListRefreshesWithEnoughBudget(t *testing.T) {
	l := newTestPRList(t, &fakePRClient{}, prCfg("o/alpha"))
	start := time.Date(2026, 12, 9, 10, 0, 0, 0, time.Local)
	clock := start
	l.now = func() time.Time { return clock }
	l.lastLoad = start
	s := feed(t, l, viewerLoadedMsg{login: "me"},
		prsLoadedMsg{repo: repoA, rate: gh.RateLimit{Remaining: 300, ResetAt: start.Add(time.Hour)}})
	clock = start.Add(61 * time.Second)
	if cmd, _ := l.refresh(); cmd == nil {
		t.Error("300 points left is enough to refresh")
	}
	if strings.Contains(s.View(), "budget low") {
		t.Errorf("no pause:\n%s", s.View())
	}
}

func TestPRListShowsViewerError(t *testing.T) {
	l := newTestPRList(t, &fakePRClient{}, prCfg("o/alpha"))
	s := feed(t, l, viewerLoadedMsg{err: errorString("401")}, prsLoadedMsg{repo: repoA})
	if v := s.View(); !strings.Contains(v, "could not read your GitHub login — g to retry") {
		t.Errorf("a viewer error must be shown instead of Loading:\n%s", v)
	}
	// g retries: the viewer is requested again and the line goes back to Loading.
	_, cmd := s.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("g")})
	var viewers int
	for _, m := range runBatch(cmd) {
		if _, ok := m.(viewerLoadedMsg); ok {
			viewers++
		}
	}
	if viewers != 1 {
		t.Errorf("g must request the viewer again, got %d requests", viewers)
	}
	s = feed(t, s, viewerLoadedMsg{login: "me"})
	if strings.Contains(s.View(), "could not read") {
		t.Errorf("a successful retry must clear the line:\n%s", s.View())
	}
}

func TestPRListShowsAuthorOnEveryRow(t *testing.T) {
	mine := gh.PR{Repo: repoA, Number: 1, Title: "my change", Author: "me", State: "OPEN"}
	theirs := gh.PR{Repo: repoA, Number: 2, Title: "their change", Author: "bob", State: "OPEN",
		RequestedReviewers: []string{"me"}}
	l := newTestPRList(t, &fakePRClient{}, prCfg("o/alpha"))
	s := feed(t, l, tea.WindowSizeMsg{Width: 120, Height: 30}, viewerLoadedMsg{login: "me"},
		prsLoadedMsg{repo: repoA, prs: []gh.PR{mine, theirs}})
	v := s.View()
	if !strings.Contains(lineWith(v, "alpha#1"), "me") {
		t.Errorf("my own PR must name its author:\n%s", v)
	}
	if !strings.Contains(lineWith(v, "alpha#2"), "bob") {
		t.Errorf("a PR to review must name its author:\n%s", v)
	}
}

func TestPRListShowsAuthorWhenEveryRowIsMine(t *testing.T) {
	mine := gh.PR{Repo: repoA, Number: 1, Title: "x", Author: "me", State: "OPEN"}
	l := newTestPRList(t, &fakePRClient{}, prCfg("o/alpha"))
	s := feed(t, l, tea.WindowSizeMsg{Width: 120, Height: 30}, viewerLoadedMsg{login: "me"},
		prsLoadedMsg{repo: repoA, prs: []gh.PR{mine}})
	if !strings.Contains(lineWith(s.View(), "alpha#1"), " me") {
		t.Errorf("the author column must exist even when every row is mine:\n%s", s.View())
	}
}

func TestPRListShowsOthersPRs(t *testing.T) {
	mine := gh.PR{Repo: repoA, Number: 1, Title: "my change", Author: "me", State: "OPEN"}
	other := gh.PR{Repo: repoA, Number: 2, Title: "alice change", Author: "alice", State: "OPEN"}
	merged := gh.PR{Repo: repoA, Number: 3, Title: "alice merged", Author: "alice", State: "MERGED"}
	l := newTestPRList(t, &fakePRClient{}, prCfg("o/alpha"))
	s := feed(t, l, tea.WindowSizeMsg{Width: 120, Height: 30}, viewerLoadedMsg{login: "me"},
		prsLoadedMsg{repo: repoA, prs: []gh.PR{mine, other, merged}})
	v := s.View()
	for _, want := range []string{"Others", "alpha#2", "Recently merged", "alpha#3"} {
		if !strings.Contains(v, want) {
			t.Errorf("view must show %q:\n%s", want, v)
		}
	}
	if strings.Index(v, "Others") > strings.Index(v, "Recently merged") {
		t.Errorf("Others must come before Recently merged:\n%s", v)
	}
}

func TestPRListPagesThroughRows(t *testing.T) {
	var many []gh.PR
	for n := 1; n <= 45; n++ {
		many = append(many, gh.PR{Repo: repoA, Number: n, Title: "x", Author: "alice", State: "OPEN",
			UpdatedAt: time.Unix(int64(1000-n), 0)})
	}
	l := newTestPRList(t, &fakePRClient{}, prCfg("o/alpha")) // 20 rows per page
	s := feed(t, l, tea.WindowSizeMsg{Width: 120, Height: 40}, viewerLoadedMsg{login: "me"},
		prsLoadedMsg{repo: repoA, prs: many})

	step := func(k tea.KeyMsg, cursor int, window string) {
		t.Helper()
		s = feed(t, s, k)
		if l.cursor != cursor {
			t.Errorf("after %s: cursor = %d, want %d", k, l.cursor, cursor)
		}
		if v := s.View(); !strings.Contains(v, window) {
			t.Errorf("after %s: want %q in\n%s", k, window, v)
		}
	}
	step(tea.KeyMsg{Type: tea.KeyPgDown}, 20, "PRs 21–40 / 45")
	step(tea.KeyMsg{Type: tea.KeyRight}, 40, "PRs 26–45 / 45")
	step(tea.KeyMsg{Type: tea.KeyPgDown}, 44, "PRs 26–45 / 45") // stops on the last row
	step(tea.KeyMsg{Type: tea.KeyPgUp}, 24, "PRs 6–25 / 45")
	step(tea.KeyMsg{Type: tea.KeyLeft}, 4, "PRs 1–20 / 45")
	step(tea.KeyMsg{Type: tea.KeyEnd}, 44, "PRs 26–45 / 45")
	step(tea.KeyMsg{Type: tea.KeyHome}, 0, "PRs 1–20 / 45")
}
