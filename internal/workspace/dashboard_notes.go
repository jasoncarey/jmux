package workspace

import (
	"errors"
	"os"
	"os/exec"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func (d *dashboard) notePath() string {
	path := d.current().path
	switch d.list {
	case projectsList:
		return d.trees[path].path
	case agentsList:
		return d.agentTrees[path].path
	}
	return ""
}

type notesClosed struct{ err error }

func (d *dashboard) editNotes() tea.Cmd {
	path := d.notePath()
	if path == "" {
		d.notice = "Select a Git worktree to edit notes"
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		d.notice = err.Error()
		return nil
	}
	cmd := exec.Command(exe, "notes")
	cmd.Dir = path
	var stderr strings.Builder
	cmd.Stderr = &stderr
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		if err != nil && stderr.Len() > 0 {
			err = errors.New(strings.TrimSpace(stderr.String()))
		}
		return notesClosed{err}
	})
}

func (d *dashboard) projectNotes(w int) projectCard {
	card := projectCard{width: w - 2}
	switch {
	case d.preview.notesErr != nil:
		card.line(rose, "Notes unavailable")
	case d.preview.notes != "":
		if d.preview.notesWidth != w {
			d.preview.notesLines = strings.Split(ansi.Wrap(cleanBody(d.preview.notes), w-4, ""), "\n")
			d.preview.notesWidth = w
		}
		card.lines = d.preview.notesLines
	case d.notePath() == "":
		card.line(label, "Select a Git worktree")
	case d.inspecting && d.preview.generation == 0:
		card.line(label, "Loading…")
	default:
		card.line(label, "Ctrl-E to add notes")
	}
	return card
}
