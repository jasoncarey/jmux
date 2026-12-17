package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/jasoncarey/jmux/internal/attention"
	"github.com/jasoncarey/jmux/internal/cleanup"
	"github.com/jasoncarey/jmux/internal/diagnostic"
	"github.com/jasoncarey/jmux/internal/tmux"
)

type agentInput struct {
	pane, role, guard string
	blocked           error
	pending           strings.Builder
	wake              chan struct{}
	lastSend          time.Time
	view              tea.View
}

type flushAgent struct{ owner *agentInput }

type agentFrame struct {
	owner  *agentInput
	screen string
	err    error
}

func (o *overview) focusAgent(review bool) tea.Cmd {
	e := o.selectedEntry()
	if e.root == "" || (review && e.session == "") {
		o.message = "Select a workspace with an implementer first"
		return nil
	}
	role := "implement"
	if review {
		role = "reviewer"
	}
	a := &agentInput{role: role, wake: make(chan struct{}, 1)}
	o.direct = a
	o.stop()
	o.generation++
	o.loading = false
	if o.focus != focusSidebar {
		o.setFocus(focusOutput)
	}
	start := time.Now()
	err := o.connectAgent(e, a)
	diagnostic.Record("agent.focus", start, err, "role", role, "pane", a.pane)
	if err != nil {
		a.blocked = err
		return nil
	}
	o.reviewer = review
	o.detail.agentPane, o.detail.reviewing, o.detail.screen = a.pane, review, ""
	return tea.Batch(a.frame, o.inspect(false))
}

func (o *overview) connectAgent(e entry, a *agentInput) error {
	if os.Getenv("JMUX_WORKTREE") != "" {
		return errors.New("workspace adapter controls agent launch")
	}
	lock, err := lockViews(o.db.Root)
	if err != nil {
		return err
	}
	defer cleanup.Close(lock)
	if e.session == "" {
		// Another client may have opened this checkout since the picker loaded.
		if err = o.load(); err != nil {
			return err
		}
		o.restoreSelection(e)
		for _, row := range o.all {
			if row.path == e.path && row.session != "" {
				e.session = row.session
				break
			}
		}
		if e.session == "" {
			if err = newDesk(e, "", o.agent, o.client, true); err != nil {
				return err
			}
			if err = o.load(); err != nil {
				return err
			}
		}
		for i, row := range o.rows {
			if row.path == e.path && row.session != "" && row.note.ID == e.note.ID {
				o.index = i
				break
			}
		}
		current := o.selectedEntry()
		if current.path != e.path || current.session == "" || current.note.ID != e.note.ID {
			return errors.New("refresh to find the new workspace")
		}
		e = current
	}
	session, implementer, err := deskIdentity(e)
	if err != nil {
		return err
	}
	layout, err := deskPanes(session)
	if err != nil {
		return err
	}
	a.pane = layout.ids[a.role]
	if a.pane == "" && a.role == "reviewer" && layout.ids["implement"] != "" {
		a.pane, err = startReviewer(e.path, otherAgent(implementer), "new-window", "-d", "-t", session+":", "-n", "Review")
		if err != nil {
			return err
		}
	}
	if a.pane == "" {
		return errors.New("agent pane closed")
	}
	for range 20 {
		s, err := attention.Peek(o.db)
		if err != nil {
			return err
		}
		for _, r := range s.Runs {
			if r.Command != "" || r.Pane != a.pane || s.Panes[r.Pane].Name != e.session {
				continue
			}
			var pid int
			if err := o.db.QueryRow("SELECT pid FROM runs WHERE id=?", r.ID).Scan(&pid); err != nil {
				return err
			}
			a.guard = fmt.Sprintf("#{==:#{session_id}/#{pane_pid}/#{@jmux_role}/#{pane_dead}/#{pane_in_mode}/#{?synchronize-panes,1,0},%s/%d/%s/0/0/0}", session, pid, a.role)
			o.updateRuns(s)
			return nil
		}
		time.Sleep(30 * time.Millisecond)
	}
	return errors.New("agent registration unavailable")
}

func (a *agentInput) poll() tea.Cmd {
	delay := 120 * time.Millisecond
	if time.Since(a.lastSend) < 60*time.Millisecond {
		delay = 20 * time.Millisecond
	}
	return func() tea.Msg {
		select {
		case <-a.wake:
		case <-time.After(delay):
		}
		return a.frame()
	}
}

func (a *agentInput) frame() tea.Msg {
	data, err := tmux.Output("if-shell", "-F", "-t", a.pane, a.guard,
		"display-message -p -t "+a.pane+" '#{cursor_x} #{cursor_y} #{cursor_flag} #{pane_width}' ; capture-pane -p -t "+a.pane,
		"display-message -p blocked")
	head, body, _ := strings.Cut(data, "\n")
	var x, y, visible, width int
	if _, parse := fmt.Sscan(head, &x, &y, &visible, &width); err != nil || parse != nil {
		return agentFrame{owner: a, err: errors.New("pane unavailable")}
	}
	return agentFrame{owner: a, screen: agentScreen(body, width, x, y, visible != 0)}
}

func agentScreen(body string, width, x, y int, visible bool) string {
	var screen strings.Builder
	wrapped := false
	for i, line := range strings.Split(cleanBody(ansi.Strip(body)), "\n") {
		if i > 0 && !wrapped {
			screen.WriteByte('\n')
		}
		cols := ansi.StringWidth(line)
		wrapped = cols == width && !promptRule(line)
		if visible && i == y && x >= 0 && x <= width {
			line = ansi.Cut(line, 0, x) + strings.Repeat(" ", max(0, x-cols)) + "▏" + ansi.TruncateLeft(line, x, "")
		}
		screen.WriteString(line)
	}
	return strings.TrimSpace(screen.String())
}

var agentKeys = map[string]string{
	"enter": "Enter", "tab": "Tab", "backspace": "BSpace", "delete": "DC",
	"up": "Up", "down": "Down", "left": "Left", "right": "Right",
	"home": "Home", "end": "End", "pgup": "PageUp", "pgdown": "PageDown",
	"space": "Space", "shift+tab": "BTab", "ctrl+]": "Escape",
}

func (a *agentInput) key(k tea.KeyPressMsg) tea.Cmd {
	if a.blocked != nil {
		return nil
	}
	if k.Text != "" {
		first := a.pending.Len() == 0
		for _, b := range []byte(k.Text) {
			fmt.Fprintf(&a.pending, " %02x", b)
		}
		if first {
			return tea.Tick(time.Millisecond, func(time.Time) tea.Msg { return flushAgent{a} })
		}
		return nil
	}
	key, ok := agentKeys[k.String()]
	if !ok {
		key = k.String()
		if len(key) != 6 || !strings.HasPrefix(key, "ctrl+") || key[5] < 'a' || key[5] > 'z' {
			return nil
		}
		key = "C-" + key[5:]
	}
	a.flush()
	if a.blocked == nil {
		a.send("send-keys -t " + a.pane + " " + key)
	}
	return nil
}

func (a *agentInput) flush() {
	if a.blocked == nil && a.pending.Len() > 0 {
		a.send("send-keys -t " + a.pane + " -H" + a.pending.String())
		a.pending.Reset()
	}
}

func cleanAgentPaste(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		switch r {
		case '\r', '\n':
			return '\n'
		case '\t':
			return r
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
}

func (a *agentInput) paste(text string) {
	a.flush()
	text = cleanAgentPaste(text)
	if a.blocked != nil || text == "" {
		return
	}
	id, err := loadText(text)
	if err != nil {
		a.blocked = errors.New("could not load paste buffer")
		return
	}
	action := "paste-buffer -p -r -d -b " + id + " -t " + a.pane
	if strings.ContainsAny(text, "\n\t") {
		// tmux -p silently sends ordinary keystrokes if the pane hasn't enabled bracketed paste.
		action = "if-shell -F -t " + a.pane + " '#{bracket_paste_flag}' { " + action + " } { display-message -p unbracketed }"
	}
	a.send(action)
	if a.blocked != nil {
		_ = tmux.Run("delete-buffer", "-b", id)
	}
}

// Keep input off argv and evaluate the target guard in the tmux server immediately
// before delivery. Only hex bytes, fixed key names and generated IDs enter the script.
func (a *agentInput) send(action string) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "tmux", "source-file", "-")
	cmd.Stdin = strings.NewReader(fmt.Sprintf("if-shell -F -t %s '%s' { %s } { display-message -p blocked }\n", a.pane, a.guard, action))
	out, err := cmd.Output()
	if err != nil || len(out) != 0 {
		a.blocked = errors.New("check agent pane or sync mode")
		if string(out) == "unbracketed\n" {
			a.blocked = errors.New("tabs and newlines require bracketed paste")
		}
		diagnostic.Record("agent.blocked", time.Time{}, a.blocked, "pane", a.pane)
		return
	}
	a.lastSend = time.Now()
	select {
	case a.wake <- struct{}{}:
	default:
	}
}
