//go:build !unix

package prclaude

import "os/exec"

// ownProcessGroup is a no-op where process groups are not available:
// cancellation kills claude only.
func ownProcessGroup(*exec.Cmd) {}
