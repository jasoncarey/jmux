package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/jasoncarey/jmux/internal/command"
	"github.com/jasoncarey/jmux/internal/diagnostic"
)

type pullRequest struct {
	Number                                                            int
	Title, Body, HeadRefName, HeadRefOID, BaseRefName, ReviewDecision string
	IsDraft                                                           bool
	Author                                                            struct{ Login string }
}

type pullList struct {
	work  entry
	items []pullRequest
	index int
	hint  string
	busy  bool
}

type createPRMsg struct{ err error }

func createPR(e entry) tea.Cmd {
	cmd := exec.Command("gh", "pr", "create")
	cmd.Dir = e.path
	return tea.ExecProcess(cmd, func(err error) tea.Msg { return createPRMsg{err} })
}

type pullMsg struct {
	owner *pullList
	items []pullRequest
	path  string
	err   error
}

func (p *pullList) list() tea.Cmd {
	p.busy = true
	p.hint = "Loading open pull requests…"
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		data, err := command.LimitedOutputIn(ctx, p.work.path, 4<<20, "gh", "pr", "list", "--limit", "50", "--json",
			"number,title,body,author,headRefName,headRefOid,baseRefName,isDraft,reviewDecision")
		msg := pullMsg{owner: p, err: err}
		if err == nil {
			msg.err = json.Unmarshal([]byte(data), &msg.items)
		}
		return msg
	}
}

func (p *pullList) key(key string) tea.Cmd {
	if p.busy {
		return nil
	}
	switch key {
	case "up", "ctrl+k":
		p.index = max(0, p.index-1)
	case "down", "ctrl+j":
		p.index = max(0, min(len(p.items)-1, p.index+1))
	case "ctrl+g":
		return p.list()
	case "ctrl+n":
		return p.run("gh", "pr", "create")
	case "enter", "ctrl+w":
		if len(p.items) == 0 {
			return nil
		}
		pr := p.items[p.index]
		if key == "enter" {
			return p.run("nvim", "-c", fmt.Sprintf("CodeDiff pr %d", pr.Number))
		}
		p.hint = fmt.Sprintf("Fetching #%d into a detached worktree…", pr.Number)
		p.busy = true
		root := p.work.root
		return func() tea.Msg {
			path, err := pullTree(root, pr)
			return pullMsg{owner: p, path: path, err: err}
		}
	}
	return nil
}

func (p *pullList) run(name string, args ...string) tea.Cmd {
	cmd := exec.Command(name, args...)
	cmd.Dir = p.work.path
	return tea.ExecProcess(cmd, func(err error) tea.Msg { return pullMsg{owner: p, err: err} })
}

func pullTree(root string, pr pullRequest) (string, error) {
	label := fmt.Sprintf("pr-%d", pr.Number)
	path, err := newTreePath(root, label)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	ref := fmt.Sprintf("refs/pull/%d/head", pr.Number)
	if _, err = command.OutputContext(ctx, "git", "-C", root, "fetch", "--no-tags", "--quiet", "origin", ref); err != nil {
		return "", err
	}
	oid, err := command.OutputContext(ctx, "git", "-C", root, "rev-parse", "--verify", "FETCH_HEAD^{commit}")
	if err != nil {
		return "", err
	}
	if oid != pr.HeadRefOID {
		return "", errors.New("origin PR head differs from GitHub · refresh before pulling")
	}
	if err = os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return "", err
	}
	_, err = command.OutputContext(ctx, "git", "-C", root, "worktree", "add", "--detach", path, oid)
	return path, err
}

func (o *overview) pulled(msg pullMsg) tea.Cmd {
	p := o.pulls
	if p == nil || p != msg.owner {
		return nil
	}
	diagnostic.Record("pull_request.result", time.Time{}, msg.err)
	p.busy = false
	p.hint = ""
	if msg.err != nil {
		p.hint = msg.err.Error()
		return nil
	}
	if msg.path != "" {
		o.pulls = nil
		o.pinsOnly = false
		o.query = ""
		if err := o.load(); err != nil {
			o.message = err.Error()
			return nil
		}
		for j, e := range o.rows {
			if e.path == canonical(msg.path) {
				o.index = j
				break
			}
		}
		o.message = "Detached checkout ready · " + msg.path
		return o.inspect(true)
	}
	if msg.items != nil {
		p.items = msg.items
		p.index = 0
	}
	return nil
}

func cleanBody(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = clean(line)
	}
	return strings.Join(lines, "\n")
}

func (p *pullList) view(w, h int) string {
	lines := []string{paint(w, blue, sidebar, "  ▰ jmux    Pull requests   /   "+p.work.group()+"   ·   "+p.work.branch)}
	n := max(2, (h-4)/2)
	start := max(0, p.index-n+1)
	for i, pr := range p.items[start:min(start+n, len(p.items))] {
		bg, fg := base, ink
		if start+i == p.index {
			bg, fg = selected, bright
		}
		state := pr.ReviewDecision
		if pr.IsDraft {
			state = "Draft"
		}
		lines = append(lines, paint(w, fg, bg, fmt.Sprintf("  #%-6d %-15s  %s   %s", pr.Number, pr.Author.Login, pr.Title, state)))
	}
	if len(p.items) > 0 {
		pr := p.items[p.index]
		lines = append(lines, paint(w, rule, base, strings.Repeat("─", w)), paint(w, cyan, base, "  "+pr.HeadRefName+"  →  "+pr.BaseRefName))
		if h >= 18 {
			lines = append(lines, paint(w, bright, base, "  "+pr.Title), paint(w, ink, base, ""))
		}
		for line := range strings.SplitSeq(ansi.Wordwrap(cleanBody(pr.Body), w-4, ""), "\n") {
			if len(lines) >= h-2 {
				break
			}
			lines = append(lines, paint(w, ink, base, "  "+line))
		}
	} else if !p.busy && p.hint == "" {
		lines = append(lines, paint(w, muted, base, "  No open pull requests"))
	}
	for len(lines) < h-2 {
		lines = append(lines, paint(w, ink, base, ""))
	}
	lines = append(lines, paint(w, gold, base, "  "+p.hint), paint(w, muted, sidebar, "  q / Esc back    j/k select    ↵ CodeDiff (:qa to exit)    ^W pull    ^N create    ^G refresh"))
	return strings.Join(lines, "\n")
}
