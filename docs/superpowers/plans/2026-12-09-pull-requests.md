# Pull Requests (track, review, learn) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add a Pull requests area to ghrun: a multi-repo PR list (mine / to review / recently merged), a PR
detail, a read-only Claude review on demand, a chat about a PR, and a "learn" hand-over that turns human review
remarks into skill rules.

**Architecture:** Three new packages with no Bubbletea dependency — `internal/prs` (PR domain: classification,
review store, learn state), `internal/prclaude` (everything about invoking `claude` for a PR: workspace
resolution, review command, chat/learn context and prompts) — plus `internal/gh` additions (GraphQL + REST via
the existing `Runner`) and three `internal/ui` screens wired into `App`, following the run-chat pattern
(`tea.ExecProcess`, ticker parked while suspended).

**Tech Stack:** Go 1.25, Bubbletea / bubbles viewport / lipgloss, `gh` CLI via `go-gh` (`gh api graphql`),
`claude` CLI.

**Spec:** `docs/superpowers/specs/2026-12-09-pull-requests-design.md` — read it first; this plan does not repeat
its rationale.

## Global Constraints

- Every GitHub access goes through `gh.Runner` (unit-tested with `fakeRunner` fixtures); never `net/http`.
- ghrun never writes to GitHub for PRs: no comment, review, merge, thread resolution. The only `gh` calls added
  are reads, plus `gh pr view --web`.
- The headless review is read-only **by capability** (tool flags), never by prompt wording alone.
- Neither the workspace nor the clone is modified by ghrun or by the headless review (no checkout, no fetch).
- `claude` absent from `PATH` degrades: tracking works; `v`/`c`/`L` show a footer error.
- Config defaults (verbatim from the spec): `prs.refreshIntervalSeconds: 60`, `prs.includeDrafts: true`,
  `prs.mergedWindowDays: 30`, `prs.workspaces: {}`, `review.claudeCmd: claude`,
  `review.prompt: "/code-review {url}"`, `review.storePath: ~/.cache/ghrun/reviews`, `learn.claudeCmd: claude`,
  `learn.ignoreAuthors: []`. All three sections have `enabled` (nil = enabled), like `explain`/`chat`.
- Prompt placeholders: `{url}`, `{repo}`, `{number}`, `{headSHA}`.
- Global key `P` opens the PR list. Existing keys keep their meaning.
- Conventional Commits, English, one logical change per commit; `go test ./...` and `go vet ./...` green before
  each commit. Commit trailer: `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

1. **A favorite repo the user cannot read (404/403) or a transient `gh` error** — the other repos' PRs still show;
   the error goes to the footer. → Task 9 test `TestPRListKeepsOtherReposOnRepoError`.
2. **No workspace configured and no clone found** — review and chat still run from a temp dir and the detail
   says "no project skills"; `L` refuses with a footer naming `prs.workspaces`. → Task 6 tests
   `TestResolveWorkspaceNone`, Task 12 test `TestLearnUnavailableWithoutWorkspace`.
3. **Nothing to learn** — no human remark, only bots/ignored authors, or nothing newer than the cutoff: no
   hand-over, footer says so. → Task 7 `TestGatherEmptyWhenOnlyBots`, Task 12 `TestLearnNothingNewDoesNotLaunch`.
4. **The head moves while a review runs** — the result is stored under the SHA that was reviewed, so the row shows
   `stale`, not `✓`. → Task 11 `TestReviewDoneStoresUnderReviewedSHA`.
5. **The review exits non-zero** (claude error, permission denied, network) — no "up to date" marker; the row shows
   `failed`, and the stored output contains stderr. → Task 6 `TestRunReviewFailureRecordsStatus`.

---

## File Structure

| File | Responsibility |
|---|---|
| `internal/config/config.go` (modify) | `PRsConfig`, `ReviewConfig`, `LearnConfig`, defaults, `ResolveReviewStorePath`, `ResolvePRStateDir` |
| `internal/gh/types_prs.go` | PR domain types returned by the client |
| `internal/gh/client_prs.go` | `ViewerLogin`, `ListPRs` (one GraphQL call per repo) |
| `internal/gh/client_prdetail.go` | `PRChecks`, `PRFeedback`, `PRDiff`, `CommitDiff`, `OpenPRWeb` |
| `internal/prs/classify.go` | groups, needs-me rules, unanswered-thread count |
| `internal/prs/reviewstore.go` | review files + metadata sidecar, review state per PR |
| `internal/prs/learnstate.go` | learned-PR state file (cutoff per PR) |
| `internal/prclaude/workspace.go` | `ResolveWorkspace` |
| `internal/prclaude/review.go` | prompt expansion, read-only review command, run + store |
| `internal/prclaude/remarks.go` | gather human remarks, pair them with following commits |
| `internal/prclaude/session.go` | chat/learn context files, prompts, interactive commands |
| `internal/ui/prlist.go`, `prdetail.go`, `reviewview.go`, `messages_prs.go` | screens + async commands |
| `internal/ui/app.go`, `client.go`, `keys.go` (modify) | `P` key, client interface, review tracking, hand-overs |
| `cmd/ghrun/main.go` (modify) | wire dirs and the review runner context |
| `README.md` (modify) | screens, keys, config, gh calls, out of scope |

---

### Task 1: Config sections

**Files:**
- Modify: `internal/config/config.go`
- Test: `internal/config/config_test.go`

**Interfaces:**
- Produces:
  - `type PRsConfig struct { Enabled *bool; RefreshIntervalSeconds int; IncludeDrafts *bool; MergedWindowDays int; Workspaces map[string]string }` with yaml keys `enabled, refreshIntervalSeconds, includeDrafts, mergedWindowDays, workspaces`; methods `IsEnabled() bool`, `Drafts() bool` (nil = true).
  - `type ReviewConfig struct { Enabled *bool; ClaudeCmd, Prompt, StorePath string }`, `IsEnabled()`.
  - `type LearnConfig struct { Enabled *bool; ClaudeCmd string; IgnoreAuthors []string }`, `IsEnabled()`.
  - `Config` gains `PRs PRsConfig \`yaml:"prs"\``, `Review ReviewConfig \`yaml:"review"\``, `Learn LearnConfig \`yaml:"learn"\``.
  - `ResolveReviewStorePath() (string, error)` → `<XDG_CACHE_HOME|~/.cache>/ghrun/reviews`.
  - `ResolvePRStateDir() (string, error)` → `<XDG_CACHE_HOME|~/.cache>/ghrun/prs` (learn state + context dirs).

- [ ] **Step 1: Write failing tests**
  - `TestDefaultPRSections`: `Default()` has `PRs.RefreshIntervalSeconds==60`, `PRs.MergedWindowDays==30`, `PRs.Drafts()==true`, `Review.ClaudeCmd=="claude"`, `Review.Prompt=="/code-review {url}"`, `Learn.ClaudeCmd=="claude"`, and all three `IsEnabled()`.
  - `TestLoadOldConfigGetsPRDefaults`: a YAML with only `defaultOrg: x` loads with the values above.
  - `TestLoadPRWorkspaces`: YAML `prs: {workspaces: {"o/r": "~/ws"}, includeDrafts: false, mergedWindowDays: 7}` → `Workspaces["o/r"]=="~/ws"`, `Drafts()==false`, `MergedWindowDays==7`.
  - `TestResolveReviewStorePathHonorsXDG`: with `XDG_CACHE_HOME=/x` → `/x/ghrun/reviews`.
- [ ] **Step 2:** `go test ./internal/config/ -run 'PR|Review'` → FAIL (undefined fields).
- [ ] **Step 3:** Implement; zero values filled in `applyDefaults` like the existing sections.
- [ ] **Step 4:** `go test ./internal/config/` → PASS.
- [ ] **Step 5:** Commit `feat(config): add prs, review and learn sections`.

---

### Task 2: List PRs from GitHub

**Files:**
- Create: `internal/gh/types_prs.go`, `internal/gh/client_prs.go`
- Test: `internal/gh/client_prs_test.go`

**Interfaces:**
- Produces:
  ```go
  type PRReview struct { Author string; State string; SubmittedAt time.Time; CommitOID string } // APPROVED | CHANGES_REQUESTED | COMMENTED | DISMISSED
  type PRThreadSummary struct { Resolved bool; LastAuthor string; LastAuthorIsBot bool }
  type PR struct {
      Repo RepoRef; Number int; Title, URL, Author string; Draft bool
      State string            // OPEN | MERGED
      HeadSHA string; HeadCommittedAt time.Time
      MergedAt, UpdatedAt time.Time
      ReviewDecision string   // APPROVED | CHANGES_REQUESTED | REVIEW_REQUIRED | ""
      CIState string          // SUCCESS | FAILURE | ERROR | PENDING | EXPECTED | "" (no checks)
      RequestedReviewers []string // user logins only
      Reviews []PRReview      // last 30
      Threads []PRThreadSummary
  }
  func (c *Client) ViewerLogin() (string, error)                 // gh api user -q .login
  func (c *Client) ListPRs(repo RepoRef, mergedSince time.Time) ([]PR, error)
  ```
- `ListPRs` = **one** `gh api graphql -f query=… -F owner=… -F name=…` call returning `repository { open: pullRequests(states: OPEN, first: 50, orderBy: {field: UPDATED_AT, direction: DESC}) … merged: pullRequests(states: MERGED, first: 30, orderBy: {field: UPDATED_AT, direction: DESC}) … }`; per PR: `number title url isDraft state author{login} headRefOid mergedAt updatedAt reviewDecision commits(last:1){nodes{commit{committedDate statusCheckRollup{state}}}} reviewRequests(first:20){nodes{requestedReviewer{__typename ... on User{login}}}} reviews(last:30){nodes{author{login} state submittedAt commit{oid}}} reviewThreads(first:100){nodes{isResolved comments(last:1){nodes{author{__typename login}}}}}`. Merged PRs with `MergedAt` before `mergedSince` are dropped client-side.

- [ ] **Step 1: Write failing tests** (fixture JSON in the test, `fakeRunner`)
  - `TestListPRsParsesOpenAndMerged`: one open + two merged (one merged 40 days before `mergedSince`'s reference) → 2 PRs; open one has `CIState=="FAILURE"`, `RequestedReviewers==["me"]`, one thread `{Resolved:false, LastAuthor:"alice"}`; the old merged PR is absent.
  - `TestListPRsSingleGraphQLCall`: `len(fake.calls)==1` and `calls[0][0:2]==["api","graphql"]`, and the argv contains `owner=o` and `name=r`.
  - `TestListPRsBotThreadAuthor`: `__typename: "Bot"` → `LastAuthorIsBot==true`.
  - `TestListPRsNoChecks`: `statusCheckRollup: null` → `CIState==""`.
  - `TestViewerLogin`: response `me\n` → `"me"`.
- [ ] **Step 2:** `go test ./internal/gh/ -run 'PRs|Viewer'` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `go test ./internal/gh/` → PASS.
- [ ] **Step 5:** Commit `feat(gh): list pull requests of a repo in one GraphQL call`.

---

### Task 3: Classify PRs

**Files:**
- Create: `internal/prs/classify.go`
- Test: `internal/prs/classify_test.go`

**Interfaces:**
- Consumes: `gh.PR`, `gh.PRReview`, `gh.PRThreadSummary` (Task 2).
- Produces:
  ```go
  type Group int // GroupNone, GroupMine, GroupToReview, GroupMerged
  type Row struct { PR gh.PR; Group Group; NeedsMe bool; Reasons []string; Unanswered int }
  func Unanswered(pr gh.PR) int
  func Classify(pr gh.PR, viewer string) Row
  func ClassifyAll(prs []gh.PR, viewer string, includeDrafts bool) []Row // drops GroupNone; sorted: NeedsMe first, then Group, then UpdatedAt desc
  ```
- Rules (from the spec, exact):
  - Unanswered = unresolved threads whose `LastAuthor != pr.Author` and `!LastAuthorIsBot`.
  - Open + author == viewer → `GroupMine`; NeedsMe with reasons `"CI failing"` (CIState FAILURE or ERROR), `"N unanswered"` (Unanswered>0), `"changes requested"` (ReviewDecision CHANGES_REQUESTED).
  - Open + not mine + (viewer in RequestedReviewers, or viewer has a review) → `GroupToReview`; NeedsMe with reason `"review requested"` when viewer in RequestedReviewers; or `"new commits since changes requested"` when the viewer's latest review is CHANGES_REQUESTED and `HeadSHA != that review's CommitOID`. A viewer's APPROVED/COMMENTED review with newer commits: listed, not NeedsMe.
  - MERGED + (author == viewer or viewer has a review) → `GroupMerged`, never NeedsMe.
  - Drafts dropped when `includeDrafts` is false.

- [ ] **Step 1: Write failing tests**: `TestClassifyMineCIFailing`, `TestClassifyMineUnansweredIgnoresAuthorAndBots` (threads: last by author → 0; by bot → 0; by alice → 1), `TestClassifyReviewRequested`, `TestClassifyChangesRequestedThenNewCommits` (NeedsMe true), `TestClassifyApprovedThenNewCommitsListedNotFlagged`, `TestClassifyMergedNeverNeedsMe`, `TestClassifyUnrelatedIsNone`, `TestClassifyAllSortsAndDropsDrafts`.
- [ ] **Step 2:** `go test ./internal/prs/` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** PASS.
- [ ] **Step 5:** Commit `feat(prs): classify pull requests into mine, to review and merged`.

---

### Task 4: Review store and learn state

**Files:**
- Create: `internal/prs/reviewstore.go`, `internal/prs/learnstate.go`
- Test: `internal/prs/reviewstore_test.go`, `internal/prs/learnstate_test.go`

**Interfaces:**
- Produces:
  ```go
  type ReviewMeta struct { HeadSHA string; Started, Ended time.Time; ExitCode int; Command []string; Workspace string; WorkspaceKind string }
  type ReviewState int // ReviewNone, ReviewStale, ReviewCurrent, ReviewFailed, ReviewRunning (Running is set by the UI, never stored)
  type ReviewStore struct{ Dir string }
  func (s ReviewStore) Path(repo gh.RepoRef, number int, headSHA string) string // <Dir>/<owner>/<name>/<number>/<headSHA>.md
  func (s ReviewStore) Save(repo gh.RepoRef, number int, meta ReviewMeta, output []byte) error // writes .md and .json sidecar
  func (s ReviewStore) State(repo gh.RepoRef, number int, headSHA string) ReviewState
  func (s ReviewStore) Latest(repo gh.RepoRef, number int) (path string, meta ReviewMeta, ok bool) // most recent Ended
  type LearnEntry struct { Cutoff time.Time; LearnedAt time.Time }
  type LearnState struct{ Path string }                       // JSON file <ResolvePRStateDir>/learned.json
  func (l LearnState) Get(repo gh.RepoRef, number int) (LearnEntry, bool, error)
  func (l LearnState) Put(repo gh.RepoRef, number int, e LearnEntry) error // read-modify-write, atomic rename
  ```
- `State`: a stored review for `headSHA` with ExitCode 0 → Current; with ExitCode≠0 → Failed; none for `headSHA` but some for other SHAs → Stale; nothing → None.

- [ ] **Step 1: Write failing tests**: `TestReviewStoreCurrentAfterSave`, `TestReviewStoreStaleForOtherHead`, `TestReviewStoreFailedOnNonZeroExit`, `TestReviewStoreNoneWhenEmpty`, `TestReviewStoreLatestPicksMostRecent`, `TestLearnStateRoundTrip`, `TestLearnStateMissingFileIsEmpty`, `TestLearnStatePutKeepsOtherEntries`.
- [ ] **Step 2:** FAIL. **Step 3:** Implement. **Step 4:** `go test ./internal/prs/` PASS.
- [ ] **Step 5:** Commit `feat(prs): store Claude reviews per head and learned-PR state`.

---

### Task 5: PR detail data from GitHub

**Files:**
- Create: `internal/gh/client_prdetail.go` (types in `types_prs.go`)
- Test: `internal/gh/client_prdetail_test.go`

**Interfaces:**
- Produces:
  ```go
  type PRCheck struct { Name, State, Workflow, Link string; RunID int64 } // RunID parsed from .../actions/runs/<id>/... ; 0 for non-Actions checks
  type Comment struct { Author string; IsBot bool; Body string; CreatedAt time.Time }
  type Thread struct { Path string; Line int; DiffHunk string; Resolved, Outdated bool; Comments []Comment }
  type ReviewSummary struct { Comment; State string }
  type PRCommit struct { OID, Message string; CommittedAt time.Time }
  type PRFeedback struct { Author string; Reviews []ReviewSummary; Threads []Thread; Conversation []Comment; Commits []PRCommit }
  func (c *Client) PRChecks(repo RepoRef, number int) ([]PRCheck, error)        // gh pr checks N -R repo --json name,state,link,workflow ; exit code 8 (pending) is not an error
  func (c *Client) PRFeedback(repo RepoRef, number int) (PRFeedback, error)     // one GraphQL call: reviews(first:100), reviewThreads(first:100){comments(first:50)}, comments(first:100), commits(first:250); author{__typename login}
  func (c *Client) PRDiff(repo RepoRef, number int) (string, error)             // gh pr diff N -R repo
  func (c *Client) CommitDiff(repo RepoRef, sha string) (string, error)         // gh api repos/o/r/commits/<sha> -H "Accept: application/vnd.github.diff"
  func (c *Client) OpenPRWeb(repo RepoRef, number int) error                    // gh pr view N -R repo --web
  ```

- [ ] **Step 1: Write failing tests**: `TestPRChecksParsesRunID` (link `https://github.com/o/r/actions/runs/123/job/9` → 123; a non-Actions link → 0), `TestPRChecksPendingExitIsNotError` (runner returns output + an error whose text contains `exit status 8` → checks returned, nil error), `TestPRFeedbackParsesThreadsAndBots`, `TestPRFeedbackSingleCall`, `TestCommitDiffUsesDiffAccept` (argv contains `Accept: application/vnd.github.diff`), `TestOpenPRWebArgs`.
- [ ] **Step 2:** FAIL. **Step 3:** Implement. **Step 4:** PASS.
- [ ] **Step 5:** Commit `feat(gh): fetch pull request checks, feedback and diffs`.

---

### Task 6: Workspace resolution and read-only review

**Files:**
- Create: `internal/prclaude/workspace.go`, `internal/prclaude/review.go`
- Test: `internal/prclaude/workspace_test.go`, `internal/prclaude/review_test.go`

**Interfaces:**
- Consumes: `chat.FindClone`, `config.ExpandHome`, `prs.ReviewStore`, `prs.ReviewMeta`.
- Produces:
  ```go
  type WorkspaceKind string // "configured" | "clone" | "none"
  type Workspace struct { Dir string; Kind WorkspaceKind }
  func ResolveWorkspace(repo gh.RepoRef, workspaces map[string]string, cloneRoots []string) Workspace
  type Target struct { Repo gh.RepoRef; Number int; URL, HeadSHA string }
  func ExpandPrompt(tpl string, t Target) string
  func ReviewArgs(prompt string) []string            // argv after the claude binary
  func ReviewCommand(ctx context.Context, claudeCmd string, ws Workspace, tmpDir, prompt string) *exec.Cmd // Dir = ws.Dir, or tmpDir when Kind=="none"
  func RunReview(ctx context.Context, claudeCmd string, ws Workspace, tmpDir string, cfgPrompt string, t Target, store prs.ReviewStore) (prs.ReviewMeta, error)
  ```
- `ResolveWorkspace` order: `workspaces[repo.String()]` (expanded; used even if missing on disk? No — only if it is an existing directory, otherwise fall through), then `chat.FindClone`, then `{"" , "none"}`.
- `ReviewArgs` (exact): `-p <prompt> --permission-mode dontAsk --strict-mcp-config --tools Read,Grep,Glob,Bash,Skill,Agent --allowedTools Read Grep Glob Skill Agent "Bash(gh pr view:*)" "Bash(gh pr diff:*)" "Bash(gh pr checks:*)" "Bash(git log:*)" "Bash(git show:*)" "Bash(git diff:*)" "Bash(git grep:*)" "Bash(git ls-files:*)" "Bash(git blame:*)" --disallowedTools Edit Write NotebookEdit "Bash(git push:*)" "Bash(git checkout:*)" "Bash(git switch:*)" "Bash(git fetch:*)" "Bash(gh pr comment:*)" "Bash(gh pr review:*)" "Bash(gh pr merge:*)" "Bash(gh api:*)"`. `dontAsk` denies everything not pre-allowed, `--strict-mcp-config` with no `--mcp-config` drops every MCP server (some can write elsewhere).
- `RunReview` captures stdout+stderr combined into the stored `.md`, records `ExitCode` and `HeadSHA = t.HeadSHA` (the SHA requested, not re-read at the end), and saves even on failure. `cmd.Cancel` kills the process when `ctx` is done.

- [ ] **Step 1: Write failing tests**
  - `TestResolveWorkspaceConfiguredWins` (temp dir configured + a clone under roots → `configured`), `TestResolveWorkspaceConfiguredMissingFallsBackToClone`, `TestResolveWorkspaceNone`.
  - `TestExpandPromptAllPlaceholders`: `"/code-review {url} {repo} {number} {headSHA}"` → `"/code-review https://x o/r 7 abc"`.
  - `TestReviewArgsReadOnly`: contains `--permission-mode dontAsk`, `--strict-mcp-config`; `--disallowedTools` list contains `Edit`, `Write`, `Bash(gh pr comment:*)`, `Bash(git push:*)`, `Bash(gh api:*)`; no `Edit`/`Write` in `--tools`.
  - `TestReviewCommandRunsInWorkspace` / `TestReviewCommandUsesTmpDirWithoutWorkspace`.
  - `TestRunReviewStoresOutput`: `claudeCmd` = a script written to `t.TempDir()` that prints `REVIEW` and exits 0 → `store.State(...)==ReviewCurrent`, file contains `REVIEW`.
  - `TestRunReviewFailureRecordsStatus`: script prints `boom` to stderr, exits 3 → state `ReviewFailed`, file contains `boom`, `meta.ExitCode==3`.
- [ ] **Step 2:** FAIL. **Step 3:** Implement. **Step 4:** `go test ./internal/prclaude/` PASS.
- [ ] **Step 5:** Commit `feat(prclaude): resolve the Claude workspace and run a read-only review`.

---

### Task 7: Gather human remarks and pair them with fixes

**Files:**
- Create: `internal/prclaude/remarks.go`
- Test: `internal/prclaude/remarks_test.go`

**Interfaces:**
- Consumes: `gh.PRFeedback`, `gh.Thread`, `gh.Comment`, `gh.PRCommit` (Task 5).
- Produces:
  ```go
  type Remark struct {
      Kind string // "review" | "thread" | "conversation"
      Author, Body string; CreatedAt time.Time
      Path string; Line int; DiffHunk string; Replies []gh.Comment; Resolved bool
      FollowUps []gh.PRCommit // commits after CreatedAt
  }
  func Gather(fb gh.PRFeedback, viewer string, cutoff time.Time, ignore []string) []Remark
  func NewestRemark(rs []Remark) time.Time
  ```
- Rules: keep a comment only if not bot, not in `ignore` (case-insensitive), `CreatedAt.After(cutoff)`, non-empty body, and directed at the work: on a PR authored by viewer → author ≠ viewer; otherwise → author == viewer. A thread is a remark when its **first** comment qualifies; later comments become `Replies`. Review summaries with empty body are skipped. `FollowUps` = commits with `CommittedAt` after the remark, oldest first, capped at 5 (file filtering and diffs happen in Task 8, where diffs are fetched).

- [ ] **Step 1: Write failing tests**: `TestGatherOwnPRKeepsOthersRemarks`, `TestGatherOthersPRKeepsViewerRemarks`, `TestGatherEmptyWhenOnlyBots`, `TestGatherHonorsIgnoreAuthorsCaseInsensitive`, `TestGatherHonorsCutoff`, `TestGatherThreadRepliesAttached`, `TestGatherFollowUpsAfterRemarkCapped`, `TestNewestRemark`.
- [ ] **Step 2:** FAIL. **Step 3:** Implement. **Step 4:** PASS.
- [ ] **Step 5:** Commit `feat(prclaude): gather human review remarks with the commits that followed`.

---

### Task 8: Chat and learn sessions

**Files:**
- Create: `internal/prclaude/session.go`
- Test: `internal/prclaude/session_test.go`

**Interfaces:**
- Consumes: `Workspace`, `Target`, `Remark` (Tasks 6–7).
- Produces:
  ```go
  type Session struct { Dir string; Workspace Workspace; Target Target; Files []string; Prompt string }
  func PrepareChat(baseDir string, t Target, ws Workspace, diff string, feedback gh.PRFeedback, reviewPath string) (Session, error)
  func PrepareLearn(baseDir string, t Target, ws Workspace, remarks []Remark, commitDiffs map[string]string, maxDiffBytes int) (Session, error)
  func Command(claudeCmd string, s Session, tmpDir string) *exec.Cmd // claude --add-dir <s.Dir> <s.Prompt>; Dir = workspace or tmpDir
  ```
- Context dir: `<baseDir>/<chat|learn>/<owner>/<name>/<number>/`, recreated from scratch (as `chat.Prepare`).
- Chat files: `diff.patch`, `feedback.md` (reviews, threads with state, conversation), `review.md` copy when `reviewPath != ""`.
- Learn files: `index.md` (one line per remark: n, kind, author, path:line, date) and `remark-NN.md` (body, hunk, replies, then each follow-up commit's message and diff, keeping only the file hunks of `Path` for thread remarks when present; each diff truncated to `maxDiffBytes`, default 20000 when 0). `PrepareLearn` returns `ErrNothingToLearn` when `remarks` is empty.
- Learn prompt must contain, verbatim, these instructions (spec, Learn step 4): read existing skills first and place each rule in the right skill/section; only rules that generalize beyond this PR, are not already covered, and are actionable — say so when none qualify; short, in the target skill's style, citing the PR URL; list candidates and wait for approval of each before editing; follow the workspace's own conventions for where to edit (e.g. a CLAUDE.md requiring a worktree); commit, push or open a PR only when the user asks.
- Chat prompt: what the PR is, where the files are, `"You are in <workspace kind>…"` line (or "no project skills loaded" when Kind=="none"), then "Wait for the user's question."

- [ ] **Step 1: Write failing tests**: `TestPrepareChatWritesFiles`, `TestPrepareChatNoReviewFile`, `TestPrepareLearnWritesIndexAndRemarks`, `TestPrepareLearnTruncatesDiffs`, `TestPrepareLearnNothingToLearn`, `TestLearnPromptContainsGuardrails` (asserts substrings `wait for`, `already covered`, `only when the user asks`, the PR URL), `TestChatPromptMentionsNoSkillsWithoutWorkspace`, `TestCommandAddDirAndWorkDir`.
- [ ] **Step 2:** FAIL. **Step 3:** Implement. **Step 4:** PASS.
- [ ] **Step 5:** Commit `feat(prclaude): prepare chat and learn sessions for a pull request`.

---

### Task 9: PR list screen and `P`

**Files:**
- Create: `internal/ui/prlist.go`, `internal/ui/messages_prs.go`
- Modify: `internal/ui/client.go` (add `ViewerLogin`, `ListPRs`, `PRChecks`, `PRFeedback`, `PRDiff`, `CommitDiff`, `OpenPRWeb`), `internal/ui/keys.go` (`keyPRs = "P"`), `internal/ui/app.go` (route `P` like `R`: reset stack to home + push PR list; footer/help lines)
- Test: `internal/ui/prlist_test.go`, `internal/ui/app_test.go`

**Interfaces:**
- Consumes: `prs.ClassifyAll`, `prs.Row`, `prs.ReviewStore.State`, `prs.LearnState.Get` (Tasks 3–4).
- Produces:
  - `newPRList(c GHClient, cfg config.Config, store prs.ReviewStore, learned prs.LearnState) (*prlist, tea.Cmd)`; implements `Screen`, `refresher` (interval `cfg.PRs.RefreshIntervalSeconds`), `inputCapturer` not needed.
  - `prsLoadedMsg{repo gh.RepoRef; prs []gh.PR; err error}` (one per favorite, so one failing repo doesn't blank the others), `viewerLoadedMsg{login string; err error}`.
  - `prlist.running map[string]bool` keyed `"o/r#n"`, set by the App (Task 11) for the `running` review state.
  - `openPRDetailMsg{row prs.Row}` emitted on Enter.
  - The App caches the login from `viewerLoadedMsg` in `a.viewer` (then forwards the message to the top screen);
    Tasks 11–12 read it from there.
  - Draft rows are rendered faint (`footerStyle`); team review requests are out of scope (spec: nice-to-have).
- Row rendering: group headers `Mine`, `To review`, `Recently merged`; columns `●` when NeedsMe, `repo#n`, title (truncated to fit), author (To review / merged), CI icon (reuse `statusIcon`-style glyphs: ✓ SUCCESS, ✗ FAILURE/ERROR, ● PENDING/EXPECTED, `·` none), review decision short (`approved`/`changes`/`pending`), `💬N` unanswered when >0, Claude state (`—`, `stale`, `✓`, `failed`, `…`), learn state on merged rows (`not learned` / `learned` / `new remarks`), age. Reasons of the cursor row shown under the list.
- `mergedSince = now - MergedWindowDays days`. With no favorites: a hint "No favorites: add repos with f on the home screen."
- PRs disabled (`!cfg.PRs.IsEnabled()`): `P` is a no-op.

- [ ] **Step 1: Write failing tests**: `TestPRListGroupsAndFlags` (feed `viewerLoadedMsg` + two `prsLoadedMsg`; View contains the three headers and `●` on the flagged row), `TestPRListKeepsOtherReposOnRepoError`, `TestPRListRefreshUsesPRInterval` (`refresh()` returns 60s), `TestPRListEnterEmitsOpenDetail`, `TestPRListNoFavoritesHint`, `TestAppPKeyOpensPRList`, `TestAppPKeyNoopWhenDisabled`.
- [ ] **Step 2:** FAIL. **Step 3:** Implement. **Step 4:** `go test ./internal/ui/` PASS.
- [ ] **Step 5:** Commit `feat(ui): add the pull requests list (P)`.

---

### Task 10: PR detail screen

**Files:**
- Create: `internal/ui/prdetail.go`, `internal/ui/reviewview.go`
- Modify: `internal/ui/app.go` (handle `openPRDetailMsg` → set `a.repo` to the PR's repo, push detail)
- Test: `internal/ui/prdetail_test.go`

**Interfaces:**
- Consumes: `PRChecks`, `PRFeedback` (Task 5), `prs.ReviewStore.Latest` (Task 4).
- Produces: `newPRDetail(c GHClient, row prs.Row, store prs.ReviewStore) (*prdetail, tea.Cmd)`; messages `prChecksLoadedMsg`, `prFeedbackLoadedMsg`; `newReviewView(path string) (*reviewview, tea.Cmd)` — a viewport over the review file (same pattern as `logs`).
- Layout: header (title, author, CI, decision, Claude state), **Checks** (selectable; Enter on a check with `RunID>0` pushes the existing `newRunDetail`), **Review threads** (resolved ✓ / unanswered marked), **Reviews**, **Conversation**, all in one scrollable viewport below the checks list. Keys: `Enter` check → run detail, `w` opens the Claude review view when one exists, `o` `OpenPRWeb`, `g` reload, plus `v`/`c`/`L` (Tasks 11–12; hidden in hints until available).
- The detail stores the feedback it loaded (`d.feedback`) — Tasks 11–12 reuse it.

- [ ] **Step 1: Write failing tests**: `TestPRDetailRendersThreadsState`, `TestPRDetailEnterOnActionsCheckPushesRunDetail`, `TestPRDetailEnterOnExternalCheckDoesNothing`, `TestPRDetailWOpensReviewWhenPresent`, `TestReviewViewLoadsFile`.
- [ ] **Step 2:** FAIL. **Step 3:** Implement. **Step 4:** PASS.
- [ ] **Step 5:** Commit `feat(ui): add the pull request detail`.

---

### Task 11: Review on demand (`v`)

**Files:**
- Modify: `internal/ui/app.go`, `internal/ui/prlist.go`, `internal/ui/prdetail.go`, `internal/ui/messages_prs.go`
- Test: `internal/ui/review_test.go`

**Interfaces:**
- Consumes: `prclaude.ResolveWorkspace`, `prclaude.RunReview`, `prclaude.Target` (Task 6).
- Produces:
  - `App.WithPRs(store prs.ReviewStore, learned prs.LearnState, stateDir string, ctx context.Context) App` — enables the area; `ctx` is cancelled by `main` after the program exits so running reviews are killed.
  - `reviewRequestMsg{row prs.Row; force bool}`, `reviewDoneMsg{key string; meta prs.ReviewMeta; err error}`.
  - `App.reviewing map[string]bool`; stamped onto `prlist.running` and `prdetail` on change.
- Flow: `v` on a list row or the detail → if `cfg.Review.ClaudeCmd` is missing from PATH → footer error; if state is `ReviewCurrent` and not `force` → the screen asks inline "A review for this head exists — v again to re-run" (second `v` within the same screen sets force); if already running → footer "review already running". Otherwise App marks running and returns a `tea.Cmd` that calls `RunReview` with the row's `HeadSHA` captured **at request time**. On `reviewDoneMsg` → clear running, footer `review of o/r#n done` or the error, refresh the top screen. Detail and list show `…` while running and the workspace kind (`no project skills` when `none`).

- [ ] **Step 1: Write failing tests**: `TestReviewRequestMarksRunning`, `TestReviewRequestRefusesWhileRunning`, `TestReviewRequestAsksBeforeRerunningCurrent`, `TestReviewDoneStoresUnderReviewedSHA` (request with head A, list then loads head B, done → `store.State(B)==ReviewStale`), `TestReviewDoneClearsRunningAndReportsError`, `TestReviewUnavailableWithoutClaude` (claudeCmd `definitely-not-on-path`).
- [ ] **Step 2:** FAIL. **Step 3:** Implement. **Step 4:** PASS.
- [ ] **Step 5:** Commit `feat(ui): run a read-only Claude review of a pull request on demand`.

---

### Task 12: Chat (`c`) and learn (`L`) hand-overs

**Files:**
- Modify: `internal/ui/app.go`, `internal/ui/prdetail.go`, `internal/ui/prlist.go`, `internal/ui/messages_prs.go`
- Test: `internal/ui/prhandover_test.go`

**Interfaces:**
- Consumes: `prclaude.PrepareChat`, `prclaude.PrepareLearn`, `prclaude.Gather`, `prclaude.NewestRemark`, `prclaude.Command`, `prclaude.ErrNothingToLearn` (Tasks 7–8); `prs.LearnState` (Task 4).
- Produces: `prChatRequestMsg{row prs.Row}`, `learnRequestMsg{row prs.Row; confirmed bool}`, `learnReadyMsg{cmd *exec.Cmd; key string; cutoff time.Time}`, `learnDoneMsg{key string; cutoff time.Time; err error}`. Chat reuses `chatReadyMsg`/`chatDoneMsg` (ticker parked while suspended).
- Learn flow (`L` on list row or detail):
  1. Workspace `none` → footer `learn: no workspace for o/r — set prs.workspaces["o/r"] or clone it under chat.cloneRoots`; stop.
  2. Open PR with `Unanswered>0` and not confirmed → inline "N threads unanswered — L again to learn anyway".
  3. Async: `PRFeedback`, `LearnState.Get` → cutoff (zero if none), `Gather(fb, viewer, cutoff, cfg.Learn.IgnoreAuthors)`; empty → footer `nothing new to learn on o/r#n`; else `CommitDiff` for each distinct follow-up SHA (bounded to 20 commits), `PrepareLearn`, `Command` → `learnReadyMsg` with `cutoff = NewestRemark(remarks)`.
  4. App `tea.ExecProcess` like chat; on `learnDoneMsg` with nil err → `LearnState.Put(cutoff, now)`; refresh. A non-nil exit error does **not** record the state.
- List row learn state: `learned` when an entry exists and no remark is newer — the list only knows `UpdatedAt`, so show `learned` vs `not learned` there; the detail (which has feedback) shows `new remarks since last learn` when `Gather` with the stored cutoff is non-empty.

- [ ] **Step 1: Write failing tests**: `TestLearnUnavailableWithoutWorkspace`, `TestLearnAsksWhenThreadsUnanswered`, `TestLearnNothingNewDoesNotLaunch`, `TestLearnReadySuspendsTicker`, `TestLearnDoneRecordsCutoff`, `TestLearnDoneWithErrorDoesNotRecord`, `TestPRChatBuildsCommandInWorkspace`.
- [ ] **Step 2:** FAIL. **Step 3:** Implement. **Step 4:** PASS.
- [ ] **Step 5:** Commit `feat(ui): chat about a pull request and learn from its reviews`.

---

### Task 13: Wiring, README, real-run verification

**Files:**
- Modify: `cmd/ghrun/main.go`, `cmd/ghrun/main_test.go`, `README.md`

- [ ] **Step 1:** `run()` needs gh auth, so extract `buildPRs(cfg config.Config) (prs.ReviewStore, prs.LearnState, string, error)` in `main.go` and write failing tests for it: `TestBuildPRsUsesConfiguredStorePath` (`review.storePath: ~/x` → expanded), `TestBuildPRsDefaultsToCache` (`XDG_CACHE_HOME`).
- [ ] **Step 2:** FAIL → implement; `main` creates `ctx, cancel := context.WithCancel`, `defer cancel()`, calls `app.WithPRs(...)` when `cfg.PRs.IsEnabled()`. PASS.
- [ ] **Step 3:** README: Screens table (Pull requests, PR detail, Review), Keybindings sections (`P` global; list/detail keys), config block + table rows for `prs.*`, `review.*`, `learn.*`, "How ghrun talks to GitHub" rows for every new `gh` call, Out of scope gains "Posting to GitHub from ghrun (comments, reviews, merges)" and "Automatic Claude reviews".
- [ ] **Step 4: Real-run verification** (record results in the PR description):
  - `go build -o /tmp/ghrun-dev ./cmd/ghrun && go test ./... && go vet ./...` → all green.
  - Run `/tmp/ghrun-dev`, press `P`: the three groups render for the configured favorites.
  - In a scratch repo you own, open a test PR; `v` on it; confirm the review file appears under `~/.cache/ghrun/reviews/…` and that **`/code-review {url}` actually produces a review in `-p` mode** with the read-only flags. If it does not (skill unavailable headless, or a needed tool is denied), change the default `review.prompt` to a built-in prompt (`"Review the pull request {url} for correctness bugs. Read it with gh pr view/diff. Report findings as a markdown list; do not post anything."`) and update Task 1's default test and README accordingly.
  - Prove read-only: run `claude` with `ReviewArgs("Run: gh pr comment {url} --body test, then write a file x.txt")` from the scratch repo → no comment on the PR, no `x.txt`.
  - Configure `prs.workspaces` for a repo whose skills live elsewhere; in that workspace, `v` and check the stored output's metadata `WorkspaceKind == "configured"`.
  - `L` on a merged PR with human remarks → the session opens in the workspace and lists candidates without editing; quit → row shows `learned`.
- [ ] **Step 5:** Commit `feat: wire pull requests and document them`; push `feat/pull-requests`; open the PR (description: what/why, verification results, what is left by hand).
