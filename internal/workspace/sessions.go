package workspace

import (
	"cmp"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/jasoncarey/jmux/internal/tmux"
)

type sessionPicker struct {
	pickerList
	from    string
	closing bool
}

func PickSession() error {
	client, err := tmux.ClientName()
	if err != nil {
		return err
	}
	data, err := tmux.Output("display-message", "-p", "-c", client, "#{client_last_session}", ";",
		"list-sessions", "-F", "#{session_id}\t#{session_last_attached}\t#{session_name}\t#{session_path}")
	if err != nil {
		return err
	}
	m := &sessionPicker{from: os.Getenv("JMUX_CURRENT")}
	last, sessions, _ := strings.Cut(data, "\n")
	m.loadSessions(sessions, last)
	if _, err = tea.NewProgram(m, tea.WithColorProfile(colorprofile.TrueColor)).Run(); err != nil {
		return err
	}
	if m.selected == nil {
		return nil
	}
	if m.closing {
		return m.closeSession(client)
	}
	if m.selected.session == m.from {
		return nil
	}
	return tmux.Run("switch-client", "-c", client, "-t", m.selected.session)
}

func (m *sessionPicker) closeSession(client string) error {
	target := m.selected
	if target.session == m.from {
		if len(m.all) == 1 {
			return fmt.Errorf("cannot close the only session from the picker")
		}
		if err := tmux.Run("switch-client", "-c", client, "-t", m.all[0].session); err != nil {
			return err
		}
	}
	node := sideNode{item: *target, sessionID: target.session}
	node.session = target.name
	if err := node.checkSession(false); err != nil {
		return err
	}
	return tmux.Run("kill-session", "-t", node.sessionID)
}

func (m *sessionPicker) loadSessions(data, last string) {
	var paths []string
	attached := map[string]int64{}
	for line := range strings.SplitSeq(data, "\n") {
		fields := strings.SplitN(line, "\t", 4)
		if len(fields) != 4 {
			continue
		}
		attached[fields[0]], _ = strconv.ParseInt(fields[1], 10, 64)
		path := canonical(fields[3])
		paths = append(paths, path)
		m.all = append(m.all, item{session: fields[0], name: fields[2], path: path})
	}
	trees := worktrees(paths)
	for i, row := range m.all {
		m.all[i].branch = trees[row.path].branch
	}
	rank := func(row item) int {
		switch {
		case row.session == m.from:
			return 2
		case row.name == last:
			return 0
		}
		return 1
	}
	slices.SortStableFunc(m.all, func(a, b item) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(attached[b.session], attached[a.session]))
	})
	m.filter()
}

func (m *sessionPicker) Init() tea.Cmd { return nil }

func (m *sessionPicker) visible() (int, int) {
	height := max(1, m.height-4)
	start := max(0, m.index-height+1)
	return start, min(len(m.filtered), start+height)
}

const (
	sessionActions = "  Enter Switch  Ctrl-x Close  ↑ ↓ Move  Esc Back"
	closeActions   = "  Stop all panes, keep worktree    y Close    n Cancel"
)

func (m *sessionPicker) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch k := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = k.Width, k.Height
	case tea.KeyPressMsg:
		if m.closing {
			switch k.String() {
			case "y":
				m.selected = m.current()
				return m, tea.Quit
			case "esc", "n", "ctrl+c":
				m.closing = false
			}
			return m, nil
		}
		if k.String() == "ctrl+x" {
			m.closing = len(m.all) > 1 && m.current() != nil
			return m, nil
		}
		return m, m.navigate(k)
	case tea.PasteMsg:
		if m.closing {
			return m, nil
		}
		m.query += clean(k.Content)
		m.filter()
	case tea.MouseWheelMsg:
		if m.closing {
			return m, nil
		}
		if k.Button == tea.MouseWheelUp {
			m.index = max(0, m.index-1)
		} else if k.Button == tea.MouseWheelDown && m.index+1 < len(m.filtered) {
			m.index++
		}
	case tea.MouseClickMsg:
		hit := func(line, action string) bool {
			start := strings.Index(line, action)
			return k.Button == tea.MouseLeft && k.Y == m.height-1 && k.X >= start && k.X < start+len(action)
		}
		if m.closing {
			if hit(closeActions, "y Close") {
				m.selected = m.current()
				return m, tea.Quit
			}
			if hit(closeActions, "n Cancel") {
				m.closing = false
			}
			return m, nil
		}
		if hit(sessionActions, "Ctrl-x Close") {
			m.closing = len(m.all) > 1 && m.current() != nil
			return m, nil
		}
		start, end := m.visible()
		if i := start + k.Y - 2; k.Button == tea.MouseLeft && i >= start && i < end {
			m.selected = &m.filtered[i]
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m *sessionPicker) View() tea.View {
	w := max(1, m.width)
	query := ansi.TruncateLeft(m.query, max(0, ansi.StringWidth(m.query)-w+16), "…")
	line := paint(w, cyan, sidebar, "  Sessions   "+query+"▏")
	if query == "" && w >= 42 {
		line = paint(14, cyan, sidebar, "  Sessions   ▏") + paint(w-14, muted, sidebar, "Search by name or branch")
	}
	border := paint(w, rule, sidebar, "  "+strings.Repeat("─", max(0, w-4)))
	lines := []string{line, border}
	start, end := m.visible()
	if end == 0 {
		lines = append(lines, paint(w, muted, sidebar, "  No matches · Ctrl-u clears search"))
	}
	for i := start; i < end; i++ {
		row := m.filtered[i]
		bg, fg, left, right := sidebar, ink, " ", " "
		if i == m.index {
			bg, fg, left, right = selected, bright, "◖", "◗"
		}
		mark := "  "
		if row.session == m.from {
			mark = "● "
		}
		branch := min(w/2, ansi.StringWidth(row.branch)+3)
		lines = append(lines, paint(2, bg, sidebar, " "+left)+paint(3, cyan, bg, " "+mark)+
			paint(w-7-branch, fg, bg, row.name)+paint(branch, muted, bg, "  "+row.branch)+paint(2, bg, sidebar, right))
	}
	for len(lines) < m.height-2 {
		lines = append(lines, paint(w, ink, sidebar, ""))
	}
	hint := fmt.Sprintf("%s  %d/%d", sessionActions, min(m.index+1, end), len(m.filtered))
	if len(m.all) == 1 {
		hint = "  Only session    Esc Back"
	}
	if m.closing {
		lines[0] = paint(w, red, sidebar, "  Close "+m.current().name+"?")
		hint = closeActions
	}
	lines = append(lines, border, paint(w, muted, sidebar, hint))
	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	return v
}
