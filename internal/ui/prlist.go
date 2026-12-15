package ui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/stephaneHerraiz/ghrun/internal/config"
	"github.com/stephaneHerraiz/ghrun/internal/gh"
	"github.com/stephaneHerraiz/ghrun/internal/prs"
)

var groupStyle = lipgloss.NewStyle().Bold(true)

// reviewConfirmText asks before re-running a review that is up to date.
const reviewConfirmText = "A review for this head exists — v again to re-run"

// prlist is the multi-repo pull requests screen: the favorites' PRs that
// concern the viewer, grouped Mine / To review / Recently merged.
type prlist struct {
	client  GHClient
	cfg     config.Config
	store   prs.ReviewStore
	learned prs.LearnState
	favs    []gh.RepoRef // the repos listed: every favorite, or the selected repo
	scoped  bool         // favs is the selected repo, not the favorites

	viewer    string
	viewerErr bool               // the last viewer load failed: shown until g retries
	byRepo    map[string][]gh.PR // last successful load per favorite ("owner/name")
	loaded    map[string]bool    // a load (successful or not) came back for this repo
	failed    map[string]bool    // the repo's last load failed: named in the list until one succeeds
	rows      []prs.Row          // grouped and sorted, rebuilt on every load

	// Per-row state read from disk when the rows are rebuilt, keyed by prKey.
	review    map[string]prs.ReviewState
	isLearned map[string]bool

	// running marks reviews in progress, keyed by prKey; the App stamps it.
	running map[string]bool
	// confirm is the prKey of the row whose up-to-date review v would
	// re-run: a second v confirms, any other key cancels.
	confirm string
	// learnConfirm is the prKey of the row whose unanswered threads L asked
	// about, with their count: a second L learns anyway.
	learnConfirm    string
	learnUnanswered int

	width int
	listScroll

	now      func() time.Time
	lastLoad time.Time
	rate     gh.RateLimit // the GraphQL budget the last load reported
}

// minAutoRefreshBudget is the GraphQL budget below which the list stops
// refreshing by itself until the budget resets, so the user's own gh calls
// keep working; g still refreshes.
const minAutoRefreshBudget = 300

// newPRList builds the PR list and starts its loads: the viewer's login unless
// viewer already holds it, plus one ListPRs per listed repo, issued together.
// A non-nil scope lists that repo only; nil lists every favorite.
func newPRList(c GHClient, cfg config.Config, store prs.ReviewStore, learned prs.LearnState, viewer string, scope *gh.RepoRef) (*prlist, tea.Cmd) {
	var favs []gh.RepoRef
	if scope != nil {
		favs = []gh.RepoRef{*scope}
	} else {
		for _, s := range cfg.Favorites {
			if r, err := gh.ParseRepoRef(s); err == nil {
				favs = append(favs, r)
			}
		}
	}
	l := &prlist{
		client:     c,
		cfg:        cfg,
		store:      store,
		learned:    learned,
		favs:       favs,
		scoped:     scope != nil,
		viewer:     viewer,
		byRepo:     map[string][]gh.PR{},
		loaded:     map[string]bool{},
		failed:     map[string]bool{},
		review:     map[string]prs.ReviewState{},
		isLearned:  map[string]bool{},
		running:    map[string]bool{},
		listScroll: listScroll{pageSize: cfg.ListPageSize},
		now:        time.Now,
	}
	return l, l.loadCmd()
}

// loadCmd fetches every favorite's PRs, and the viewer while it is unknown.
func (l *prlist) loadCmd() tea.Cmd {
	l.lastLoad = l.now()
	if len(l.favs) == 0 {
		return nil
	}
	cmds := make([]tea.Cmd, 0, len(l.favs)+1)
	if l.viewer == "" {
		cmds = append(cmds, loadViewerCmd(l.client))
	}
	days := l.cfg.PRs.MergedWindowDays
	since := l.now().Add(-time.Duration(days) * 24 * time.Hour)
	for _, r := range l.favs {
		withFiles := l.cfg.PRs.LibDirs[r.String()] != ""
		cmds = append(cmds, loadPRsCmd(l.client, r, since, withFiles))
	}
	return tea.Batch(cmds...)
}

func (l *prlist) interval() time.Duration { return prRefreshInterval(l.cfg) }

// refresh reloads once the PR interval has elapsed since the last load. The
// app's ticker runs at the runs' faster cadence; counting from the last load
// keeps a manual refresh or the initial load from being repeated right away.
func (l *prlist) refresh() (tea.Cmd, time.Duration) {
	iv := l.interval()
	if l.budgetLow() {
		return nil, iv
	}
	if elapsed := l.now().Sub(l.lastLoad); elapsed < iv {
		return nil, iv - elapsed
	}
	return l.loadCmd(), iv
}

// budgetLow reports whether the last known GraphQL budget is too low for
// automatic refreshes and not yet reset.
func (l *prlist) budgetLow() bool {
	return l.rate.Remaining < minAutoRefreshBudget && l.now().Before(l.rate.ResetAt)
}

func (l *prlist) Title() string {
	if l.scoped {
		return "Pull requests · " + l.favs[0].String()
	}
	return "Pull requests"
}

func (l *prlist) Update(msg tea.Msg) (Screen, tea.Cmd) {
	switch m := msg.(type) {
	case viewerLoadedMsg:
		if m.err != nil {
			l.viewerErr = true
			return l, func() tea.Msg { return errMsg{err: fmt.Errorf("reading your GitHub login: %w", m.err)} }
		}
		l.viewer, l.viewerErr = m.login, false
		return l, l.rebuild()
	case prsLoadedMsg:
		key := m.repo.String()
		l.loaded[key] = true
		l.failed[key] = m.err != nil
		if m.err != nil {
			// Keep the repo's previous rows; the others are unaffected.
			return l, func() tea.Msg { return errMsg{err: fmt.Errorf("pull requests of %s: %w", key, m.err)} }
		}
		l.byRepo[key] = m.prs
		if !m.rate.ResetAt.IsZero() {
			l.rate = m.rate
		}
		return l, l.rebuild()
	case actionDoneMsg:
		if m.err != nil {
			return l, func() tea.Msg { return errMsg{err: m.err} }
		}
		return l, nil
	case reviewConfirmMsg:
		if row, ok := l.selected(); ok && prKey(row.PR.Repo, row.PR.Number) == m.key {
			l.confirm = m.key
		}
		return l, nil
	case learnConfirmMsg:
		if row, ok := l.selected(); ok && prKey(row.PR.Repo, row.PR.Number) == m.key {
			l.learnConfirm, l.learnUnanswered = m.key, m.unanswered
		}
		return l, nil
	case tea.WindowSizeMsg:
		l.width = m.Width
		return l, nil
	case tea.MouseMsg:
		l.handleWheel(m, len(l.rows))
		return l, nil
	case tea.KeyMsg:
		return l.handleKey(m)
	}
	return l, nil
}

func (l *prlist) selected() (prs.Row, bool) {
	if l.cursor < len(l.rows) {
		return l.rows[l.cursor], true
	}
	return prs.Row{}, false
}

func (l *prlist) handleKey(m tea.KeyMsg) (Screen, tea.Cmd) {
	confirm, learnConfirm := l.confirm, l.learnConfirm
	l.confirm, l.learnConfirm = "", "" // any key answers the pending question
	switch m.String() {
	case "up", "k":
		l.up()
	case "down", "j":
		l.down(len(l.rows))
	case "pgdown", "right":
		l.pageDown(len(l.rows))
	case "pgup", "left":
		l.pageUp(len(l.rows))
	case "home":
		l.home()
	case "end":
		l.end(len(l.rows))
	case "g":
		l.viewerErr = false
		return l, l.loadCmd()
	case "v":
		if row, ok := l.selected(); ok && l.cfg.Review.IsEnabled() {
			force := confirm == prKey(row.PR.Repo, row.PR.Number)
			return l, func() tea.Msg { return reviewRequestMsg{row: row, force: force} }
		}
	case "c":
		if row, ok := l.selected(); ok && l.cfg.Chat.IsEnabled() {
			return l, func() tea.Msg { return prChatRequestMsg{row: row} }
		}
	case "L":
		if row, ok := l.selected(); ok && l.cfg.Learn.IsEnabled() {
			confirmed := learnConfirm == prKey(row.PR.Repo, row.PR.Number)
			return l, func() tea.Msg { return learnRequestMsg{row: row, confirmed: confirmed} }
		}
	case "enter":
		if row, ok := l.selected(); ok {
			return l, func() tea.Msg { return openPRDetailMsg{row: row} }
		}
	case "o":
		if row, ok := l.selected(); ok {
			return l, openPRWebCmd(l.client, row.PR.Repo, row.PR.Number)
		}
	}
	l.ensureVisible(len(l.rows))
	return l, nil
}

// rebuild reclassifies every loaded PR, groups the rows and re-reads their
// Claude review and learn state. The cursor stays on the same PR when it is
// still listed. Returns an errMsg command if the learn state can't be read.
func (l *prlist) rebuild() tea.Cmd {
	if l.viewer == "" {
		return nil
	}
	var cur string
	if row, ok := l.selected(); ok {
		cur = prKey(row.PR.Repo, row.PR.Number)
	}

	var all []gh.PR
	for _, r := range l.favs {
		all = append(all, l.byRepo[r.String()]...)
	}
	rows := prs.ClassifyAll(all, l.viewer, l.cfg.PRs.Drafts())
	// ClassifyAll puts every needs-me row first; the screen shows groups, so
	// regroup while keeping that order (needs-me, then recency) inside each.
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Group < rows[j].Group })
	l.rows = rows

	l.readReviews()
	learnErr := l.readLearned()

	l.cursor = 0
	for i, row := range rows {
		if prKey(row.PR.Repo, row.PR.Number) == cur {
			l.cursor = i
			break
		}
	}
	l.ensureVisible(len(rows))

	if learnErr != nil {
		return func() tea.Msg { return errMsg{err: fmt.Errorf("reading learned PRs: %w", learnErr)} }
	}
	return nil
}

// readLearned re-reads which rows were learned from, returning the first
// error met.
func (l *prlist) readLearned() error {
	var learnErr error
	l.isLearned = map[string]bool{}
	for _, row := range l.rows {
		_, ok, err := l.learned.Get(row.PR.Repo, row.PR.Number)
		if err != nil && learnErr == nil {
			learnErr = err
		}
		l.isLearned[prKey(row.PR.Repo, row.PR.Number)] = ok
	}
	return learnErr
}

// readReviews re-reads every row's Claude review state from the store.
func (l *prlist) readReviews() {
	l.review = make(map[string]prs.ReviewState, len(l.rows))
	for _, row := range l.rows {
		l.review[prKey(row.PR.Repo, row.PR.Number)] = l.store.State(row.PR.Repo, row.PR.Number, row.PR.HeadSHA)
	}
}

// prLayout holds the column widths of the PR table; a zero width drops the
// column (learn only exists when some row uses it: when a merged row can be
// learned from, or some row was; lib when a listed repo has a library
// directory in prs.libDirs).
type prLayout struct{ ref, title, author, lib, learn int }

const (
	prFlagW     = 1
	prCIW       = 1
	prDecisionW = 8  // "approved" / "changes" / "pending"
	prThreadsW  = 4  // "💬12"
	prClaudeW   = 6  // "—" / "stale" / "✓" / "failed" / "…"
	prLearnW    = 11 // "not learned"
	prAgeW      = 4  // "12d"
	prAuthorW   = 14
	prLibW      = 3 // "lib"
	prRefMin    = 12
	prTitleMin  = 16
)

// prLayoutFor sizes the table to width w. The ref column fits the widest
// "repo#n" up to a third of the flexible space; the title takes the rest. A
// width of 0 (not yet known) falls back to comfortable fixed widths.
func prLayoutFor(w int, scrollbar bool, refW int, lib, learn bool) prLayout {
	L := prLayout{author: prAuthorW}
	if lib {
		L.lib = prLibW
	}
	if learn {
		L.learn = prLearnW
	}
	if w <= 0 {
		L.ref, L.title = max(prRefMin, min(refW, 30)), 50
		return L
	}
	fixed := 2 + prFlagW + prCIW + prDecisionW + prThreadsW + prClaudeW + prAgeW + 8 // cursor, cells, gaps
	fixed += L.author + 1
	if lib {
		fixed += L.lib + 1
	}
	if learn {
		fixed += L.learn + 1
	}
	if scrollbar {
		fixed += 3
	}
	flex := max(prRefMin+prTitleMin, w-fixed)
	L.ref = max(prRefMin, min(refW, flex/3))
	L.title = flex - L.ref
	return L
}

// prRef renders the row identifier "name#number".
func prRef(pr gh.PR) string { return fmt.Sprintf("%s#%d", pr.Repo.Name, pr.Number) }

func (l *prlist) View() string {
	if len(l.favs) == 0 {
		return "No favorites: add repos with f on the home screen."
	}
	notices := l.notices()
	if len(l.rows) == 0 {
		if l.viewerErr {
			return notices + errStyle.Render("could not read your GitHub login — g to retry")
		}
		if l.viewer == "" || len(l.loaded) < len(l.favs) {
			return notices + "Loading pull requests…"
		}
		if l.anyFailed() {
			return strings.TrimRight(notices, "\n") // never an all-clear over a repo not read
		}
		if l.scoped {
			return notices + "No open or recently merged pull requests in " + l.favs[0].String() + ".\n\n[g] refresh"
		}
		return notices + "No open or recently merged pull requests in your favorites.\n\n[g] refresh"
	}

	refW, learn := 0, false
	for _, r := range l.rows {
		refW = max(refW, ansi.StringWidth(prRef(r.PR)))
		learn = learn || r.Group == prs.GroupMerged || l.isLearned[prKey(r.PR.Repo, r.PR.Number)]
	}
	total := len(l.rows)
	offset, win := l.windowBounds(total)
	bar := scrollbarGlyphs(total, win, offset)
	L := prLayoutFor(l.width, bar != nil, refW, l.hasLibDir(), learn)

	var lines, barRaw []string
	for c, row := range l.rows[offset : offset+win] {
		if c == 0 || row.Group != l.rows[offset+c-1].Group {
			lines = append(lines, groupStyle.Render(groupTitle(row.Group)))
			if bar != nil {
				barRaw = append(barRaw, scrollTrack)
			}
		}
		lines = append(lines, l.rowLine(row, offset+c == l.cursor, L))
		if bar != nil {
			barRaw = append(barRaw, bar[c])
		}
	}

	var b strings.Builder
	b.WriteString(notices)
	b.WriteString(joinScrollbar(lines, barRaw))
	b.WriteByte('\n')
	if total > win {
		fmt.Fprintln(&b, footerStyle.Render(fmt.Sprintf("PRs %d–%d / %d", offset+1, offset+win, total)))
	}
	if row, ok := l.selected(); ok && len(row.Reasons) > 0 {
		fmt.Fprintln(&b, "\nneeds you: "+strings.Join(row.Reasons, " · "))
	}
	if l.confirm != "" {
		b.WriteString("\n" + runStyle.Render(reviewConfirmText) + "\n")
	}
	if l.learnConfirm != "" {
		b.WriteString("\n" + runStyle.Render(learnConfirmText(l.learnUnanswered)) + "\n")
	}
	actions := ""
	if l.cfg.Review.IsEnabled() {
		actions += "  ·  v review with Claude"
	}
	if l.cfg.Chat.IsEnabled() {
		actions += "  ·  c chat"
	}
	if l.cfg.Learn.IsEnabled() {
		actions += "  ·  L learn"
	}
	b.WriteString("\n[Enter] detail" + actions + "  ·  o web  ·  g refresh  ·  ←/→ page")
	return b.String()
}

// hasLibDir reports whether a listed repo has a library directory configured.
func (l *prlist) hasLibDir() bool {
	for _, r := range l.favs {
		if l.cfg.PRs.LibDirs[r.String()] != "" {
			return true
		}
	}
	return false
}

func (l *prlist) anyFailed() bool {
	for _, f := range l.failed {
		if f {
			return true
		}
	}
	return false
}

// notices renders the lines shown above the list, each ending with a newline:
// the repos whose PRs could not be loaded, and a paused auto-refresh.
func (l *prlist) notices() string {
	var b strings.Builder
	for _, r := range l.favs {
		if l.failed[r.String()] {
			b.WriteString(errStyle.Render("could not load "+r.String()+" — g to retry") + "\n")
		}
	}
	if l.budgetLow() {
		reset := l.rate.ResetAt.In(time.Local).Format("15:04")
		b.WriteString(runStyle.Render("GitHub API budget low — auto-refresh paused until "+reset) + "\n")
	}
	return b.String()
}

func groupTitle(g prs.Group) string {
	switch g {
	case prs.GroupMine:
		return "Mine"
	case prs.GroupToReview:
		return "To review"
	case prs.GroupOthers:
		return "Others"
	case prs.GroupMerged:
		return "Recently merged"
	}
	return ""
}

// rowLine renders one PR row; draft PRs have their text cells dimmed.
func (l *prlist) rowLine(row prs.Row, selected bool, L prLayout) string {
	pr := row.PR
	k := prKey(pr.Repo, pr.Number)
	text := func(s string, w int) string {
		s = padCell(s, w)
		if pr.Draft {
			return footerStyle.Render(s)
		}
		return s
	}

	cursor := "  "
	if selected {
		cursor = "▸ "
	}
	flag := " "
	if row.NeedsMe {
		flag = failStyle.Render("●")
	}
	threads := ""
	if row.Unanswered > 0 {
		threads = fmt.Sprintf("💬%d", row.Unanswered)
	}
	date := pr.UpdatedAt
	if row.Group == prs.GroupMerged {
		date = pr.MergedAt
	}
	ago := ""
	if !date.IsZero() {
		ago = age(l.now().Sub(date))
	}

	cells := []string{
		padCell(flag, prFlagW),
		text(prRef(pr), L.ref),
		text(cleanLine(pr.Title), L.title),
	}
	cells = append(cells, text(cleanLine(pr.Author), L.author))
	if L.lib > 0 {
		lib := ""
		if prs.TouchesDir(pr.Files, l.cfg.PRs.LibDirs[pr.Repo.String()]) {
			lib = "lib"
		}
		cells = append(cells, text(lib, L.lib))
	}
	cells = append(cells,
		padCell(ciIcon(pr.CIState), prCIW),
		padCell(decisionShort(pr.ReviewDecision), prDecisionW),
		padCell(threads, prThreadsW),
		padCell(l.claudeState(k), prClaudeW),
	)
	if L.learn > 0 {
		learn := ""
		switch {
		case l.isLearned[k]:
			learn = "learned"
		case row.Group == prs.GroupMerged:
			learn = "not learned"
		}
		cells = append(cells, padCell(learn, L.learn))
	}
	cells = append(cells, text(ago, prAgeW))
	return cursor + strings.Join(cells, " ")
}

// claudeState renders the Claude review column for a PR.
func (l *prlist) claudeState(k string) string {
	if l.running[k] {
		return runStyle.Render("…")
	}
	switch l.review[k] {
	case prs.ReviewCurrent:
		return okStyle.Render("✓")
	case prs.ReviewStale:
		return "stale"
	case prs.ReviewFailed:
		return failStyle.Render("failed")
	}
	return footerStyle.Render("—")
}

// ciIcon renders a PR's CI rollup state.
func ciIcon(state string) string {
	switch state {
	case "SUCCESS":
		return okStyle.Render("✓")
	case "FAILURE", "ERROR":
		return failStyle.Render("✗")
	case "PENDING", "EXPECTED":
		return runStyle.Render("●")
	}
	return footerStyle.Render("·")
}

// decisionShort renders a PR's review decision in one word.
func decisionShort(d string) string {
	switch d {
	case "APPROVED":
		return "approved"
	case "CHANGES_REQUESTED":
		return "changes"
	case "REVIEW_REQUIRED":
		return "pending"
	}
	return ""
}

// age renders a duration compactly: minutes, hours, then days.
func age(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm", max(0, int(d.Minutes())))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}
