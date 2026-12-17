package workspace

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/jasoncarey/jmux/internal/attention"
	"github.com/jasoncarey/jmux/internal/command"
	"github.com/jasoncarey/jmux/internal/store"
	"github.com/jasoncarey/jmux/internal/tmux"
)

type draft struct {
	text    string
	targets []attention.Run
	index   int
}

func loadDraft(e entry) (*draft, error) {
	d := &draft{}
	for _, r := range e.runs {
		if r.Command == "" && r.State != "permission" {
			d.targets = append(d.targets, r)
		}
	}
	if len(d.targets) == 0 {
		return nil, errors.New("no agent available in this workspace")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	text, err := command.LimitedOutput(ctx, 16<<10, "tmux", "save-buffer", "-")
	if err != nil {
		return nil, err
	}
	text = strings.TrimSpace(strings.ToValidUTF8(ansi.Strip(text), "�"))
	if text == "" {
		return nil, errors.New("copy terminal output in tmux first")
	}
	d.text = "Terminal output: " + clean(strings.ReplaceAll(text, "\n", "  /  "))
	return d, nil
}

func (d *draft) lines(w int) []string {
	return strings.Split(ansi.Hardwrap(d.text, w-4, true), "\n")
}

func (d *draft) view(w, h int) string {
	r := d.targets[d.index]
	lines := []string{paint(w, blue, sidebar, "  ▰ jmux   /   Draft for "+r.Detail()+"   "+r.Pane)}
	text := d.lines(w)
	for _, s := range text[:min(h-2, len(text))] {
		lines = append(lines, paint(w, ink, base, "  "+s))
	}
	for len(lines) < h-1 {
		lines = append(lines, paint(w, ink, base, ""))
	}
	hint := "  h/l change agent   Enter paste without sending   Esc cancel"
	if len(text) > h-2 {
		hint = "  Selection too long · copy fewer lines or enlarge the terminal"
	}
	lines = append(lines, paint(w, cyan, sidebar, hint))
	return strings.Join(lines, "\n")
}

func (o *overview) draftKey(key string) tea.Cmd {
	d := o.draft
	switch key {
	case "esc", "q":
		o.draft = nil
	case "tab", "right", "left", "ctrl+h", "ctrl+l":
		d.index = (d.index + 1) % len(d.targets)
	case "enter":
		if len(d.lines(o.width)) <= o.height-2 {
			o.action = "draft"
			return tea.Quit
		}
	}
	return nil
}

func (d *draft) paste(db *store.DB, client, session string) error {
	r := d.targets[d.index]
	s, err := attention.Peek(db)
	if err != nil {
		return err
	}
	for _, live := range s.Runs {
		if live.ID != r.ID || live.Pane != r.Pane || live.State == "permission" || s.Panes[r.Pane].Name != session {
			continue
		}
		if err := pasteText(r.Pane, d.text); err != nil {
			return err
		}
		return tmux.Run("switch-client", "-c", client, "-t", r.Pane, ";", "select-pane", "-t", r.Pane)
	}
	return fmt.Errorf("agent in %s changed or needs approval", r.Pane)
}

func loadText(text string) (string, error) {
	id := store.NewID()
	cmd := exec.Command("tmux", "load-buffer", "-b", id, "-")
	cmd.Stdin = strings.NewReader(text)
	return id, cmd.Run()
}

func pasteText(pane, text string) error {
	id, err := loadText(text)
	if err != nil {
		return err
	}
	if err := tmux.Run("paste-buffer", "-p", "-d", "-b", id, "-t", pane); err != nil {
		return errors.Join(err, tmux.Run("delete-buffer", "-b", id))
	}
	return nil
}
