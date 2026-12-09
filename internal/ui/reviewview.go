package ui

import (
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
)

// reviewview is a scrollable view of a stored Claude review (same pattern as
// logs).
type reviewview struct {
	path    string
	content string
	errText string
	loading bool
	vp      viewport.Model
	ready   bool
}

func newReviewView(path string) (*reviewview, tea.Cmd) {
	return &reviewview{path: path, loading: true}, loadReviewCmd(path)
}

func (r *reviewview) Title() string { return "Claude review" }

func (r *reviewview) Update(msg tea.Msg) (Screen, tea.Cmd) {
	switch m := msg.(type) {
	case reviewLoadedMsg:
		if m.path != r.path {
			return r, nil
		}
		r.loading = false
		if m.err != nil {
			r.errText = m.err.Error()
			return r, nil
		}
		// Claude's output quotes the PR (code, comments): clean it like any
		// GitHub text.
		r.content = cleanText(m.text)
		if r.ready {
			r.vp.SetContent(r.content)
		}
		return r, nil
	case tea.WindowSizeMsg:
		if !r.ready {
			r.vp = viewport.New(m.Width, max(3, m.Height-6))
			r.ready = true
		} else {
			r.vp.Width = m.Width
			r.vp.Height = max(3, m.Height-6)
		}
		r.vp.SetContent(r.content)
		return r, nil
	case tea.KeyMsg, tea.MouseMsg:
		var cmd tea.Cmd
		r.vp, cmd = r.vp.Update(msg)
		return r, cmd
	}
	return r, nil
}

func (r *reviewview) View() string {
	if r.loading {
		return "Loading review…"
	}
	if r.errText != "" {
		return errStyle.Render("⚠ " + r.errText)
	}
	if !r.ready {
		return r.content
	}
	return r.vp.View()
}
