package workspace

import (
	"cmp"
	"fmt"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func (m *sideModel) inset() int {
	if m.width >= 36 {
		return 1
	}
	return 0
}

func (m *sideModel) bodyTop() int {
	if m.modal {
		return 2
	}
	if m.inDialog() {
		return 3
	}
	if m.height >= 22 {
		return 4
	}
	return 3
}

func (m *sideModel) body() int {
	if m.modal {
		return max(1, m.height-m.bodyTop()-4)
	}
	return max(1, m.height-m.bodyTop()-6)
}

// Drawing and mouse selection share the same row indexes. Gaps have no target.
func (m *sideModel) visibleRows() []int {
	rows, index := m.rows, m.index
	menu := m.inMenu()
	if menu {
		rows, index = m.menu.rows, m.menu.index
	}
	h := m.body()
	tree := !menu && m.query == ""
	lines := make([]int, 0, len(rows))
	cursor := 0
	for i, n := range rows {
		if tree && i > 0 && h >= 7 && n.folder() {
			lines = append(lines, -1)
		}
		if i == index {
			cursor = len(lines)
		}
		lines = append(lines, i)
	}
	above := h / 2
	if m.modal && tree && m.current().sessionRow() {
		// Leave room for the selected session's windows and panes.
		above = 1
	}
	start := min(max(0, cursor-above), max(0, len(lines)-h))
	if start > 0 && lines[start] < 0 && cursor < start+h-1 {
		start--
	}
	return lines[start:min(len(lines), start+h)]
}

func (m *sideModel) row(i int) string {
	n := m.rows[i]
	inset := m.inset()
	w := m.width - 2*inset
	bg, fg := sidebar, ink
	left, right := " ", " "
	if i == m.index {
		left, right, bg, fg = "◖", "◗", selected, bright
	}
	pad := 2
	mark, color := n.mark, n.color
	label, detail := n.label, n.detail
	if n.note.ID != "" && strings.HasPrefix(n.note.ID, "task-") && n.note.Title != "" {
		label = n.note.Title
		if n.job.Worker == "" {
			detail = ""
		}
	}
	if !n.leaf() {
		arrow := "⌄"
		if m.fold[n.key] {
			arrow = "›"
		}
		if n.folder() {
			pad, mark, fg = 0, arrow+" ▰", bright
		} else {
			if n.windowPane != "" {
				pad = 4
			}
			mark = arrow + " " + mark
			if n.current && (n.color == muted || n.windowPane == m.data.active && n.windowPane != "") {
				color = cyan
			}
		}
	} else {
		pad = 6
		if strings.HasPrefix(n.parent, "window:") {
			pad = 8
		}
		if n.pane != "" && n.pane == m.data.active && strings.HasPrefix(n.key, "pane:") {
			fg = bright
			if i != m.index {
				bg = surface
			}
		}
	}
	prefix := strings.Repeat(" ", pad) + mark + "  "
	badge := detail
	if badge != "" {
		badge = " " + badge
	}
	pw := ansi.StringWidth(prefix)
	bw := min(ansi.StringWidth(badge), w/3+1)
	if w-pw-bw-3 < 5 {
		bw = 0
	}
	accent := muted
	if n.sessionRow() || n.pane != "" && (n.mark == "✳" || n.mark == "◌" || n.mark == "×") || n.job.Worker != "" {
		accent = n.color
	}
	margin := paint(inset, ink, sidebar, "")
	return margin + paint(1, bg, sidebar, left) + paint(pw, color, bg, prefix) + paint(w-pw-bw-3, fg, bg, label) + paint(bw, accent, bg, badge) + paint(1, ink, bg, "") + paint(1, bg, sidebar, right) + margin
}

func (m *sideModel) panel() []string {
	switch m.mode {
	case "error":
		return []string{m.message}
	case "working":
		return []string{"Working…"}
	case "path":
		return []string{"Open a Git worktree without pinning it.", "", "Enter a path or use . for the current directory."}
	case "rename":
		return []string{m.target.session, "", m.target.path}
	case "task branch":
		return []string{m.target.groupName(), "", "Start " + providerName(m.agent) + " in a new worktree.", "", "The agent will run checks and draft a pull request for review."}
	case "name":
		return []string{m.edit.appNames(), "", "Choose a name for this setup."}
	case "help":
		return []string{
			"Navigate", "", "  j k   Move up or down", "  h l   Fold or expand",
			"  /     Find · Enter opens", "  Tab   Return to tmux", "  ^G    Refresh Git", "  q     Hide sidebar",
			"", "Launch", "", "  p     Cycle setups", "  e     Edit and save setup",
			"  w     New window or session", "  n     Launch from pins", "  o     Open a repository path", "  t     Delegate a task",
			"  a     Agent · " + providerName(m.agent), "  r     Review · " + providerName(otherAgent(m.agent)),
			"", "Manage", "", "  ^R    Rename session", "  x     Close session", "  d     Remove worktree",
		}
	case "remove":
		if m.target.session == "" {
			return []string{"Remove linked worktree?", "Deletes ignored files too.", m.target.branch, m.target.path}
		}
		return []string{"Remove tree and session?", "Deletes ignored files too.", m.target.session, m.target.branch, m.target.path}
	case "close":
		return []string{"Confirm " + m.mode, "", m.target.session, m.target.branch, m.target.path, "", "This stops all programs in the selected session."}
	case "note":
		return m.target.taskPanel()
	case "setup":
		rows := []string{"Edit setup", ""}
		for i, w := range m.edit.Windows {
			rows = append(rows, fmt.Sprintf("  %d  %s   %s", i+1, w.Layout, cmp.Or(w.appNames(), "Add a pane")))
		}
		return append(rows, "", "  1 Shell   2 Neovim   3 Claude   4 Codex", "", "  n   Add window", "  ⌫   Remove last pane or empty window", "  Tab Change last window layout", "", "  Enter to name and save")
	case "branch":
		p := m.presets[m.choice]
		return []string{m.target.groupName(), "", p.Name, p.appNames(), "", "Start from origin/HEAD"}
	case "send":
		review := "Manual review"
		if m.autoReview {
			review = "Auto review with " + providerName(otherAgent(m.agent)) + " after checks and handoff."
		}
		return []string{"Send to " + providerName(m.agent) + "?", m.target.groupName(), "Branch  " + m.branch, review, "", m.instruction, "", "Ask for checks and a PR draft.", "Stop before publishing."}
	case "review":
		return []string{"Ask " + providerName(otherAgent(cmp.Or(m.target.job.Provider, m.agent))) + " to review?", m.target.path, "", "Start a separate agent to review the working tree and branch. Ask for findings only."}
	}
	return nil
}

func (n sideNode) groupName() string { return entry{item: n.item}.group() }

func (m *sideModel) footer() (string, string, string) {
	switch m.mode {
	case "working":
		return "", "", ""
	case "error":
		return "Esc  Close", "", ""
	case "path":
		return "Repository path", "Enter  Open    Esc  Back", m.origin
	case "pins":
		if len(m.menu.rows) == 0 {
			home, _ := os.UserHomeDir()
			return "o  Open path", "^G  Refresh    Esc  Cancel", pinsLocation(home)
		}
		return "Enter  Choose repository    o  Open path", "↑ ↓  Move    Esc  Cancel", m.menu.current().root
	case "worktrees":
		n := m.menu.current()
		hint := "↑ ↓  Move    Esc  Back"
		if n.removableWorktree() {
			hint = "d  Remove    Esc  Back"
		}
		return "Enter  Open", hint, n.path
	case "presets":
		if m.width >= 52 && m.menu.newTree {
			return "Enter  Choose preset", "↑ ↓  Move    Esc  Back", m.target.groupName() + "  /  New worktree"
		}
		return "Enter  Choose preset", "↑ ↓  Move    Esc  Back", m.menu.current().path
	case "branch":
		return "New branch · " + m.target.groupName(), "Enter to launch · Esc back", m.target.path
	case "task branch":
		return "Task branch · " + m.target.groupName(), "Enter for instructions", m.target.path
	case "instruction":
		return "Task for " + providerName(m.agent), "Enter to preview · Esc back", m.branch
	case "search":
		return "Find", "Enter open   Esc clear", ""
	case "name":
		return "Save as", "Same name replaces a setup", ""
	case "close":
		return "Close all panes? Type yes", "Enter confirm · Esc cancel", m.target.session
	case "remove":
		if m.target.session == "" {
			return "Remove worktree?", "Type yes to confirm", m.target.path
		}
		return "Remove tree + session? yes", "Type yes to confirm", m.target.path
	case "rename":
		return "Rename session", "Enter rename · Esc cancel", m.target.session
	case "send":
		return "y  Send     n  Cancel", "r  Toggle review   Esc  Edit task", ""
	case "review":
		return "y  Send     n  Cancel", "Esc back", ""
	case "help", "note", "setup":
		return "Esc  Back", "", ""
	}
	n := m.current()
	detail := n.path
	if agent, _ := n.paneRuns(n.pane); n.mark == "✳" && agent.WaitingForFirstHook() {
		detail = "First turn starts tracking · /hooks"
		if m.width < 40 {
			detail = "First turn · check /hooks"
		}
	}
	if m.query != "" {
		detail = "/ " + m.query + "   Esc clear"
	}
	if m.modal {
		return "↵ Open   n New   o Path   t Task   / Find", "? Keys   q Hide", detail
	}
	return "↵ Open    n New    t Task", "/ Find   ? Keys   q Hide", detail
}

func (m *sideModel) panelRows() []string {
	var rows []string
	for _, line := range m.panel() {
		rows = append(rows, strings.Split(ansi.Wrap(cleanBody(line), max(1, m.width-4), ""), "\n")...)
	}
	return rows
}

func (m *sideModel) heading() string {
	switch m.mode {
	case "pins":
		return "  Pinned repositories"
	case "worktrees":
		return "  " + m.menu.current().groupName() + "  /  Worktrees"
	case "presets":
		return "  Session preset"
	case "note":
		return "  Task progress"
	case "error":
		return "  Action failed"
	}
	if m.mode != "" {
		return "   " + strings.ToUpper(m.mode)
	}
	if m.query != "" {
		return "   / " + m.query
	}
	sessions, agents := len(m.data.sessions), 0
	for _, n := range m.data.nodes {
		if n.mark == "✳" {
			agents++
		}
	}
	return "   ◉ " + countLabel(sessions, "session") + "    ✳ " + countLabel(agents, "agent")
}

func countLabel(n int, label string) string {
	if n != 1 {
		label += "s"
	}
	return fmt.Sprintf("%d %s", n, label)
}

func (m *sideModel) View() tea.View {
	w, h := max(1, m.width), max(1, m.height)
	if m.multiline() && w >= 16 && h >= 10 {
		return m.descriptionView()
	}
	var lines []string
	add := func(fg shade, s string) { lines = append(lines, paint(w, fg, sidebar, s)) }
	if w < 16 || h < 10 {
		add(muted, " Resize sidebar")
	} else {
		if m.modal && !m.inDialog() {
			lines = append(lines, paint(10, cyan, sidebar, "  ◈  jmux")+paint(w-10, muted, sidebar, cmp.Or(m.data.summary, m.heading())))
			add(rule, "  "+strings.Repeat("─", w-4))
		} else if m.inDialog() {
			add(bright, m.heading())
			add(rule, "  "+strings.Repeat("─", w-4))
		} else {
			status := m.data.summary
			if rest, ok := strings.CutPrefix(status, "1 need me"); ok {
				status = "1 needs me" + rest
			}
			lines = append(lines, paint(11, cyan, sidebar, "  ◈  jmux")+paint(w-11, muted, sidebar, cmp.Or(status, "Workspaces")))
			add(rule, " ╭"+strings.Repeat("─", w-4)+"╮")
			add(muted, m.heading())
		}
		if len(lines) < m.bodyTop() {
			add(ink, "")
		}
		if rows := m.panelRows(); len(rows) > 0 {
			start := min(m.scroll, max(0, len(rows)-m.body()))
			for i, line := range rows[start:min(len(rows), start+m.body())] {
				color := ink
				if i == 0 {
					color = cyan
				}
				add(color, "  "+line)
			}
		} else if m.inMenu() && len(m.menu.rows) == 0 {
			if m.refreshing {
				add(muted, "  Loading repositories…")
			} else {
				add(muted, "  No pinned repositories")
			}
		} else if !m.inMenu() && m.inDialog() {
			add(muted, "")
		} else if !m.inMenu() && len(m.rows) == 0 {
			if m.data.nodes == nil {
				add(muted, "   Loading…")
			} else {
				add(muted, "   No matches")
			}
		} else {
			for _, i := range m.visibleRows() {
				switch {
				case i < 0:
					add(ink, "")
				case m.inMenu():
					lines = append(lines, m.menuRow(i))
				default:
					lines = append(lines, m.row(i))
				}
			}
		}
		for len(lines) < m.bodyTop()+m.body() {
			add(ink, "")
		}
		first, last, detail := m.footer()
		if home := os.Getenv("HOME"); home != "" && strings.HasPrefix(detail, home+"/") {
			detail = "~" + strings.TrimPrefix(detail, home)
		}
		add(muted, "  "+ansi.TruncateLeft(clean(detail), max(0, ansi.StringWidth(detail)-w+5), "…"))
		if !m.modal {
			if m.inDialog() {
				add(rule, "  "+strings.Repeat("─", w-4))
			} else {
				add(rule, " ╰"+strings.Repeat("─", w-4)+"╯")
			}
		}
		if m.typing() {
			add(cyan, "  "+first)
			add(bright, "  "+ansi.TruncateLeft(m.input, max(0, ansi.StringWidth(m.input)-w+5), "…")+"▏")
		} else {
			p := m.presets[m.choice]
			switch m.mode {
			case "":
				if m.modal {
					add(rule, "  "+strings.Repeat("─", w-4))
				} else {
					lines = append(lines, paint(2, cyan, sidebar, "")+paint(1, selected, sidebar, "◖")+paint(w-6, cyan, selected, " p  "+p.Name+"   ·   e Edit")+paint(1, selected, sidebar, "◗")+paint(2, cyan, sidebar, ""))
				}
			case "presets":
				add(cyan, "  "+m.agentToggle())
			case "pins", "worktrees":
				add(cyan, "  ^G Refresh")
			case "setup":
				add(muted, "  1–4 Add   ⌫ Remove")
			default:
				if len(m.panelRows()) > m.body() {
					add(muted, "  j k  Scroll")
				} else {
					add(muted, "")
				}
			}
			add(bright, "  "+first)
		}
		if m.message != "" && m.mode != "error" && !m.busy {
			add(red, "  "+m.message)
		} else if m.modal && m.mode == "" && w >= 32 {
			lines = append(lines, paint(w-18, cyan, sidebar, "  p "+m.presets[m.choice].Name+"   e Edit")+paint(18, muted, sidebar, " "+last))
		} else {
			add(muted, "  "+last)
		}
		if !m.modal {
			add(muted, "")
		}
	}
	v := tea.NewView(strings.Join(lines[:min(h, len(lines))], "\n"))
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	return v
}
