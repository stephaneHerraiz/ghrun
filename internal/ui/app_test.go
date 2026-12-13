package ui

import (
	"context"
	"os/exec"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stephaneHerraiz/ghrun/internal/config"
	"github.com/stephaneHerraiz/ghrun/internal/explain"
	"github.com/stephaneHerraiz/ghrun/internal/gh"
	"github.com/stephaneHerraiz/ghrun/internal/prs"
)

func newTestApp() App {
	cfg := config.Default()
	cfg.DefaultOrg = "test-org" // non-empty → dashboard root (not the org picker)
	a := NewApp(nil, cfg)
	a.width, a.height = 80, 24
	return a
}

func TestPushPopStack(t *testing.T) {
	a := newTestApp()
	a.push(stubScreen{"one"})
	a.push(stubScreen{"two"})
	if a.top().Title() != "two" {
		t.Fatalf("top = %q, want two", a.top().Title())
	}
	a.pop()
	if a.top().Title() != "one" {
		t.Fatalf("after pop top = %q, want one", a.top().Title())
	}
	// Popping the last screen is a no-op (root stays).
	a.pop()
	if len(a.stack) != 1 {
		t.Fatalf("stack len = %d, want 1", len(a.stack))
	}
}

func TestQuitKey(t *testing.T) {
	a := newTestApp()
	a.push(stubScreen{"root"})
	_, cmd := a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	if cmd == nil {
		t.Fatal("expected quit command")
	}
	if msg := cmd(); msg == nil {
		t.Fatal("quit command returned nil msg")
	}
	// tea.Quit returns tea.QuitMsg
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatalf("expected QuitMsg, got %T", cmd())
	}
}

func TestEscPopsScreen(t *testing.T) {
	a := newTestApp()
	a.push(stubScreen{"root"})
	a.push(stubScreen{"child"})
	model, _ := a.Update(tea.KeyMsg{Type: tea.KeyEsc})
	got := model.(App)
	if got.top().Title() != "root" {
		t.Fatalf("after esc top = %q, want root", got.top().Title())
	}
}

func TestErrMsgSetsFooterError(t *testing.T) {
	a := newTestApp()
	a.push(stubScreen{"root"})
	model, _ := a.Update(errMsg{err: errorString("boom")})
	got := model.(App)
	if !strings.Contains(got.View(), "boom") {
		t.Fatalf("view missing error; view=\n%s", got.View())
	}
}

func TestFooterErrorIsOneCleanLineWithinWidth(t *testing.T) {
	a := newTestApp()
	a.push(stubScreen{"root"})
	long := "gh api graphql: exit status 1: \x1b[31mred\x1b[0m\nsecond line " + strings.Repeat("x", 200)
	model, _ := a.Update(errMsg{err: errorString(long)})
	footer := model.(App).footer()
	errLine := strings.Split(footer, "\n")[0]
	if strings.Contains(errLine, "\x1b[31m") || !strings.Contains(errLine, "red second line") {
		t.Errorf("error line not cleaned: %q", errLine)
	}
	if w := ansi.StringWidth(errLine); w > 80 {
		t.Errorf("error line is %d wide, terminal is 80: %q", w, errLine)
	}
}

func TestAppTickReArmsAndRefreshesTop(t *testing.T) {
	a := newTestApp() // dashboard (a refresher) on the stack
	_, cmd := a.Update(tickMsg{})
	if cmd == nil {
		t.Fatal("app tick must re-arm the single ticker")
	}
	// A non-refresher top (stubScreen) must still keep the ticker alive.
	a.push(stubScreen{"x"})
	_, cmd = a.Update(tickMsg{})
	if cmd == nil {
		t.Fatal("app tick must re-arm even when top is not a refresher")
	}
}

// TestFilteringDashboardSwallowsGlobalKeys verifies that while the dashboard is
// capturing filter input, a global key like "q" is delegated to the screen
// (not treated as quit).
func TestFilteringDashboardSwallowsGlobalKeys(t *testing.T) {
	cfg := config.Default()
	cfg.DefaultOrg = "test-org"
	cfg.Favorites = []string{"o/alpha", "o/beta"}
	var m tea.Model = NewApp(nil, cfg)

	// Drive '/' through the app so the routing path is exercised. '/' is not a
	// global key, so it delegates to the dashboard, which enters filtering.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})

	// Confirm the dashboard (top of stack) is now capturing input.
	d, ok := m.(App).top().(*dashboard)
	if !ok {
		t.Fatal("top screen is not a *dashboard")
	}
	if !d.capturingInput() {
		t.Fatal("dashboard should be in filtering mode after '/'")
	}

	// Now type 'q' — must NOT quit; the app must delegate it to the dashboard.
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	if cmd != nil {
		if _, isQuit := cmd().(tea.QuitMsg); isQuit {
			t.Fatal("'q' while filtering should not quit")
		}
	}
}

func TestAppPersistsFavoritesChange(t *testing.T) {
	a := newTestApp()
	var saved config.Config
	called := false
	a.saveConfig = func(c config.Config) error { saved = c; called = true; return nil }

	model, _ := a.Update(favoritesChangedMsg{favorites: []string{"acme/tool"}})
	got := model.(App)

	if !called {
		t.Fatal("favoritesChangedMsg should trigger a config save")
	}
	if len(saved.Favorites) != 1 || saved.Favorites[0] != "acme/tool" {
		t.Fatalf("saved favorites = %v, want [acme/tool]", saved.Favorites)
	}
	if len(got.cfg.Favorites) != 1 || got.cfg.Favorites[0] != "acme/tool" {
		t.Fatalf("in-memory favorites = %v, want [acme/tool]", got.cfg.Favorites)
	}
}

func TestAppDeliversCurrentSizeToPushedScreen(t *testing.T) {
	a := newTestApp() // width/height seeded to 80/24
	rec := &sizeRecordingScreen{}
	a.push(rec)
	if rec.gotWidth != 80 || rec.gotHeight != 24 {
		t.Fatalf("pushed screen received %dx%d, want 80x24 (size must be delivered on push)", rec.gotWidth, rec.gotHeight)
	}
}

func TestAppResizePropagatesToAllStackedScreens(t *testing.T) {
	a := newTestApp()
	r1, r2 := &sizeRecordingScreen{}, &sizeRecordingScreen{}
	a.stack = []Screen{r1, r2}
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	for i, r := range []*sizeRecordingScreen{r1, r2} {
		if r.gotWidth != 120 || r.gotHeight != 40 {
			t.Fatalf("stacked screen %d got %dx%d, want 120x40", i, r.gotWidth, r.gotHeight)
		}
	}
}

func TestNewAppShowsOrgPickerWhenNoDefaultOrg(t *testing.T) {
	// empty default org → picker
	a := NewApp(nil, config.Config{})
	if _, ok := a.top().(*orgpicker); !ok {
		t.Fatalf("top = %T, want *orgpicker when DefaultOrg empty", a.top())
	}
	// non-empty default org → dashboard
	b := NewApp(nil, config.Config{DefaultOrg: "acme"})
	if _, ok := b.top().(*dashboard); !ok {
		t.Fatalf("top = %T, want *dashboard when DefaultOrg set", b.top())
	}
}

func TestOrgSelectedSavesAndSwapsToDashboard(t *testing.T) {
	a := NewApp(nil, config.Config{}) // org picker root
	var saved config.Config
	a.saveConfig = func(c config.Config) error { saved = c; return nil }

	model, _ := a.Update(orgSelectedMsg{org: "acme"})
	got := model.(App)
	if saved.DefaultOrg != "acme" {
		t.Errorf("saved DefaultOrg = %q, want acme", saved.DefaultOrg)
	}
	if got.cfg.DefaultOrg != "acme" {
		t.Errorf("in-memory DefaultOrg = %q, want acme", got.cfg.DefaultOrg)
	}
	if _, ok := got.top().(*dashboard); !ok {
		t.Fatalf("top after selection = %T, want *dashboard", got.top())
	}
}

func TestPushMarksRunDetailExplainAvailable(t *testing.T) {
	a := NewApp(nil, config.Config{DefaultOrg: "acme"}).WithExplainService(&fakeExplainService{})
	rd, _ := newRunDetail(nil, gh.RepoRef{Owner: "o", Name: "r"}, 1)
	m, _ := a.Update(pushMsg{screen: rd})
	a2 := m.(App)
	got, ok := a2.top().(*rundetail)
	if !ok {
		t.Fatalf("top = %T, want *rundetail", a2.top())
	}
	if !got.explainAvailable {
		t.Error("pushed rundetail must have explainAvailable set")
	}

	b := NewApp(nil, config.Config{DefaultOrg: "acme"})
	rd2, _ := newRunDetail(nil, gh.RepoRef{Owner: "o", Name: "r"}, 2)
	m2, _ := b.Update(pushMsg{screen: rd2})
	if m2.(App).top().(*rundetail).explainAvailable {
		t.Error("no service: explainAvailable must stay false")
	}
}

func TestExplainRunMsgPushesExplainScreen(t *testing.T) {
	a := NewApp(nil, config.Config{DefaultOrg: "acme"}).WithExplainService(&fakeExplainService{})
	m, cmd := a.Update(explainRunMsg{repo: gh.RepoRef{Owner: "o", Name: "r"}, id: 5})
	if cmd == nil {
		t.Error("pushing explain must start the log fetch")
	}
	if _, ok := m.(App).top().(*explainScreen); !ok {
		t.Fatalf("top = %T", m.(App).top())
	}
}

func TestExplainRunMsgIgnoredWithoutService(t *testing.T) {
	a := NewApp(nil, config.Config{DefaultOrg: "acme"})
	before := len(a.stack)
	m, _ := a.Update(explainRunMsg{repo: gh.RepoRef{Owner: "o", Name: "r"}, id: 5})
	if len(m.(App).stack) != before {
		t.Error("explainRunMsg without a service must be a no-op")
	}
}

func TestExplainMsgsReachBuriedExplainScreen(t *testing.T) {
	a := NewApp(nil, config.Config{DefaultOrg: "acme"}).WithExplainService(&fakeExplainService{})
	es, _ := newExplain(nil, &fakeExplainService{}, gh.RepoRef{Owner: "o", Name: "r"}, 5, failedDetail())
	m, _ := a.Update(pushMsg{screen: es})
	es.Update(explainLogLoadedMsg{id: 5, text: "Error: boom"})
	es.Update(explainLocalMsg{id: 5, res: explain.LocalResult{}}) // miss -> asking claude
	m, _ = m.(App).Update(pushMsg{screen: stubScreen{title: "logs"}})
	m, _ = m.(App).Update(explainClaudeMsg{id: 5, res: explain.ClaudeResult{Explanation: "late answer", Source: "claude-sonnet-5"}})
	a2 := m.(App)
	buried, ok := a2.stack[len(a2.stack)-2].(*explainScreen)
	if !ok {
		t.Fatalf("stack[-2] = %T, want *explainScreen", a2.stack[len(a2.stack)-2])
	}
	if !strings.Contains(buried.View(), "late answer") {
		t.Errorf("buried explain screen missed the claude result:\n%s", buried.View())
	}
}

func TestAppStampsChatAvailabilityOnPush(t *testing.T) {
	a := NewApp(nil, config.Config{DefaultOrg: "acme"}).WithChatCacheDir("/cache")
	rd, _ := newRunDetail(nil, gh.RepoRef{Owner: "o", Name: "r"}, 5)
	m, _ := a.Update(pushMsg{screen: rd})
	if !m.(App).top().(*rundetail).chatAvailable {
		t.Error("chat should be available: enabled by default and a cache dir is set")
	}
}

func TestAppChatUnavailableWithoutCacheDir(t *testing.T) {
	a := NewApp(nil, config.Config{DefaultOrg: "acme"})
	rd, _ := newRunDetail(nil, gh.RepoRef{Owner: "o", Name: "r"}, 5)
	m, _ := a.Update(pushMsg{screen: rd})
	if m.(App).top().(*rundetail).chatAvailable {
		t.Error("no cache dir means no chat")
	}
}

func TestAppChatUnavailableWhenDisabled(t *testing.T) {
	off := false
	cfg := config.Config{DefaultOrg: "acme", Chat: config.ChatConfig{Enabled: &off}}
	a := NewApp(nil, cfg).WithChatCacheDir("/cache")
	rd, _ := newRunDetail(nil, gh.RepoRef{Owner: "o", Name: "r"}, 5)
	m, _ := a.Update(pushMsg{screen: rd})
	if m.(App).top().(*rundetail).chatAvailable {
		t.Error("chat.enabled: false must hide the feature")
	}
}

func TestAppSuspendsTickerWhileChatting(t *testing.T) {
	a := NewApp(nil, config.Config{DefaultOrg: "acme"}).WithChatCacheDir("/cache")

	m, cmd := a.Update(chatReadyMsg{cmd: exec.Command("true")})
	if cmd == nil {
		t.Fatal("chatReadyMsg must return the exec command")
	}
	if !m.(App).suspended {
		t.Fatal("the app must be marked suspended")
	}
	// A tick arriving while suspended is dropped, ticker chain included.
	if _, tickCmd := m.(App).Update(tickMsg{gen: m.(App).tickGen}); tickCmd != nil {
		t.Error("ticks must be dropped while suspended, with no rescheduling")
	}
}

func TestAppResumesAfterChat(t *testing.T) {
	a := NewApp(nil, config.Config{DefaultOrg: "acme"}).WithChatCacheDir("/cache")
	m, _ := a.Update(chatReadyMsg{cmd: exec.Command("true")})

	resumed, cmd := m.(App).Update(chatDoneMsg{})
	if resumed.(App).suspended {
		t.Error("chatDoneMsg must clear the suspended flag")
	}
	if cmd == nil {
		t.Fatal("chatDoneMsg must restart the ticker")
	}
	// A tick is honoured again.
	if _, tickCmd := resumed.(App).Update(tickMsg{gen: resumed.(App).tickGen}); tickCmd == nil {
		t.Error("the ticker must run again after the chat")
	}
}

func TestAppReportsChatError(t *testing.T) {
	a := NewApp(nil, config.Config{DefaultOrg: "acme"}).WithChatCacheDir("/cache")
	m, _ := a.Update(chatReadyMsg{cmd: exec.Command("true")})
	resumed, _ := m.(App).Update(chatDoneMsg{err: errorString("claude blew up")})
	if !strings.Contains(resumed.(App).View(), "claude blew up") {
		t.Errorf("the error must reach the footer:\n%s", resumed.(App).View())
	}
}

func TestAppPKeyOpensPRList(t *testing.T) {
	dir := t.TempDir()
	a := NewApp(&fakePRClient{}, prCfg("o/alpha")).
		WithPRs(prs.ReviewStore{Dir: dir}, prs.LearnState{Path: dir + "/l.json"}, dir, context.Background())
	a.push(stubScreen{"deep"})

	m, cmd := a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("P")})
	got := m.(App)
	if _, ok := got.top().(*prlist); !ok {
		t.Fatalf("top = %T, want *prlist", got.top())
	}
	if len(got.stack) != 2 {
		t.Errorf("stack len = %d, want home + PR list", len(got.stack))
	}
	if cmd == nil {
		t.Error("opening the list must start its loads")
	}
	if !strings.Contains(got.View(), "[P]Rs") {
		t.Errorf("footer must advertise [P]Rs:\n%s", got.View())
	}
}

func TestAppPKeyNoopWhenDisabled(t *testing.T) {
	dir := t.TempDir()
	off := false
	cfg := prCfg("o/alpha")
	cfg.PRs.Enabled = &off
	a := NewApp(&fakePRClient{}, cfg).
		WithPRs(prs.ReviewStore{Dir: dir}, prs.LearnState{Path: dir + "/l.json"}, dir, context.Background())

	m, cmd := a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("P")})
	if _, ok := m.(App).top().(*dashboard); !ok {
		t.Fatalf("top = %T, want the dashboard untouched", m.(App).top())
	}
	if cmd != nil {
		t.Error("P must be a no-op when PRs are disabled")
	}
	if strings.Contains(m.(App).View(), "[P]Rs") {
		t.Error("footer must not advertise a disabled feature")
	}

	// Enabled in config but never wired (no state dir): still a no-op.
	b := NewApp(&fakePRClient{}, prCfg("o/alpha"))
	m, _ = b.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("P")})
	if _, ok := m.(App).top().(*dashboard); !ok {
		t.Fatalf("without WithPRs, top = %T, want the dashboard", m.(App).top())
	}
}

func TestAppCachesViewerLogin(t *testing.T) {
	dir := t.TempDir()
	a := NewApp(&fakePRClient{}, prCfg("o/alpha")).
		WithPRs(prs.ReviewStore{Dir: dir}, prs.LearnState{Path: dir + "/l.json"}, dir, context.Background())
	m, _ := a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("P")})
	m, _ = m.(App).Update(viewerLoadedMsg{login: "me"})
	got := m.(App)
	if got.viewer != "me" {
		t.Errorf("viewer = %q, want me", got.viewer)
	}
	if got.top().(*prlist).viewer != "me" {
		t.Error("the viewer message must also reach the PR list")
	}
}

// slowRefresher is a refresher asking for a long delay until its next tick,
// like the PR list.
type slowRefresher struct{ stubScreen }

func (s slowRefresher) Update(tea.Msg) (Screen, tea.Cmd) { return s, nil }
func (slowRefresher) refresh() (tea.Cmd, time.Duration)  { return nil, time.Minute }

func TestAppCapsTickWhenTopChanges(t *testing.T) {
	a := newTestApp()
	a.push(stubScreen{"under"})
	a.push(slowRefresher{stubScreen{"slow"}})
	m, _ := a.Update(tickMsg{gen: a.tickGen}) // the chain is now a minute away
	before := m.(App).tickGen

	// Esc reveals a screen that must not wait a minute for its first poll:
	// a new chain starts at the base interval and the old one is retired.
	m, cmd := m.(App).Update(tea.KeyMsg{Type: tea.KeyEsc})
	got := m.(App)
	if cmd == nil || got.tickGen == before {
		t.Fatal("leaving a slow screen must start a new tick chain")
	}
	if _, c := got.Update(tickMsg{gen: before}); c != nil {
		t.Error("a tick of the retired chain must be dropped, not re-armed")
	}
	if _, c := got.Update(tickMsg{gen: got.tickGen}); c == nil {
		t.Error("the live chain must re-arm")
	}

	// Already at the base cadence: navigating does not restart the chain.
	m, _ = got.Update(tickMsg{gen: got.tickGen})
	m, cmd = m.(App).Update(pushMsg{screen: stubScreen{"next"}})
	if cmd != nil || m.(App).tickGen != got.tickGen {
		t.Error("a chain already at the base interval must be left alone")
	}
}

// prsLoadedRepos runs the list's load and returns the repos it fetched.
func prsLoadedRepos(l *prlist) []string {
	var repos []string
	for _, m := range runBatch(l.loadCmd()) {
		if pm, ok := m.(prsLoadedMsg); ok {
			repos = append(repos, pm.repo.String())
		}
	}
	sort.Strings(repos)
	return repos
}

func TestAppPKeyScopesToSelectedRepo(t *testing.T) {
	dir := t.TempDir()
	a := NewApp(&fakePRClient{viewer: "me"}, prCfg("o/alpha", "o/beta")).
		WithPRs(prs.ReviewStore{Dir: dir}, prs.LearnState{Path: dir + "/l.json"}, dir, context.Background())

	m, _ := a.Update(enterRepoMsg{repo: repoB})
	m, _ = m.(App).Update(key("P"))
	got := m.(App)
	l, ok := got.top().(*prlist)
	if !ok {
		t.Fatalf("top = %T, want *prlist", got.top())
	}
	if repos := prsLoadedRepos(l); !slices.Equal(repos, []string{"o/beta"}) {
		t.Errorf("loaded %v, want only the selected repo o/beta", repos)
	}
	if !strings.Contains(l.Title(), "o/beta") {
		t.Errorf("title = %q, want it to name o/beta", l.Title())
	}
	if r, ok := got.currentRepo(); !ok || r != repoB {
		t.Errorf("current repo = %v %v, want o/beta kept selected", r, ok)
	}
}

func TestAppPKeyFromHomeListsEveryFavorite(t *testing.T) {
	dir := t.TempDir()
	a := NewApp(&fakePRClient{viewer: "me"}, prCfg("o/alpha", "o/beta")).
		WithPRs(prs.ReviewStore{Dir: dir}, prs.LearnState{Path: dir + "/l.json"}, dir, context.Background())

	m, _ := a.Update(key("P"))
	l := m.(App).top().(*prlist)
	if repos := prsLoadedRepos(l); !slices.Equal(repos, []string{"o/alpha", "o/beta"}) {
		t.Errorf("loaded %v, want every favorite", repos)
	}
	if l.Title() != "Pull requests" {
		t.Errorf("title = %q, want the unscoped title", l.Title())
	}
}
