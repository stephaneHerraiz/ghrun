package gh

import "time"

// RateLimit is the GraphQL budget left, as a query reports it.
type RateLimit struct {
	Remaining int       `json:"remaining"`
	ResetAt   time.Time `json:"resetAt"`
}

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
	MergedAt, UpdatedAt time.Time
	ReviewDecision      string // APPROVED | CHANGES_REQUESTED | REVIEW_REQUIRED | ""
	CIState             string // SUCCESS | FAILURE | ERROR | PENDING | EXPECTED | "" (no checks)
	RequestedReviewers  []string
	Reviews             []PRReview
	Threads             []PRThreadSummary
	Files               []string // changed paths; only read by ListPRs withFiles
}

// PRCheck is one CI check of a pull request.
type PRCheck struct {
	Name, State, Workflow, Link string
	RunID                       int64 // parsed from .../actions/runs/<id>/...; 0 for non-Actions checks
}

// Comment is one human or bot comment.
type Comment struct {
	Author    string
	IsBot     bool
	Body      string
	CreatedAt time.Time
}

// Thread is one inline review thread.
type Thread struct {
	Path     string
	Line     int
	DiffHunk string
	Resolved bool
	Outdated bool
	Comments []Comment
}

// ReviewSummary is a submitted review with its body.
type ReviewSummary struct {
	Comment
	State string
}

// PRCommit is one commit of a pull request.
type PRCommit struct {
	OID, Message string
	CommittedAt  time.Time
}

// PRFeedback is everything reviewers said on a pull request.
type PRFeedback struct {
	Title, Body  string // the PR's title and description
	Author       string // the PR's author login
	Reviews      []ReviewSummary
	Threads      []Thread
	Conversation []Comment
	Commits      []PRCommit
}
