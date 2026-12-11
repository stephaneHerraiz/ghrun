package ui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stephaneHerraiz/ghrun/internal/config"
	"github.com/stephaneHerraiz/ghrun/internal/gh"
	"github.com/stephaneHerraiz/ghrun/internal/prclaude"
	"github.com/stephaneHerraiz/ghrun/internal/prs"
)

// inputCapturer is implemented by screens that consume raw keystrokes (e.g. a
// filter box), so the app shell must not treat those keys as global shortcuts.
type inputCapturer interface{ capturingInput() bool }

// errBannerTTL is how long a non-fatal error stays in the footer before it
// auto-clears.
const errBannerTTL = 6 * time.Second

// App is the root Bubbletea model: it owns the screen stack and global chrome.
type App struct {
	client     GHClient
	cfg        config.Config
	stack      []Screen
	repo       *gh.RepoRef // current repo context (nil at dashboard)
	width      int
	height     int
	errText    string
	noteText   string // a non-error footer notice, cleared like errText
	showHelp   bool
	saveConfig func(config.Config) error
	explainSvc ExplainService // nil when explain is disabled or unconfigured

	chatCacheDir string // empty: chat unavailable
	suspended    bool   // true while an external process owns the terminal

	// The single ticker chain: tickGen names the live chain (beats of older
	// chains are dropped), tickDelay is the delay of its pending beat.
	tickGen   int
	tickDelay time.Duration

	// Pull requests area (enabled by WithPRs).
	prStore    prs.ReviewStore
	prLearned  prs.LearnState
	prStateDir string          // empty: the PR area is unavailable
	prCtx      context.Context // cancelled by main on exit, killing running reviews
	viewer     string          // the authenticated login, cached from viewerLoadedMsg
	reviewing  map[string]bool // Claude reviews in progress, keyed by prKey
	preparing  map[string]bool // PR chats/learns being prepared, keyed by prKey
}

// homeScreen returns the home/initial screen: the org picker until a default
// org is chosen, then the multi-repo dashboard.
func (a App) homeScreen() (Screen, tea.Cmd) {
	if a.cfg.DefaultOrg == "" {
		return newOrgPicker(a.client)
	}
	return newDashboard(a.client, a.cfg)
}

// NewApp builds the root model seeding the initial screen via homeScreen.
func NewApp(c GHClient, cfg config.Config) App {
	a := App{
		client:     c,
		cfg:        cfg,
		saveConfig: func(cf config.Config) error { return cf.Save() },
	}
	s, _ := a.homeScreen()
	a.stack = []Screen{s}
	return a
}

// WithExplainService enables the run-failure explanation feature. Screens
// never hold the service themselves: rundetail emits explainRunMsg and the
// App resolves it here.
func (a App) WithExplainService(s ExplainService) App {
	a.explainSvc = s
	return a
}

// WithChatCacheDir enables the "discuss this run with Claude" feature by
// giving the App somewhere to write per-run context files.
func (a App) WithChatCacheDir(dir string) App {
	a.chatCacheDir = dir
	return a
}

// chatEnabled reports whether the chat feature can be offered.
func (a App) chatEnabled() bool {
	return a.chatCacheDir != "" && a.cfg.Chat.IsEnabled()
}

// WithPRs enables the pull requests area: where Claude reviews are stored,
// the learned-PR state, a state dir for per-PR scratch files, and the context
// running reviews are bound to.
func (a App) WithPRs(store prs.ReviewStore, learned prs.LearnState, stateDir string, ctx context.Context) App {
	a.prStore = store
	a.prLearned = learned
	a.prStateDir = stateDir
	a.prCtx = ctx
	return a
}

// prsEnabled reports whether the pull requests area can be offered.
func (a App) prsEnabled() bool {
	return a.cfg.PRs.IsEnabled() && a.prStateDir != ""
}

// tickInterval is the app's base polling cadence, floored for safety.
func (a App) tickInterval() time.Duration {
	s := a.cfg.RefreshIntervalSeconds
	if s < 1 {
		s = 4
	}
	return time.Duration(s) * time.Second
}

// Init kicks off the initial screen's load and starts the single app ticker.
func (a App) Init() tea.Cmd {
	var initCmd tea.Cmd
	switch s := a.top().(type) {
	case *dashboard:
		initCmd = s.initCmd()
	case *orgpicker:
		initCmd = s.initCmd()
	}
	return tea.Batch(initCmd, tickCmd(a.tickGen, a.tickInterval()))
}

// retick is called when the visible screen changes. A slow screen (the PR
// list polls every minute) may have pushed the pending beat far out; the
// screen now on top must not wait that long for its first refresh. When the
// pending beat is later than the base interval, a new chain starts at the base
// interval and the old one is retired (its beat will be dropped), so exactly
// one chain is ever live. Otherwise the pending beat is left alone.
func (a *App) retick() tea.Cmd {
	if a.suspended || a.tickDelay <= a.tickInterval() {
		return nil
	}
	a.tickGen++
	a.tickDelay = a.tickInterval()
	return tickCmd(a.tickGen, a.tickDelay)
}

// deliver hands msg to the topmost stacked screen that match accepts, buried
// or not, so a load that returns after another screen was pushed on top of
// its own isn't lost. Dropped when no screen matches.
func (a *App) deliver(msg tea.Msg, match func(Screen) bool) tea.Cmd {
	for i := len(a.stack) - 1; i >= 0; i-- {
		if match(a.stack[i]) {
			ns, cmd := a.stack[i].Update(msg)
			a.stack[i] = ns
			return cmd
		}
	}
	return nil
}

// push appends a screen to the top of the stack.
func (a *App) push(s Screen) { a.stack = append(a.stack, a.show(s)) }

// show delivers the current terminal size to a screen as it becomes visible, so
// a freshly created screen renders at full width without waiting for the next
// resize event. A zero size (before the first WindowSizeMsg) is left untouched.
func (a *App) show(s Screen) Screen {
	if s == nil || a.width <= 0 {
		return s
	}
	ns, _ := s.Update(tea.WindowSizeMsg{Width: a.width, Height: a.height})
	return ns
}

// pop removes the top screen unless it is the only remaining one.
func (a *App) pop() {
	if len(a.stack) > 1 {
		a.stack = a.stack[:len(a.stack)-1]
	}
}

// top returns the currently visible screen (top of stack).
func (a App) top() Screen {
	if len(a.stack) == 0 {
		return nil
	}
	return a.stack[len(a.stack)-1]
}

// currentRepo reports whether a repo context has been set.
func (a App) currentRepo() (gh.RepoRef, bool) {
	if a.repo == nil {
		return gh.RepoRef{}, false
	}
	return *a.repo, true
}

// replaceTop swaps the top-of-stack screen in place.
func (a *App) replaceTop(s Screen) {
	if len(a.stack) == 0 {
		a.stack = []Screen{s}
		return
	}
	a.stack[len(a.stack)-1] = s
}

// Update handles global keys and navigation, delegating the rest to the top screen.
func (a App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		a.width, a.height = m.Width, m.Height
		// Deliver the new size to every stacked screen so a buried screen is
		// correctly sized when it is revealed by a pop, not just the top one.
		for i, s := range a.stack {
			ns, _ := s.Update(msg)
			a.stack[i] = ns
		}
		return a, nil

	case tea.KeyMsg:
		// If the top screen is capturing text input (e.g. dashboard filter),
		// delegate the key directly without checking global shortcuts.
		if c, ok := a.top().(inputCapturer); ok && c.capturingInput() {
			ns, cmd := a.top().Update(m)
			a.replaceTop(ns)
			return a, cmd
		}

		switch m.String() {
		case keyQuit, "ctrl+c":
			return a, tea.Quit
		case keyBack:
			a.pop()
			return a, a.retick()
		case keyHelp:
			a.showHelp = !a.showHelp
			return a, nil
		case keyRepos:
			return a.handleGoto(gotoReposMsg{})
		case keyPRs:
			if a.prsEnabled() {
				return a.handleGoto(gotoPRsMsg{})
			}
			return a, nil // disabled: swallow, don't leak the key to the screen
		case keyWorkflows:
			if _, ok := a.currentRepo(); ok {
				return a.handleGoto(gotoWorkflowsMsg{})
			}
			return a, nil // no repo selected: swallow, don't leak the key to the screen
		case keyRuns:
			if _, ok := a.currentRepo(); ok {
				return a.handleGoto(gotoRunsMsg{})
			}
			return a, nil // no repo selected: swallow, don't leak the key to the screen
		}

	case viewerLoadedMsg:
		if m.err == nil {
			a.viewer = m.login
		}
		return a, a.deliver(msg, isPRList)
	case prsLoadedMsg:
		return a, a.deliver(msg, isPRList)
	case prChecksLoadedMsg:
		return a, a.deliver(msg, isPRDetail(m.repo, m.number))
	case prFeedbackLoadedMsg:
		return a, a.deliver(msg, isPRDetail(m.repo, m.number))
	case prRowLoadedMsg:
		return a, a.deliver(msg, isPRDetail(m.repo, m.number))
	case openPRDetailMsg:
		repo := m.row.PR.Repo
		a.repo = &repo
		d, cmd := newPRDetail(a.client, a.cfg, m.row, a.prStore)
		d.viewer = a.viewer
		d.reviewEnabled = a.cfg.Review.IsEnabled()
		d.workspace = prclaude.ResolveWorkspace(repo, a.cfg.PRs.Workspaces, a.cfg.Chat.CloneRoots)
		d.learned = a.prLearned
		d.readLearned()
		a.push(d)
		a.syncReviews(false)
		return a, tea.Batch(cmd, a.retick())
	case prPreparedMsg:
		delete(a.preparing, m.key)
		if a.noteText == m.note {
			a.noteText = ""
		}
		return a.Update(m.msg)
	case reviewRequestMsg:
		return a, a.requestReview(m)
	case prChatRequestMsg:
		return a, a.requestPRChat(m)
	case learnRequestMsg:
		return a, a.requestLearn(m)
	case learnReadyMsg:
		// Like chatReadyMsg: claude owns the terminal, the ticker is parked.
		a.suspended = true
		key, cutoff := m.key, m.cutoff
		return a, tea.ExecProcess(m.cmd, func(err error) tea.Msg {
			return learnDoneMsg{key: key, cutoff: cutoff, err: err}
		})
	case learnDoneMsg:
		if err := a.recordLearn(m); err != nil {
			a.errText = err.Error()
		} else {
			a.noteText = "learned from " + m.key
		}
		return a, tea.Batch(tea.Tick(errBannerTTL, func(time.Time) tea.Msg { return clearErrMsg{} }), a.resume())
	case noteMsg:
		a.noteText = m.text
		return a, tea.Tick(errBannerTTL, func(time.Time) tea.Msg { return clearErrMsg{} })
	case reviewDoneMsg:
		delete(a.reviewing, m.key)
		a.syncReviews(true)
		switch {
		case m.err != nil:
			a.errText = m.err.Error()
		case m.meta.ExitCode != 0:
			a.errText = fmt.Sprintf("review of %s failed (exit %d)", m.key, m.meta.ExitCode)
		default:
			a.noteText = fmt.Sprintf("review of %s done", m.key)
		}
		return a, tea.Tick(errBannerTTL, func(time.Time) tea.Msg { return clearErrMsg{} })

	case orgSelectedMsg:
		a.cfg.DefaultOrg = m.org
		var saveCmd tea.Cmd
		if a.saveConfig != nil {
			if err := a.saveConfig(a.cfg); err != nil {
				saveCmd = func() tea.Msg { return errMsg{err: fmt.Errorf("saving config: %w", err)} }
			}
		}
		dash, dashCmd := newDashboard(a.client, a.cfg)
		a.repo = nil
		a.stack = []Screen{a.show(dash)}
		return a, tea.Batch(saveCmd, dashCmd, a.retick())
	case favoritesChangedMsg:
		a.cfg.Favorites = m.favorites
		if a.saveConfig != nil {
			if err := a.saveConfig(a.cfg); err != nil {
				return a, func() tea.Msg { return errMsg{err: fmt.Errorf("saving favorites: %w", err)} }
			}
		}
		return a, nil
	case pushMsg:
		// Stamp feature availability on screens that surface it contextually.
		if rd, ok := m.screen.(*rundetail); ok {
			rd.explainAvailable = a.explainSvc != nil
			rd.chatAvailable = a.chatEnabled()
		}
		a.push(m.screen)
		return a, a.retick()
	case explainRunMsg:
		if a.explainSvc == nil {
			return a, nil
		}
		es, cmd := newExplain(a.client, a.explainSvc, m.repo, m.id, m.detail)
		a.push(es)
		return a, tea.Batch(cmd, a.retick())
	case explainLogLoadedMsg, explainLocalMsg, explainClaudeMsg:
		// Explain results must reach the explain screen even when it is
		// buried (e.g. raw logs were opened while claude was thinking) —
		// data messages otherwise only reach the top screen. Matching on the
		// run id keeps a late result from a popped screen out of a newer one.
		id := explainMsgID(msg)
		for i := len(a.stack) - 1; i >= 0; i-- {
			if es, ok := a.stack[i].(*explainScreen); ok && es.id == id {
				ns, cmd := a.stack[i].Update(msg)
				a.stack[i] = ns
				return a, cmd
			}
		}
		return a, nil
	case enterRepoMsg:
		repo := m.repo
		a.repo = &repo
		runs, cmd := newRuns(a.client, repo, a.cfg.RunListLimit, a.cfg.ListPageSize)
		a.push(runs)
		return a, tea.Batch(cmd, a.retick())
	case chatRequestMsg:
		if !a.chatEnabled() {
			return a, nil
		}
		return a, prepareChatCmd(a.client, a.cfg.Chat, a.chatCacheDir, m.repo, m.id, m.detail)
	case chatReadyMsg:
		// tea.ExecProcess hands the terminal to claude. The ticker is parked
		// meanwhile: it would otherwise keep firing gh calls for a screen
		// nobody can see, and the resumed chain would run alongside the one
		// chatDoneMsg starts.
		a.suspended = true
		return a, tea.ExecProcess(m.cmd, func(err error) tea.Msg { return chatDoneMsg{err: err} })
	case chatDoneMsg:
		var clear tea.Cmd
		if m.err != nil {
			// Set the banner here rather than emitting an errMsg: the ticker
			// restart below must go out in the same batch, and the auto-clear
			// mirrors what the errMsg case does.
			a.errText = fmt.Errorf("chat: %w", m.err).Error()
			clear = tea.Tick(errBannerTTL, func(time.Time) tea.Msg { return clearErrMsg{} })
		}
		return a, tea.Batch(clear, a.resume())

	case tickMsg:
		if m.gen != a.tickGen {
			return a, nil // a retired chain
		}
		if a.suspended {
			return a, nil // chatDoneMsg restarts the chain
		}
		// The app owns the single ticker: only the top screen refreshes, so buried
		// screens' chains can't multiply onto the top screen and over-poll gh.
		next := a.tickInterval()
		var reload tea.Cmd
		if r, ok := a.top().(refresher); ok {
			reload, next = r.refresh()
		}
		if next < time.Second {
			next = time.Second
		}
		a.tickDelay = next
		return a, tea.Batch(reload, tickCmd(a.tickGen, next))
	case errMsg:
		if m.err != nil {
			a.errText = m.err.Error()
			return a, tea.Tick(errBannerTTL, func(time.Time) tea.Msg { return clearErrMsg{} })
		}
		return a, nil
	case clearErrMsg:
		a.errText, a.noteText = "", ""
		return a, nil
	}

	// Delegate everything else to the top screen.
	if s := a.top(); s != nil {
		ns, cmd := s.Update(msg)
		a.replaceTop(ns)
		return a, cmd
	}
	return a, nil
}

// requestReview gates a review request and, when it passes, marks the PR as
// being reviewed and starts the review in the background.
func (a *App) requestReview(m reviewRequestMsg) tea.Cmd {
	if !a.prsEnabled() || !a.cfg.Review.IsEnabled() {
		return nil
	}
	fail := func(err error) tea.Cmd { return func() tea.Msg { return errMsg{err: err} } }
	pr := m.row.PR
	k := prKey(pr.Repo, pr.Number)
	if _, err := exec.LookPath(a.cfg.Review.ClaudeCmd); err != nil {
		return fail(fmt.Errorf("review unavailable: %w", err))
	}
	if a.reviewing[k] {
		return fail(errors.New("review already running"))
	}
	if !m.force && a.prStore.State(pr.Repo, pr.Number, pr.HeadSHA) == prs.ReviewCurrent {
		return func() tea.Msg { return reviewConfirmMsg{key: k} }
	}
	if a.reviewing == nil {
		a.reviewing = map[string]bool{}
	}
	a.reviewing[k] = true
	a.syncReviews(false)
	tmpDir := filepath.Join(a.prStateDir, "tmp")
	return runReviewCmd(a.prCtx, a.cfg, a.prStore, tmpDir, m.row)
}

// resume takes the terminal back after claude exited: it reloads the top
// screen and starts a new tick chain — a beat of the old one may still be
// pending if the session was shorter than its delay.
func (a *App) resume() tea.Cmd {
	a.suspended = false
	var reload tea.Cmd
	if r, ok := a.top().(refresher); ok {
		reload, _ = r.refresh()
	}
	a.tickGen++
	a.tickDelay = a.tickInterval()
	return tea.Batch(reload, tickCmd(a.tickGen, a.tickDelay))
}

// detailFeedback returns the feedback a stacked detail of pr already loaded,
// or nil when there is none.
func (a App) detailFeedback(pr gh.PR) *gh.PRFeedback {
	for _, s := range a.stack {
		if d, ok := s.(*prdetail); ok && d.is(pr.Repo, pr.Number) && d.feedbackOK {
			fb := d.feedback
			return &fb
		}
	}
	return nil
}

// requestPRChat gates a PR chat request and, when it passes, prepares the
// claude session in the repo's Claude workspace.
func (a *App) requestPRChat(m prChatRequestMsg) tea.Cmd {
	if !a.prsEnabled() || !a.cfg.Chat.IsEnabled() {
		return nil
	}
	pr := m.row.PR
	if _, err := exec.LookPath(a.cfg.Chat.ClaudeCmd); err != nil {
		return func() tea.Msg { return errMsg{err: fmt.Errorf("chat unavailable: %w", err)} }
	}
	k := prKey(pr.Repo, pr.Number)
	if a.preparing[k] {
		return nil
	}
	ws := prclaude.ResolveWorkspace(pr.Repo, a.cfg.PRs.Workspaces, a.cfg.Chat.CloneRoots)
	tmpDir := filepath.Join(a.prStateDir, "tmp")
	return a.prepare(k, "preparing the chat about "+k+"…",
		prChatCmd(a.client, a.cfg, a.prStore, a.prStateDir, tmpDir, m.row, ws, a.detailFeedback(pr)))
}

// prepare marks the PR keyed k as having a chat or learn in preparation,
// shows note, and wraps cmd so its outcome ends the preparation. While it
// runs, further c/L on that PR are ignored.
func (a *App) prepare(k, note string, cmd tea.Cmd) tea.Cmd {
	if a.preparing == nil {
		a.preparing = map[string]bool{}
	}
	a.preparing[k] = true
	a.noteText = note
	return func() tea.Msg { return prPreparedMsg{key: k, note: note, msg: cmd()} }
}

// requestLearn gates a learn request: claude and a workspace are required,
// and an open PR with unanswered threads asks first. When it passes, the
// remarks are gathered and the session prepared in the background.
func (a *App) requestLearn(m learnRequestMsg) tea.Cmd {
	if !a.prsEnabled() || !a.cfg.Learn.IsEnabled() {
		return nil
	}
	fail := func(err error) tea.Cmd { return func() tea.Msg { return errMsg{err: err} } }
	pr := m.row.PR
	k := prKey(pr.Repo, pr.Number)
	if a.preparing[k] {
		return nil
	}
	if _, err := exec.LookPath(a.cfg.Learn.ClaudeCmd); err != nil {
		return fail(fmt.Errorf("learn unavailable: %w", err))
	}
	ws := prclaude.ResolveWorkspace(pr.Repo, a.cfg.PRs.Workspaces, a.cfg.Chat.CloneRoots)
	if ws.Kind == prclaude.WorkspaceNone {
		return fail(fmt.Errorf("learn: no workspace for %s — set prs.workspaces[%q] or clone it under chat.cloneRoots",
			pr.Repo, pr.Repo.String()))
	}
	if a.viewer == "" {
		return fail(errors.New("learn: your GitHub login is not loaded yet"))
	}
	if !m.confirmed && pr.State == "OPEN" && m.row.Unanswered > 0 {
		n := m.row.Unanswered
		return func() tea.Msg { return learnConfirmMsg{key: k, unanswered: n} }
	}
	tmpDir := filepath.Join(a.prStateDir, "tmp")
	return a.prepare(k, "preparing the learn from "+k+"…",
		prLearnCmd(a.client, a.cfg, a.prLearned, a.viewer, a.prStateDir, tmpDir, m.row, ws, a.detailFeedback(pr)))
}

// recordLearn records a successful learn session and refreshes the learn
// state the PR screens show. A failed session records nothing.
func (a *App) recordLearn(m learnDoneMsg) error {
	if m.err != nil {
		return fmt.Errorf("learn: %w", m.err)
	}
	repo, number, err := parsePRKey(m.key)
	if err != nil {
		return fmt.Errorf("learn: %w", err)
	}
	if err := a.prLearned.Put(repo, number, prs.LearnEntry{Cutoff: m.cutoff, LearnedAt: time.Now()}); err != nil {
		return fmt.Errorf("recording the learn of %s: %w", m.key, err)
	}
	for _, s := range a.stack {
		switch s := s.(type) {
		case *prlist:
			if err := s.readLearned(); err != nil {
				return fmt.Errorf("reading learned PRs: %w", err)
			}
		case *prdetail:
			s.readLearned()
			s.layout()
		}
	}
	return nil
}

// syncReviews stamps the reviews in progress onto the stacked PR screens and,
// with reread, has them re-read their review state from the store.
func (a *App) syncReviews(reread bool) {
	for _, s := range a.stack {
		switch s := s.(type) {
		case *prlist:
			s.running = maps.Clone(a.reviewing)
			if s.running == nil {
				s.running = map[string]bool{}
			}
			if reread {
				s.readReviews()
			}
		case *prdetail:
			s.running = a.reviewing[prKey(s.pr().Repo, s.pr().Number)]
			if reread {
				s.readReview()
				s.layout()
			}
		}
	}
}

// handleGoto resolves a global navigation message into stack operations.
func (a App) handleGoto(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg.(type) {
	case gotoReposMsg:
		s, cmd := a.homeScreen()
		a.repo = nil
		a.stack = []Screen{a.show(s)}
		return a, tea.Batch(cmd, a.retick())
	case gotoPRsMsg:
		// A selected repo scopes the list to its PRs and stays selected;
		// from the home screen (no repo) the list spans every favorite.
		l, cmd := newPRList(a.client, a.cfg, a.prStore, a.prLearned, a.viewer, a.repo)
		a.stack = a.stack[:1]
		a.push(l)
		a.syncReviews(false)
		return a, tea.Batch(cmd, a.retick())
	case gotoWorkflowsMsg:
		repo, ok := a.currentRepo()
		if !ok {
			return a, nil
		}
		wf, cmd := newWorkflows(a.client, repo, a.cfg.ListPageSize)
		a.stack = a.stack[:1]
		a.push(wf)
		return a, tea.Batch(cmd, a.retick())
	case gotoRunsMsg:
		repo, ok := a.currentRepo()
		if !ok {
			return a, nil
		}
		runs, cmd := newRuns(a.client, repo, a.cfg.RunListLimit, a.cfg.ListPageSize)
		a.stack = a.stack[:1]
		a.push(runs)
		return a, tea.Batch(cmd, a.retick())
	}
	return a, nil
}

// breadcrumb builds the header path from repo + stack titles.
func (a App) breadcrumb() string {
	parts := []string{"ghrun"}
	if repo, ok := a.currentRepo(); ok {
		parts = append(parts, repo.String())
	}
	for _, s := range a.stack {
		if t := s.Title(); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, " › ")
}

// footer renders the key-hint line with an optional error banner. When help is
// toggled (?), it expands into a multi-line key reference.
func (a App) footer() string {
	var keys string
	if a.showHelp {
		lines := []string{
			"Navigation: [W] workflows · [U] runs · [R] repos (home) · esc back · q quit",
			"Lists: ↑/↓ move · Enter open · f favorite (home) · / filter (home)",
			"Runs: r rerun · f rerun-failed · x cancel · o open web · l logs · e explain · c chat · g refresh",
		}
		if a.prsEnabled() {
			lines[0] = "Navigation: [W] workflows · [U] runs · [R] repos (home) · [P] pull requests · esc back · q quit"
			actions := ""
			if a.cfg.Review.IsEnabled() {
				actions += " · v review with Claude"
			}
			if a.cfg.Chat.IsEnabled() {
				actions += " · c chat"
			}
			if a.cfg.Learn.IsEnabled() {
				actions += " · L learn"
			}
			lines = append(lines, "PRs: Enter detail"+actions+" · o open web · g refresh · detail: ↑/↓ checks · Enter run · pgup/pgdn scroll · w Claude review")
		}
		keys = strings.Join(append(lines, "? hide help"), "\n")
	} else {
		prKeys := ""
		if a.prsEnabled() {
			prKeys = "  [P]Rs"
		}
		keys = "[W]orkflows  [U] runs  [R]epos" + prKeys + "  ·  esc back  ?  help  q quit"
	}
	var banner string
	if a.noteText != "" {
		banner += okStyle.Render(fitLine(a.noteText, a.width)) + "\n"
	}
	if a.errText != "" {
		banner += errStyle.Render(fitLine("⚠ "+a.errText, a.width)) + "\n"
	}
	return banner + footerStyle.Render(keys)
}

// View renders breadcrumb + active screen + footer.
func (a App) View() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render(a.breadcrumb()))
	b.WriteString("\n\n")
	if s := a.top(); s != nil {
		b.WriteString(s.View())
	}
	b.WriteString("\n\n")
	b.WriteString(a.footer())
	return b.String()
}

func isPRList(s Screen) bool {
	_, ok := s.(*prlist)
	return ok
}

// isPRDetail matches the detail screen of one pull request.
func isPRDetail(repo gh.RepoRef, number int) func(Screen) bool {
	return func(s Screen) bool {
		d, ok := s.(*prdetail)
		return ok && d.is(repo, number)
	}
}
