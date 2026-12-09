package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/stephaneHerraiz/ghrun/internal/config"
	"github.com/stephaneHerraiz/ghrun/internal/gh"
	"github.com/stephaneHerraiz/ghrun/internal/prclaude"
	"github.com/stephaneHerraiz/ghrun/internal/prs"
)

// prChecksPage is how many checks are listed at once above the activity.
const prChecksPage = 8

// prdetail is the detail of one pull request: its checks (an Actions check
// opens the run detail), then the human activity — review threads, review
// summaries, conversation — in one scrollable viewport.
type prdetail struct {
	client GHClient
	cfg    config.Config
	row    prs.Row // refreshed by every load, so its head SHA stays current
	store  prs.ReviewStore

	checks       []gh.PRCheck
	checksLoaded bool
	checksErr    string
	checkList    listScroll

	// feedback is the last activity loaded; the v/c/L actions reuse it.
	feedback    gh.PRFeedback
	feedbackOK  bool // a load succeeded at least once
	feedbackErr string

	reviewState prs.ReviewState
	reviewPath  string // latest stored Claude review, "" when none

	// Stamped by the App.
	viewer        string             // classifies the refreshed row
	reviewEnabled bool               // v is offered
	running       bool               // a review of this PR is in progress
	workspace     prclaude.Workspace // where the review runs
	learned       prs.LearnState     // where learned PRs are recorded

	learnEntry   prs.LearnEntry // the PR's learn record, read by readLearned
	learnEntryOK bool           // the PR was learned from

	confirm bool // v asked to confirm re-running an up-to-date review: a second v confirms
	// learnUnanswered > 0: L asked about that many unanswered threads; a
	// second L learns anyway.
	learnUnanswered int

	vp            viewport.Model
	ready         bool
	width, height int

	interval time.Duration // stamped by the App from prs.refreshIntervalSeconds
	now      func() time.Time
	lastLoad time.Time
}

func newPRDetail(c GHClient, cfg config.Config, row prs.Row, store prs.ReviewStore) (*prdetail, tea.Cmd) {
	d := &prdetail{
		client:    c,
		cfg:       cfg,
		row:       row,
		store:     store,
		checkList: listScroll{pageSize: prChecksPage},
		interval:  prRefreshInterval(cfg),
		now:       time.Now,
	}
	d.readReview()
	return d, d.loadCmd()
}

// prRefreshInterval is the PR screens' refresh cadence, floored at the default.
func prRefreshInterval(cfg config.Config) time.Duration {
	s := cfg.PRs.RefreshIntervalSeconds
	if s < 1 {
		s = 60
	}
	return time.Duration(s) * time.Second
}

func (d *prdetail) pr() gh.PR { return d.row.PR }

func (d *prdetail) Title() string { return fmt.Sprintf("PR #%d", d.pr().Number) }

func (d *prdetail) loadCmd() tea.Cmd {
	d.lastLoad = d.now()
	d.readReview()
	pr := d.pr()
	since := d.now().Add(-time.Duration(d.cfg.PRs.MergedWindowDays) * 24 * time.Hour)
	return tea.Batch(loadPRRowCmd(d.client, pr.Repo, pr.Number, since),
		loadPRChecksCmd(d.client, pr.Repo, pr.Number),
		loadPRFeedbackCmd(d.client, pr.Repo, pr.Number))
}

// readReview refreshes the Claude review state from the store.
func (d *prdetail) readReview() {
	pr := d.pr()
	d.reviewState = d.store.State(pr.Repo, pr.Number, pr.HeadSHA)
	d.reviewPath = ""
	if path, _, ok := d.store.Latest(pr.Repo, pr.Number); ok {
		d.reviewPath = path
	}
}

// readLearned refreshes the PR's learn record. An unreadable state counts as
// not learned; the PR list reports the error.
func (d *prdetail) readLearned() {
	d.learnEntry, d.learnEntryOK = prs.LearnEntry{}, false
	if d.learned.Path == "" {
		return
	}
	if e, ok, err := d.learned.Get(d.pr().Repo, d.pr().Number); err == nil && ok {
		d.learnEntry, d.learnEntryOK = e, true
	}
}

// learnText says whether the PR was learned from and, once its feedback is
// loaded, whether remarks came after the last learn.
func (d *prdetail) learnText() string {
	if !d.learnEntryOK {
		return "not learned"
	}
	if d.feedbackOK && len(prclaude.Gather(d.feedback, d.viewer, d.learnEntry.Cutoff, d.cfg.Learn.IgnoreAuthors)) > 0 {
		return runStyle.Render("new remarks since last learn")
	}
	return "learned"
}

// refresh reloads once the PR interval has elapsed since the last load, like
// the PR list.
func (d *prdetail) refresh() (tea.Cmd, time.Duration) {
	if elapsed := d.now().Sub(d.lastLoad); elapsed < d.interval {
		return nil, d.interval - elapsed
	}
	return d.loadCmd(), d.interval
}

// is reports whether a loaded message is about this PR.
func (d *prdetail) is(repo gh.RepoRef, number int) bool {
	return repo == d.pr().Repo && number == d.pr().Number
}

func (d *prdetail) Update(msg tea.Msg) (Screen, tea.Cmd) {
	switch m := msg.(type) {
	case prRowLoadedMsg:
		if !d.is(m.repo, m.number) || m.err != nil || !m.found {
			return d, nil // keep the row we have
		}
		row := prs.Classify(m.pr, d.viewer)
		if row.Group == prs.GroupNone {
			row.Group = d.row.Group
		}
		d.row = row
		d.readReview() // against the new head
		d.layout()
		return d, nil
	case prChecksLoadedMsg:
		if !d.is(m.repo, m.number) {
			return d, nil
		}
		d.checksErr = ""
		if m.err != nil {
			d.checksErr = m.err.Error() // keep showing what loaded before
			d.layout()
			return d, nil
		}
		d.checksLoaded = true
		d.checks = m.checks
		d.checkList.clampCursor(len(d.checks))
		d.layout()
		return d, nil
	case prFeedbackLoadedMsg:
		if !d.is(m.repo, m.number) {
			return d, nil
		}
		d.feedbackErr = ""
		if m.err != nil {
			d.feedbackErr = m.err.Error() // keep showing what loaded before
		} else {
			d.feedback, d.feedbackOK = m.feedback, true
		}
		d.layout()
		return d, nil
	case actionDoneMsg:
		if m.err != nil {
			return d, func() tea.Msg { return errMsg{err: m.err} }
		}
		return d, nil
	case reviewConfirmMsg:
		if m.key == prKey(d.pr().Repo, d.pr().Number) {
			d.confirm = true
			d.layout() // the question takes a line from the viewport
		}
		return d, nil
	case learnConfirmMsg:
		if m.key == prKey(d.pr().Repo, d.pr().Number) {
			d.learnUnanswered = m.unanswered
			d.layout() // the question takes a line from the viewport
		}
		return d, nil
	case tea.WindowSizeMsg:
		d.width, d.height = m.Width, m.Height
		if !d.ready {
			d.vp = viewport.New(m.Width, 3)
			d.ready = true
		}
		d.layout()
		return d, nil
	case tea.MouseMsg:
		var cmd tea.Cmd
		d.vp, cmd = d.vp.Update(msg)
		return d, cmd
	case tea.KeyMsg:
		return d.handleKey(m)
	}
	return d, nil
}

func (d *prdetail) selectedCheck() (gh.PRCheck, bool) {
	if d.checkList.cursor < len(d.checks) {
		return d.checks[d.checkList.cursor], true
	}
	return gh.PRCheck{}, false
}

func (d *prdetail) handleKey(m tea.KeyMsg) (Screen, tea.Cmd) {
	pr := d.pr()
	confirm, learnConfirm := d.confirm, d.learnUnanswered > 0
	if confirm || learnConfirm {
		d.confirm, d.learnUnanswered = false, 0 // any key answers the pending question
		d.layout()
	}
	switch m.String() {
	case "up", "k":
		d.checkList.up()
		d.checkList.ensureVisible(len(d.checks))
	case "down", "j":
		d.checkList.down(len(d.checks))
		d.checkList.ensureVisible(len(d.checks))
	case "enter":
		if ck, ok := d.selectedCheck(); ok && ck.RunID > 0 {
			rd, cmd := newRunDetail(d.client, pr.Repo, ck.RunID)
			// Sequenced: the load must not come back before the screen is pushed.
			return d, tea.Sequence(func() tea.Msg { return pushMsg{screen: rd} }, cmd)
		}
	case "w":
		if d.reviewPath != "" {
			rv, cmd := newReviewView(d.reviewPath)
			return d, tea.Sequence(func() tea.Msg { return pushMsg{screen: rv} }, cmd)
		}
	case "v":
		if d.reviewEnabled {
			row := d.row
			return d, func() tea.Msg { return reviewRequestMsg{row: row, force: confirm} }
		}
	case "c":
		if d.cfg.Chat.IsEnabled() {
			row := d.row
			return d, func() tea.Msg { return prChatRequestMsg{row: row} }
		}
	case "L":
		if d.cfg.Learn.IsEnabled() {
			row := d.row
			return d, func() tea.Msg { return learnRequestMsg{row: row, confirmed: learnConfirm} }
		}
	case "o":
		return d, openPRWebCmd(d.client, pr.Repo, pr.Number)
	case "g":
		return d, d.loadCmd()
	case "pgup", "pgdown", "ctrl+u", "ctrl+d":
		var cmd tea.Cmd
		d.vp, cmd = d.vp.Update(m)
		return d, cmd
	}
	return d, nil
}

// layout sizes the activity viewport to what the header and checks leave of
// the terminal, and refills it.
func (d *prdetail) layout() {
	if !d.ready {
		return
	}
	used := lipgloss.Height(d.topView()) + 2 + lipgloss.Height(d.hints()) // blank, blank, hints
	d.vp.Width = d.width
	d.vp.Height = max(3, d.height-6-used) // 6: the App's breadcrumb and footer
	d.vp.SetContent(d.activityView())
}

func (d *prdetail) View() string {
	var b strings.Builder
	b.WriteString(d.topView())
	b.WriteString("\n\n")
	if d.ready {
		b.WriteString(d.vp.View())
	} else {
		b.WriteString(d.activityView())
	}
	b.WriteString("\n\n" + d.hints())
	return b.String()
}

// topView renders the header and the checks list.
func (d *prdetail) topView() string {
	pr := d.pr()
	var b strings.Builder
	b.WriteString(groupStyle.Render(fmt.Sprintf("%s — %s", prRef(pr), cleanLine(pr.Title))))
	b.WriteByte('\n')
	info := []string{"by " + cleanLine(pr.Author)}
	switch {
	case pr.State == "MERGED":
		info = append(info, "merged")
	case pr.Draft:
		info = append(info, "draft")
	}
	info = append(info, "CI "+ciIcon(pr.CIState))
	if dec := decisionShort(pr.ReviewDecision); dec != "" {
		info = append(info, dec)
	}
	review := claudeReviewText(d.reviewState)
	if d.running {
		review = runStyle.Render("…")
	}
	info = append(info, "Claude review "+review)
	if d.cfg.Learn.IsEnabled() {
		info = append(info, d.learnText())
	}
	b.WriteString(strings.Join(info, " · "))
	b.WriteString("\n" + footerStyle.Render("Claude workspace: "+workspaceText(d.workspace)))
	if len(d.row.Reasons) > 0 {
		b.WriteString("\nneeds you: " + strings.Join(d.row.Reasons, " · "))
	}

	b.WriteString("\n\n" + groupStyle.Render("Checks") + "\n")
	if d.checksErr != "" {
		b.WriteString(errStyle.Render(fitLine("⚠ could not load checks: "+d.checksErr, d.width)) + "\n")
	}
	switch {
	case !d.checksLoaded && d.checksErr != "":
		// the error says it all
	case !d.checksLoaded:
		b.WriteString("Loading checks…")
	case len(d.checks) == 0:
		b.WriteString(footerStyle.Render("none"))
	default:
		lines := make([]string, len(d.checks))
		for i, ck := range d.checks {
			lines[i] = d.checkLine(ck, i == d.checkList.cursor)
		}
		b.WriteString(d.checkList.render(lines))
	}
	return strings.TrimRight(b.String(), "\n")
}

func (d *prdetail) checkLine(ck gh.PRCheck, selected bool) string {
	cursor := "  "
	if selected {
		cursor = "▸ "
	}
	s := cursor + checkIcon(ck.State) + " " + cleanLine(ck.Name)
	if wf := cleanLine(ck.Workflow); wf != "" && wf != ck.Name {
		s += footerStyle.Render(" · " + wf)
	}
	if ck.RunID == 0 {
		s += footerStyle.Render(" · external")
	}
	if d.width > 0 {
		s = ansi.Truncate(s, d.width-3, "…") // room for the scrollbar
	}
	return s
}

// activityView renders the review threads, review summaries and conversation.
func (d *prdetail) activityView() string {
	var b strings.Builder
	if d.feedbackErr != "" {
		b.WriteString(errStyle.Render(fitLine("⚠ could not load the review activity: "+d.feedbackErr, d.width)) + "\n")
	}
	if !d.feedbackOK {
		if b.Len() == 0 {
			return "Loading review activity…"
		}
		return strings.TrimRight(b.String(), "\n")
	}
	fb := d.feedback
	author := fb.Author
	if author == "" {
		author = d.pr().Author
	}
	section := func(title string, n int) {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(groupStyle.Render(title) + "\n")
		if n == 0 {
			b.WriteString(footerStyle.Render("none") + "\n")
		}
	}

	section("Review threads", len(fb.Threads))
	for _, t := range fb.Threads {
		where := cleanLine(t.Path)
		if t.Line > 0 {
			where = fmt.Sprintf("%s:%d", where, t.Line)
		}
		if t.Outdated {
			where += footerStyle.Render(" (outdated)")
		}
		b.WriteString(threadState(t, author) + "  " + where + "\n")
		for _, c := range t.Comments {
			b.WriteString(d.comment("    ", c) + "\n")
		}
	}

	section("Reviews", len(fb.Reviews))
	for _, r := range fb.Reviews {
		b.WriteString(d.comment(padCell(reviewStateText(r.State), 18), r.Comment) + "\n")
	}

	section("Conversation", len(fb.Conversation))
	for _, c := range fb.Conversation {
		b.WriteString(d.comment("", c) + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// comment renders "author: body" after prefix, wrapped to the screen width
// with continuation lines indented under the body.
func (d *prdetail) comment(prefix string, c gh.Comment) string {
	head := prefix + cleanLine(c.Author)
	body := strings.TrimSpace(cleanText(c.Body))
	if body == "" {
		return head
	}
	indent := strings.Repeat(" ", ansi.StringWidth(prefix)+2)
	lines := strings.Split(body, "\n")
	lines[0] = head + ": " + lines[0]
	for i := 1; i < len(lines); i++ {
		lines[i] = indent + lines[i]
	}
	if w := d.width - len(indent) - 1; w > 10 {
		for i, ln := range lines {
			lines[i] = strings.ReplaceAll(ansi.Wrap(ln, w, ""), "\n", "\n"+indent)
		}
	}
	return strings.Join(lines, "\n")
}

// threadState renders a review thread's state: resolved, unanswered (the
// last word is a human other than the PR author) or merely unresolved.
func threadState(t gh.Thread, prAuthor string) string {
	if t.Resolved {
		return okStyle.Render("✓ resolved")
	}
	if n := len(t.Comments); n > 0 {
		last := t.Comments[n-1]
		if last.Author != prAuthor && !last.IsBot {
			return failStyle.Render("● unanswered")
		}
	}
	return "unresolved"
}

func reviewStateText(s string) string {
	switch s {
	case "APPROVED":
		return "approved"
	case "CHANGES_REQUESTED":
		return "changes requested"
	case "COMMENTED":
		return "commented"
	case "DISMISSED":
		return "dismissed"
	case "PENDING":
		return "pending"
	}
	return strings.ToLower(cleanLine(s))
}

// workspaceText says where a review of this PR runs.
func workspaceText(ws prclaude.Workspace) string {
	switch ws.Kind {
	case prclaude.WorkspaceConfigured, prclaude.WorkspaceClone:
		return string(ws.Kind) + " " + ws.Dir
	}
	return "none — no project skills"
}

func claudeReviewText(s prs.ReviewState) string {
	switch s {
	case prs.ReviewCurrent:
		return okStyle.Render("✓ up to date")
	case prs.ReviewStale:
		return "stale (older head)"
	case prs.ReviewFailed:
		return failStyle.Render("failed")
	}
	return footerStyle.Render("—")
}

// checkIcon renders a check's state as reported by gh pr checks.
func checkIcon(state string) string {
	switch state {
	case "SUCCESS":
		return okStyle.Render("✓")
	case "FAILURE", "ERROR", "TIMED_OUT", "STARTUP_FAILURE", "ACTION_REQUIRED":
		return failStyle.Render("✗")
	case "PENDING", "IN_PROGRESS", "QUEUED", "WAITING", "REQUESTED", "EXPECTED":
		return runStyle.Render("●")
	case "SKIPPED", "NEUTRAL", "CANCELLED", "STALE":
		return footerStyle.Render("⊘")
	}
	return footerStyle.Render("·")
}

func (d *prdetail) hints() string {
	h := []string{}
	if len(d.checks) > 1 {
		h = append(h, "↑/↓ checks")
	}
	if ck, ok := d.selectedCheck(); ok && ck.RunID > 0 {
		h = append(h, "[Enter] run")
	}
	h = append(h, "pgup/pgdn scroll")
	if d.reviewEnabled {
		h = append(h, "v review with Claude")
	}
	if d.reviewPath != "" {
		h = append(h, "w Claude review")
	}
	if d.cfg.Chat.IsEnabled() {
		h = append(h, "c chat")
	}
	if d.cfg.Learn.IsEnabled() {
		h = append(h, "L learn")
	}
	h = append(h, "o web", "g refresh")
	hints := strings.Join(h, "  ·  ")
	if d.confirm {
		hints = runStyle.Render(reviewConfirmText) + "\n" + hints
	}
	if d.learnUnanswered > 0 {
		hints = runStyle.Render(learnConfirmText(d.learnUnanswered)) + "\n" + hints
	}
	return hints
}
