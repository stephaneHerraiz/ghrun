package gh

import (
	"fmt"
	"strings"

	"github.com/cli/go-gh/v2"
)

// Runner abstracts invoking the gh CLI, for testability.
type Runner interface {
	Exec(args ...string) ([]byte, error)
}

type ghRunner struct{}

// NewGHRunner returns a Runner backed by the official go-gh library.
func NewGHRunner() Runner { return ghRunner{} }

func (ghRunner) Exec(args ...string) ([]byte, error) {
	stdout, stderr, err := gh.Exec(args...)
	if err != nil {
		// stdout is kept: gh pr checks prints its JSON even when exiting 8 (pending).
		return stdout.Bytes(), fmt.Errorf("gh %s: %w: %s", describeArgs(args), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// describeArgs renders argv for an error message. A GraphQL call is named
// only: its query is a page long and would bury the reason in the footer.
func describeArgs(args []string) string {
	if len(args) >= 2 && args[0] == "api" && args[1] == "graphql" {
		return "api graphql"
	}
	return strings.Join(args, " ")
}
