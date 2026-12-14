# ghrun — Pull requests: track, review with Claude, learn from human reviews

Date: 2026-12-09 · Status: design, awaiting approval (builder check done)

## Intent

The author follows pull requests across a handful of repositories, in two roles:

- **Author** — many of their PRs are written with Claude; colleagues leave review remarks on them.
- **Reviewer** — colleagues' PRs wait for their review.

Today, checking where every PR stands means juggling `gh pr view` (which shows only part of the review
activity), the web UI and CI pages. Reviews are done entirely by hand. And the same remarks come back from PR
to PR, because nothing turns a human remark into a rule Claude follows next time. In one workspace this was
already done by hand: a "Review rules — what reviewers send back" section was written into a skill after one
PR's review. This feature makes that loop routine.

ghrun gains three things:

1. **Track** — a multi-repo pull-request view: CI, review state, unanswered threads, and whether a Claude review
   is up to date.
2. **Review** — on the user's explicit go-ahead (a key press), Claude reviews a PR locally; the result is shown in
   ghrun and never posted.
3. **Learn** — on a PR whose human remarks have been addressed, ghrun gathers each remark with the commits that
   followed it and hands an interactive Claude session the job of proposing skill rules; the user validates them
   in that session before anything is written.

## Goals

- One screen answering "which PR needs me now, and why".
- Both roles covered: the user's own PRs, and PRs awaiting their review.
- A Claude review runs only when the user asks, per PR, and its result is kept and shown, tied to the head
  commit it reviewed (so ghrun can tell when it is stale).
- Lessons from human reviews end up as concise, general rules in the right skill, after the user validates them.
- **Portable**: nothing specific to one organization or workspace in the code. Everything site-specific (repos,
  where skills live, bots to ignore) is configuration.

## Non-goals

- Automatic reviews (on new commits, on review request). The user gives the go-ahead each time, for now. The
  design should not make adding an opt-in trigger later hard, but must not build it.
- ghrun itself writing to GitHub for PRs: no comment, approve, request-changes, merge, thread resolution.
  Posting, if ever, happens inside the interactive Claude session the user drives (`c`), not from ghrun.
- ghrun editing skill files itself, or opening the PR that carries new rules. The interactive session edits
  files once the user agrees; committing and opening the PR follow the user's usual flow.
- GitHub Enterprise / multi-host, notifications (already out of scope for ghrun).

## Anti-goals (failure even if it "works")

- **Skill bloat**: rules that only made sense for one PR, duplicates of existing rules, or long essays. A skill
  that grows with anecdotes stops being read. The learn flow must push for few, general, deduplicated rules —
  and "no rule worth keeping" must be a normal outcome.
- **A review that leaks out**: a headless review that posts a comment, pushes, or changes the user's clone (e.g.
  checks out the PR branch in a clone they are working in). This must be prevented by the tools Claude is given,
  not by wording in the prompt.
- **A sluggish ghrun**: the PR view must not block the UI nor burn the GitHub rate limit on every refresh.

## Constraints

- Same stack and conventions as the rest of ghrun: Go, Bubbletea screen stack, every GitHub access through the
  `gh` CLI via `internal/gh.Runner` (testable with fixtures), async commands, errors in the footer.
- Same Claude integration pattern as the run chat (`internal/chat`): materialize context files in a directory,
  find the local clone via `cloneRoots`, run `claude` with `--add-dir`.
- Requires the `claude` CLI on `PATH` for review and learn; the track part works without it (degrade gracefully,
  as `explain` and `chat` do).
- Config in `~/.config/ghrun/config.yaml`, cache/state under `XDG_CACHE_HOME`.

## Approaches considered

| | Approach | Trade-off | Outcome |
|---|---|---|---|
| 1 | Node script inside the author's workspace repo, next to its other tooling | Quickest to write, but tied to that workspace | Rejected: must be exportable |
| 2 | A Claude skill only (`/pr-pilot`), no CLI | No code, but every status check costs tokens and time; not a CLI | Rejected |
| 3 | A new sibling project to ghrun (same stack) | Single-purpose, but duplicates ghrun's gh runner, screen stack and Claude launch; jumping to a PR's failing CI logs means switching tools | Rejected |
| 4 | **A "Pull requests" area inside ghrun** | Reuses favorites, live refresh, run detail/logs, Claude launch; widens ghrun's scope from "Actions" to "Actions + PRs" | **Chosen** by the user |

## Design

### Which PRs

For each repo in `favorites` (and only those), open PRs in two groups:

- **Mine** — authored by the authenticated user.
- **To review** — where a review is requested from the user (directly; team requests are a nice-to-have), plus
  PRs the user already reviewed that received new commits since their last review.
- **Others** — every other open PR of the repo (added 2026-12-11 at the user's request: the list shows all PRs,
  not only those that involve the user). Never flagged as needing the user.

- **Recently merged** — every PR merged within the last `prs.mergedWindowDays` (default **30**); until 2026-12-11,
  only those the user authored or reviewed. They exist mainly so a PR can still be learned from once it is merged — which is when its review
  is usually over. Not flagged as needing the user; the row shows the learn state ("not learned", "learned",
  "new remarks since last learn").

Drafts are shown (dimmed) unless `prs.includeDrafts: false`.

### Screens and keys

- `P` (global, new) — **Pull requests** screen. Lists both groups. Per row: `repo#n`, title (truncated), author
  (in "To review"), CI rollup (✓ / ✗ / ●), review decision (approved / changes requested / pending), **unanswered
  human threads** count, **Claude review** state (`—` none · `stale` reviewed an older head · `✓` up to date),
  age. Rows needing the user are flagged — the author-side "needs me" rules: CI failing, unanswered threads,
  changes requested; the reviewer-side rules: a review is requested from the user, or the user's last review
  was "changes requested" and commits were pushed since. A PR the user approved or only commented on, with new
  commits since, is listed but not flagged — otherwise every PR once touched looks urgent. *(Builder's call.)*
- `Enter` — **PR detail**: checks (Enter on a check run → the existing run detail / logs screens), the three
  lists of human activity (review summaries, inline threads with resolved/unanswered state, conversation),
  and the Claude review if any.
- `v` — **Review with Claude** (the go-ahead). Runs in the background; the row shows progress; the result opens
  in a scrollable view and is stored. If an up-to-date review exists, asks for confirmation before re-running.
- `c` — **Chat about this PR**: hands the terminal to interactive `claude` in the local clone, with the PR's
  diff, threads and Claude review as context files (same mechanics as the run chat).
- `L` — **Learn from this PR** (see below).
- `o` — open the PR in the browser. `g` — refresh.

(Exact letters may change to avoid clashes; `P` must stay global.)

An "unanswered thread" is an unresolved inline thread whose last comment is not from the PR author. Resolution
state comes from GraphQL (`reviewThreads.isResolved`) — REST does not expose it.

### Review with Claude

- Command: `claude -p` with a configurable prompt template, default `/code-review {url}` (Claude Code's bundled
  review skill, which takes a PR target). **Run from the repo's Claude workspace** (see "Claude workspace"
  below) — e.g. a skills repo such as a workspace hosting the skills of several sub-repos — so that its
  `CLAUDE.md` and skills, including the rules learned from past reviews, load. Fallback: the local clone; then a
  temp dir. *(User's decision.)*
- **The workspace and the clone are never modified**: no checkout, no fetch into the user's branches. The review works from the PR
  diff via `gh`. (If a later need for a checked-out tree appears, use a throwaway worktree — not in this scope.)
- **Read-only by capability**: the headless run gets a tool allow/deny list that permits reading files and
  read-only `gh` calls, and denies anything that posts, pushes, edits or writes (`gh pr comment|review|merge`,
  `gh api` with a non-GET method, `git push`, `Edit`, `Write`…). A prompt instruction is not enough.
- Output stored at `<cache>/ghrun/reviews/<owner>/<repo>/<number>/<headSHA>.md`, with a small metadata
  sidecar (start/end time, exit status, command). "Up to date" = a successful review exists for the PR's current
  head SHA.
- Several reviews may run at once (one per PR); they survive navigating away but not quitting ghrun.
- **The review sees the learned rules** because it runs where they are written: the same workspace as the learn
  flow. The point of learning is that a problem is not repeated, so the next review checks against them. *(R21:
  the review runs with `--restricted`, which loads neither `CLAUDE.md` nor skills, so ghrun's prompt has Claude
  read `./CLAUDE.md` and the relevant `./.claude/skills/**/SKILL.md` as review criteria instead, citing the rule
  each finding breaks.)*

### Learn from a PR

Pressing `L` on a PR, open or recently merged. On an open PR with unanswered human threads, ghrun warns
(the lesson may not be settled yet) and proceeds on confirmation:

1. **Gather** human feedback: review summaries, inline threads (with replies, path, line, diff hunk) and
   conversation comments. Keep only humans: drop `user.type == "Bot"` and any login in `learn.ignoreAuthors`.
   Keep every human remark, whoever wrote it (changed 2026-12-11: the first rule — on the user's own PRs, remarks
   by others; on others' PRs, remarks by the user — found nothing on a PR its author had reviewed and fixed
   themselves, which is a lesson too).
2. **Pair** each remark with what followed: the commits pushed after it (and, for an inline remark, those that
   touch the same file), with their diffs, plus the thread replies.
   Also take **the PR itself**: its title, state, description and diff (changed 2026-12-14: a PR with no human
   remark, such as one that changes how a shared library behaves and explains it in its description, found
   nothing to learn, while what it changes in the code's behavior is a lesson too — and can make a skill
   statement false).
3. **Materialize** this as context files (the PR's description and diff, one file per remark, plus an index) in
   a context directory.
4. **Hand over** the terminal to interactive `claude`, started in the PR repo's **Claude workspace** (below),
   with `--add-dir` on the context directory and a prompt that asks Claude to:
   - read the existing skills first, and place each candidate rule in the right skill and section;
   - show a coverage table first, one row per point drawn from the PR's changes or from the remarks: the rule
     that covers it, "partly covered", "contradicted" (a skill statement the PR makes false), or "none";
   - flag candidates drawn from an unmerged PR, whose code may still change;
   - propose only rules that generalize beyond this PR, are not already covered, and are actionable; say
     plainly when none qualify;
   - write each rule short, in the style of the target skill, citing the source PR;
   - list the candidates and **wait for the user's approval** of each before editing any file;
   - follow the workspace's own conventions for where to edit (e.g. a `CLAUDE.md` that requires a dedicated
     worktree) — ghrun does no git work itself;
   - commit, push or open a PR only when the user asks for it in the session.
5. After the session ends, ghrun records the PR as learned (PR + date of the newest remark gathered) in a small
   state file, and shows it on the row. **Re-learning is incremental**: it gathers only remarks newer than that
   cutoff, and the row shows "new remarks since last learn" when there are some. *(Builder's call.)* A PR never
   learned from opens a session even without remarks; a PR already learned from with no new remark has nothing
   new to learn.

### Claude workspace (portability)

Every Claude run about a PR — review (`v`), chat (`c`), learn (`L`) — starts in the repo's **Claude workspace**:
the directory whose `CLAUDE.md` and `.claude/skills` apply to that repo, and where learned rules are written. In
some setups that is not the repo itself (e.g. a workspace repo that hosts the skills of several sub-repos, with
the sub-repos cloned inside it). Resolution for a repo `owner/name`:

1. `prs.workspaces["owner/name"]` if set (explicit path, the root of the workspace);
2. otherwise the local clone found via `cloneRoots`;
3. otherwise: review and chat run from a temp dir (no project skills — the PR row says so); `L` is unavailable,
   with a footer message naming the key to set.

Running chat and learn there too, not only the review, is the builder's call: one place per repo, so all three
see the same rules.

### Configuration (additions)

```yaml
prs:
  enabled: true
  refreshIntervalSeconds: 60     # PR data refresh; independent from the runs' fast cadence
  includeDrafts: true
  mergedWindowDays: 30           # "Recently merged" group, for learning after merge
  workspaces: {}                 # "owner/name": path — where Claude runs for this repo (its skills live there)
review:
  enabled: true
  claudeCmd: claude
  prompt: "/code-review {url}"   # {url}, {repo}, {number}, {headSHA} are substituted
  storePath: ~/.cache/ghrun/reviews
learn:
  enabled: true
  claudeCmd: claude
  ignoreAuthors: []              # extra non-human logins (bots are dropped already)
```

README gets the new screens, keys, config keys and the `gh` calls table rows; "Out of scope" gains "posting to
GitHub from ghrun" and "automatic reviews".

## Left to the builder

- `gh` calls: `gh search prs` vs per-repo `gh pr list --search`, and how much goes through GraphQL — as long as one
  refresh of N favorites stays a small, bounded number of calls and thread details are fetched lazily (on detail
  open, or batched in one GraphQL query).
- Exact columns, widths, icons and colors; exact key letters (except global `P`).
- The precise tool allow/deny list for the headless review, as long as it is read-only in effect; verify it by a
  test that the built command carries it.
- Whether `/code-review` works in `claude -p` — verify; if not, ship a built-in review prompt as the default.
- How "commits after a remark" are matched (timestamps vs. thread `outdated` state), and how much diff is kept
  per remark (bounded).
- Package layout (likely `internal/gh` additions, `internal/prs` for models/state, `internal/review`,
  `internal/learn`, new `internal/ui` screens), following the existing ones.
