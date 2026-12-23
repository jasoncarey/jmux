package workspace

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/jasoncarey/jmux/internal/attention"
	"github.com/jasoncarey/jmux/internal/store"
	"github.com/jasoncarey/jmux/internal/tmux"
)

type questionPicker struct {
	roots, shown []string
	query        string
	index        int
}

func (d *dashboard) chooseQuestionProject() {
	pins, err := pinnedPaths()
	if err != nil {
		d.notice = err.Error()
		return
	}
	// The popup starts in the original pane, which may be deep in a linked checkout.
	cwd, _ := os.Getwd()
	root, _ := mainTree(cwd)
	paths := append([]string{root, d.agentTrees[d.current().path].root}, pins...)
	paths = slices.DeleteFunc(paths, func(path string) bool { return path == "" })
	trees := worktrees(paths)
	q := &questionPicker{}
	for _, path := range paths {
		base := trees[canonical(path)].root
		if base != "" && trees[base].path != "" && !slices.Contains(q.roots, base) {
			q.roots = append(q.roots, base)
		}
	}
	if len(q.roots) == 0 {
		d.notice = "Pin a project with a base checkout in Projects first"
		return
	}
	q.filter("")
	d.ask = q
}

func (q *questionPicker) filter(query string) {
	q.query, q.index = query, 0
	q.shown = nil
	for _, path := range q.roots {
		if matches(query, shortDir(path)) {
			q.shown = append(q.shown, path)
		}
	}
}

func (d *dashboard) questionKey(k tea.KeyPressMsg) tea.Cmd {
	q := d.ask
	switch k.String() {
	case "esc":
		d.ask = nil
	case "ctrl+j":
		if q.index+1 < len(q.shown) {
			q.index++
		}
	case "ctrl+k":
		q.index = max(0, q.index-1)
	case "ctrl+u":
		q.filter("")
	case "backspace":
		q.filter(back(q.query))
	case "enter":
		if len(q.shown) == 0 {
			return nil
		}
		cmd, err := d.startQuestion(q.shown[q.index])
		if err != nil {
			d.notice = err.Error()
			return nil
		}
		d.ask = nil
		d.active().query = ""
		d.reading = false
		return cmd
	default:
		if k.Text != "" {
			q.filter(q.query + k.Text)
		}
	}
	return nil
}

func (d *dashboard) questionView() tea.View {
	q := d.ask
	width := min(d.width-4, 76)
	visible := min(len(q.roots), 10, d.height-11)
	lines := []string{tint(width, mauve, " Ask Claude  ·  base checkout"), "", tint(width, sky, " Project   "+q.query+"▏"), ""}
	start := max(0, q.index-visible+1)
	for i := start; i < start+visible; i++ {
		line := ""
		switch {
		case len(q.shown) == 0 && i == 0:
			line = tint(width, label, "   No matches")
		case i < len(q.shown):
			path := q.shown[i]
			prefix, color := "   ", bodyText
			if i == q.index {
				prefix, color = " ▌ ", lavender
			}
			line = tint(width, color, prefix+filepath.Base(path)+"   ·   "+shortDir(path))
		}
		lines = append(lines, line)
	}
	hint := tint(width, peach, " enter chat   ctrl+j/k move   esc cancel")
	if d.notice != "" {
		hint = tint(width, red, " "+d.notice)
	}
	lines = append(lines, "", hint)
	box := dashboardBox(lines, width+2, len(lines)+2, lavender)
	left, top := (d.width-width-2)/2, (d.height-len(box))/2
	screen := make([]string, d.height)
	for i := range screen {
		screen[i] = tint(d.width, label, "")
		if i >= top && i < top+len(box) {
			screen[i] = tint(left, label, "") + box[i-top] + tint(d.width-left-width-2, label, "")
		}
	}
	view := tea.NewView(strings.Join(screen, "\n"))
	view.AltScreen = true
	return view
}

func (d *dashboard) startQuestion(path string) (tea.Cmd, error) {
	if _, err := exec.LookPath("claude"); err != nil {
		return nil, err
	}
	if tree := worktrees([]string{path})[path]; tree.root != path {
		return nil, errors.New("base checkout unavailable")
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	name := "ask-" + store.NewID()[:8]
	args := []string{"new-session", "-d", "-s", name, "-n", "Claude", "-P", "-F", "#{session_id} #{pane_id}", "-c", path, "-e", "JMUX_STATE_DIR=" + d.db.Root}
	if dir, ok := os.LookupEnv("CLAUDE_CONFIG_DIR"); ok {
		args = append(args, "-e", "CLAUDE_CONFIG_DIR="+dir)
	}
	const instruction = "Answer questions about this checkout. Investigate and report only. Do not edit files or change external systems."
	out, err := tmux.Output(append(args, exe, "run", "claude", "--append-system-prompt", instruction)...)
	if err != nil {
		return nil, err
	}
	session, pane, ok := strings.Cut(out, " ")
	if !ok {
		return nil, errors.New("missing question pane")
	}
	err = tmux.Run("set-option", "-p", "-t", pane, "@jmux_role", "question", ";",
		"bind-key", "-T", "jmux-question", "Escape", "if-shell", "-F", "#{==:#{client_pid},#{@jmux_popup}}", "detach-client", "send-keys Escape", ";",
		"set-option", "-t", session, "key-table", "jmux-question", ";",
		"set-option", "-t", session, "status", "on", ";",
		"set-option", "-t", session, "status-style", "bg=default", ";",
		"set-option", "-t", session, "status-format[0]", "#[fg=#cba6f7,bold]  Claude  #[fg=#cdd6f4]#{b:session_path}   #[fg=#fab387]esc #[fg=#a6adc8]hide question")
	if err != nil {
		_ = tmux.Run("kill-pane", "-t", pane)
		return nil, err
	}
	return attachQuestion(session, pane)
}

type questionClosed struct {
	pane string
	err  error
}

// Borrow the dashboard popup's terminal for a second client on the same server.
// Detaching this client returns control to Bubble Tea while Claude keeps running.
func attachQuestion(session, pane string) (tea.Cmd, error) {
	socket, err := tmux.Output("display-message", "-p", "#{socket_path}")
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("tmux", "-S", socket, "attach-session", "-E", "-t", session, ";", "set-option", "-F", "-t", session, "@jmux_popup", "#{client_pid}")
	cmd.Env = slices.DeleteFunc(os.Environ(), func(s string) bool { return strings.HasPrefix(s, "TMUX=") || strings.HasPrefix(s, "TMUX_PANE=") })
	return tea.ExecProcess(cmd, func(err error) tea.Msg { return questionClosed{pane, err} }), nil
}

func (d *dashboard) closeQuestion(run attention.Run) tea.Cmd {
	s, err := attention.Peek(d.db)
	if err != nil {
		d.notice = err.Error()
		return nil
	}
	p := s.Panes[run.Pane]
	if !p.Question || p.Attached || !slices.ContainsFunc(s.Runs, func(r attention.Run) bool { return r.ID == run.ID && r.Pane == run.Pane }) {
		d.notice = "Question changed or attached · refresh and retry"
		return nil
	}
	return d.afterQuestion(questionClosed{err: tmux.Run("kill-pane", "-t", run.Pane)})
}

func (d *dashboard) afterQuestion(msg questionClosed) tea.Cmd {
	s, err := attention.Peek(d.db)
	if err != nil {
		d.notice = err.Error()
		return nil
	}
	if msg.err != nil {
		d.notice = "Question · " + msg.err.Error()
	}
	d.live = s
	if d.list == agentsList {
		d.refreshAgentTrees()
		keep := ""
		for _, r := range s.Runs {
			if r.Pane == msg.pane {
				keep = r.ID
				break
			}
		}
		d.filter(keep)
	}
	return d.inspect(true)
}
