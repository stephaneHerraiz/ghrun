package ui

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

// cleanText makes text that came from GitHub safe to print in the terminal:
// it strips ANSI escape sequences and drops every control character but
// newlines; tabs become spaces. A PR title or comment body could otherwise
// recolour the screen, retitle the terminal or worse.
func cleanText(s string) string {
	s = ansi.Strip(s)
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n':
			return r
		case r == '\t':
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, s)
}

// cleanLine is cleanText for single-line cells: newlines become spaces.
func cleanLine(s string) string {
	return strings.ReplaceAll(cleanText(s), "\n", " ")
}

// fitLine is cleanLine cut to w cells with an ellipsis; w <= 0 (width not
// known yet) leaves it whole.
func fitLine(s string, w int) string {
	s = cleanLine(s)
	if w > 0 {
		s = ansi.Truncate(s, w, "…")
	}
	return s
}
