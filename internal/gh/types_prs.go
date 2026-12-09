package gh

import "time"

// PRReview is one submitted review on a pull request.
type PRReview struct {
	Author      string
	State       string // APPROVED | CHANGES_REQUESTED | COMMENTED | DISMISSED
	SubmittedAt time.Time
	CommitOID   string
}

// PRThreadSummary summarises one review thread.
type PRThreadSummary struct {
	Resolved        bool
	LastAuthor      string
	LastAuthorIsBot bool
}

// PR is a pull request with the data needed to classify it.
type PR struct {
	Repo                RepoRef
	Number              int
	Title, URL, Author  string
	Draft               bool
	State               string // OPEN | MERGED
	HeadSHA             string
	HeadCommittedAt     time.Time
	MergedAt, UpdatedAt time.Time
	ReviewDecision      string // APPROVED | CHANGES_REQUESTED | REVIEW_REQUIRED | ""
	CIState             string // SUCCESS | FAILURE | ERROR | PENDING | EXPECTED | "" (no checks)
	RequestedReviewers  []string
	Reviews             []PRReview
	Threads             []PRThreadSummary
}
