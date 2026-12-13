// Package prs decides which group a pull request belongs to and whether it needs the user.
package prs

import (
	"fmt"
	"sort"

	"github.com/stephaneHerraiz/ghrun/internal/gh"
)

// Group is the list section a PR is shown in.
type Group int

const (
	GroupNone Group = iota
	GroupMine
	GroupToReview
	GroupOthers // open PRs that don't involve the viewer
	GroupMerged
)

// Row is a classified PR.
type Row struct {
	PR         gh.PR
	Group      Group
	NeedsMe    bool
	Reasons    []string
	Unanswered int
}

// Unanswered counts unresolved threads last written by someone other than the
// PR author, bots excluded.
func Unanswered(pr gh.PR) int {
	n := 0
	for _, t := range pr.Threads {
		if !t.Resolved && t.LastAuthor != pr.Author && !t.LastAuthorIsBot {
			n++
		}
	}
	return n
}

// viewerLatestReview returns the viewer's latest submitted review; pending
// (draft) reviews and zero timestamps are ignored.
func viewerLatestReview(pr gh.PR, viewer string) (gh.PRReview, bool) {
	var best gh.PRReview
	found := false
	for _, r := range pr.Reviews {
		if r.Author != viewer || r.State == "PENDING" || r.SubmittedAt.IsZero() {
			continue
		}
		if !found || r.SubmittedAt.After(best.SubmittedAt) {
			best, found = r, true
		}
	}
	return best, found
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// Classify places one PR in a group for the viewer and flags whether it needs them.
func Classify(pr gh.PR, viewer string) Row {
	row := Row{PR: pr, Unanswered: Unanswered(pr)}
	latest, reviewed := viewerLatestReview(pr, viewer)
	switch {
	case pr.State == "OPEN" && pr.Author == viewer:
		row.Group = GroupMine
		if pr.CIState == "FAILURE" || pr.CIState == "ERROR" {
			row.Reasons = append(row.Reasons, "CI failing")
		}
		if row.Unanswered > 0 {
			row.Reasons = append(row.Reasons, fmt.Sprintf("%d unanswered", row.Unanswered))
		}
		if pr.ReviewDecision == "CHANGES_REQUESTED" {
			row.Reasons = append(row.Reasons, "changes requested")
		}
	case pr.State == "OPEN":
		requested := contains(pr.RequestedReviewers, viewer)
		if !requested && !reviewed {
			row.Group = GroupOthers
			break
		}
		row.Group = GroupToReview
		if requested {
			row.Reasons = append(row.Reasons, "review requested")
		}
		if reviewed && latest.State == "CHANGES_REQUESTED" && pr.HeadSHA != latest.CommitOID {
			row.Reasons = append(row.Reasons, "new commits since changes requested")
		}
	case pr.State == "MERGED":
		row.Group = GroupMerged
	}
	row.NeedsMe = len(row.Reasons) > 0
	return row
}

// ClassifyAll classifies, drops closed PRs (and drafts unless includeDrafts),
// and sorts: needs-me first, then group, then most recently updated.
func ClassifyAll(prs []gh.PR, viewer string, includeDrafts bool) []Row {
	var rows []Row
	for _, pr := range prs {
		if pr.Draft && !includeDrafts {
			continue
		}
		if r := Classify(pr, viewer); r.Group != GroupNone {
			rows = append(rows, r)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.NeedsMe != b.NeedsMe {
			return a.NeedsMe
		}
		if a.Group != b.Group {
			return a.Group < b.Group
		}
		return a.PR.UpdatedAt.After(b.PR.UpdatedAt)
	})
	return rows
}
