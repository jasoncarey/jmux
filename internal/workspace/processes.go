package workspace

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/jasoncarey/jmux/internal/command"
	"github.com/jasoncarey/jmux/internal/diagnostic"
	"github.com/jasoncarey/jmux/internal/tmux"
)

type sessionPane struct {
	id, tty, label string
	root           int
	active         bool
}

func sessionPanes(session string) ([]sessionPane, error) {
	data, err := tmux.Output("list-panes", "-s", "-t", session, "-F", "#{pane_id}\t#{pane_tty}\t#{pane_pid}\t#{window_active}#{pane_active}\t#{window_name}\t#{@jmux_label}")
	if err != nil {
		return nil, err
	}
	var panes []sessionPane
	for line := range strings.SplitSeq(data, "\n") {
		f := strings.SplitN(line, "\t", 6)
		if len(f) != 6 || !strings.HasPrefix(f[1], "/dev/") {
			continue
		}
		pid, err := strconv.Atoi(f[2])
		if err != nil || pid <= 1 {
			continue
		}
		panes = append(panes, sessionPane{id: f[0], tty: strings.TrimPrefix(f[1], "/dev/"), root: pid, active: f[3] == "11", label: cmp.Or(f[5], f[4])})
	}
	return panes, nil
}

type processID struct {
	pane, tty, start, exe string
	pid, root             int
}

type paneProcess struct {
	processID
	label, cpu string
	rss        int
	active     bool
}

func sessionProcesses(session string) ([]paneProcess, error) {
	panes, err := sessionPanes(session)
	if err != nil || len(panes) == 0 {
		return nil, err
	}
	var terms []string
	for _, p := range panes {
		terms = append(terms, p.tty)
	}
	data, err := command.Output("ps", "-ww", "-t", strings.Join(terms, ","), "-o", "tty=,pid=,%cpu=,rss=,lstart=,comm=")
	if err != nil {
		return nil, err
	}
	return parseProcesses(panes, data), nil
}

func parseProcesses(panes []sessionPane, data string) []paneProcess {
	var rows []paneProcess
	for _, pane := range panes {
		for line := range strings.SplitSeq(data, "\n") {
			f := strings.Fields(line)
			if len(f) < 10 || f[0] != pane.tty {
				continue
			}
			pid, err := strconv.Atoi(f[1])
			if err != nil || pid <= 1 || pid == os.Getpid() {
				continue
			}
			rss, err := strconv.Atoi(f[3])
			if err != nil {
				continue
			}
			id := processID{pane: pane.id, tty: pane.tty, start: strings.Join(f[4:9], " "), exe: strings.Join(f[9:], " "), pid: pid, root: pane.root}
			rows = append(rows, paneProcess{processID: id, label: pane.label, cpu: f[2], rss: rss, active: pane.active})
		}
	}
	return rows
}

type processList struct {
	session, name, message string
	rows                   []paneProcess
	index                  int
	signal                 syscall.Signal
}

func openProcesses(target string) (*processList, error) {
	info, err := tmux.Output("display-message", "-p", "-t", target, "#{session_id}\t#{session_name}")
	if err != nil {
		return nil, err
	}
	id, name, ok := strings.Cut(info, "\t")
	if !ok || !strings.HasPrefix(id, "$") {
		return nil, errors.New("no live session")
	}
	p := &processList{session: id, name: name}
	p.refresh()
	return p, nil
}

func (p *processList) refresh() {
	if p.signal != 0 {
		return
	}
	var old processID
	if len(p.rows) > 0 {
		old = p.rows[p.index].processID
	}
	rows, err := sessionProcesses(p.session)
	if err != nil {
		p.message = err.Error()
	}
	p.rows = rows
	p.index = 0
	for i, r := range rows {
		if r.processID == old {
			p.index = i
			return
		}
		if r.active && r.pid == r.root {
			p.index = i
		}
	}
}

func (p *processList) stop() error {
	target := p.rows[p.index].processID
	rows, err := sessionProcesses(p.session)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(rows, func(r paneProcess) bool { return r.processID == target }) {
		return errors.New("process changed or exited · no signal sent")
	}
	err = syscall.Kill(target.pid, p.signal)
	diagnostic.Record("process.signal", time.Time{}, err, "target_pid", target.pid, "signal", int(p.signal))
	return err
}

func (p *processList) key(key string) bool {
	p.message = ""
	if p.signal != 0 {
		switch key {
		case "y":
			p.message = fmt.Sprintf("Signal sent to PID %d", p.rows[p.index].pid)
			if err := p.stop(); err != nil {
				p.message = err.Error()
			}
		case "esc", "n", "q":
		default:
			return false
		}
		p.signal = 0
		p.refresh()
		return false
	}
	switch key {
	case "q", "esc":
		return true
	case "r", "ctrl+g":
		p.refresh()
	case "up", "ctrl+k":
		p.index = max(0, p.index-1)
	case "down", "ctrl+j":
		p.index = max(0, min(len(p.rows)-1, p.index+1))
	case "x", "X":
		if len(p.rows) > 0 {
			p.signal = syscall.SIGTERM
			if key == "X" {
				p.signal = syscall.SIGKILL
			}
		}
	}
	return false
}

func (p *processList) view(w, h int) string {
	var rss int
	for _, r := range p.rows {
		rss += r.rss
	}
	lines := []string{paint(w, cyan, sidebar, fmt.Sprintf("  Processes   /   %s   ·   %d   ·   %.1f MiB RSS", p.name, len(p.rows), float64(rss)/1024))}
	labelWidth := min(29, w/3)
	nameWidth := w - labelWidth - 28
	header := paint(labelWidth, muted, surface, "  Pane") + paint(nameWidth, muted, surface, "Command") + paint(28, muted, surface, "    PID     CPU       MiB  ")
	if w < 62 {
		header = paint(w, muted, surface, "  PID       Command")
	}
	lines = append(lines, header)
	n := h - 5
	first := min(max(0, p.index-n/2), max(0, len(p.rows)-n))
	for i := range n {
		j := first + i
		if j >= len(p.rows) {
			lines = append(lines, paint(w, ink, base, ""))
			continue
		}
		r := p.rows[j]
		bg, fg, mark := base, ink, "  "
		if j == p.index {
			bg, fg, mark = selected, bright, "▌ "
		}
		cmd := filepath.Base(r.exe)
		if w < 62 {
			lines = append(lines, paint(w, fg, bg, fmt.Sprintf("%s%-9d %s", mark, r.pid, cmd)))
			continue
		}
		if r.pid != r.root {
			cmd = "└ " + cmd
		}
		lines = append(lines, paint(labelWidth, blue, bg, mark+r.label)+paint(nameWidth, fg, bg, cmd)+paint(28, ink, bg, fmt.Sprintf("%7d  %5s%%  %8.1f", r.pid, r.cpu, float64(r.rss)/1024)))
	}
	message := p.message
	detail, hint, color := "No running processes", "  j/k select   x stop   X force   r refresh   q close", cyan
	if len(p.rows) > 0 {
		r := p.rows[p.index]
		detail = fmt.Sprintf("%s   %s   ·   PID %d   ·   %s", r.pane, r.label, r.pid, filepath.Base(r.exe))
		if p.signal != 0 {
			action := "Stop"
			if p.signal == syscall.SIGKILL {
				action = "Force kill"
			}
			hint = fmt.Sprintf("  %s PID %d?   y yes   n cancel", action, r.pid)
			message = "Unsaved work may be lost."
			if r.pid == r.root {
				message += " Pane and child processes may close."
			}
			color = red
		}
	}
	lines = append(lines, paint(w, bright, surface, "  "+detail), paint(w, gold, base, "  "+message), paint(w, color, sidebar, hint))
	return strings.Join(lines, "\n")
}

func Processes(args []string) error {
	if len(args) != 1 || !strings.HasPrefix(args[0], "%") {
		return errors.New("missing session")
	}
	p, err := openProcesses(args[0])
	if err != nil {
		return err
	}
	o := &overview{processes: p, processOnly: true, width: 80, height: 24}
	_, err = tea.NewProgram(o, tea.WithColorProfile(colorprofile.TrueColor)).Run()
	return err
}
