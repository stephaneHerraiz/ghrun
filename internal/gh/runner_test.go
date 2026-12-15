package gh

import (
	"errors"
	"strings"
	"testing"
)

func TestDescribeArgsHidesGraphQLQuery(t *testing.T) {
	got := describeArgs([]string{"api", "graphql", "-f", "query=query{repository{pullRequests{nodes{number}}}}", "-F", "owner=o"})
	if got != "api graphql" {
		t.Fatalf("got %q", got)
	}
	if got := describeArgs([]string{"pr", "checks", "5", "-R", "o/r"}); got != "pr checks 5 -R o/r" {
		t.Fatalf("got %q", got)
	}
}

func TestGraphQLErrorNamesTheOperation(t *testing.T) {
	f := (&fakeRunner{}).push("", errors.New("gh api graphql: exit status 1: Could not resolve to a Repository"))
	_, _, err := NewClient(f).ListPRs(RepoRef{"o", "r"}, prsSince, false)
	if err == nil {
		t.Fatal("want an error")
	}
	if !strings.HasPrefix(err.Error(), "ListPRs: ") || strings.Contains(err.Error(), "pullRequests") {
		t.Fatalf("error %q", err)
	}
}
