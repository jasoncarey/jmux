package workspace

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/jasoncarey/jmux/internal/command"
)

func (p preset) appNames() string {
	var names []string
	for _, w := range p.Windows {
		names = append(names, w.appNames())
	}
	return strings.Join(names, " / ")
}

func (p presetWindow) appNames() string {
	names := make([]string, len(p.Apps))
	for i, app := range p.Apps {
		switch app {
		case "nvim":
			names[i] = "Neovim"
		case "shell":
			names[i] = "Shell"
		default:
			names[i] = providerName(app)
		}
	}
	return strings.Join(names, " · ")
}

type sessionMenu struct {
	repo    item
	rows    []sideNode
	index   int
	newTree bool
}

func (m *sideModel) inMenu() bool {
	return m.mode == "pins" || m.mode == "worktrees" || m.mode == "presets"
}

func (m *sideModel) agentToggleRow() int {
	if m.modal {
		return m.height - 3
	}
	return m.height - 4
}

func (m *sideModel) agentToggle() string {
	if m.mode == "presets" {
		switch m.menu.current().key {
		case "preset:Classic":
			return "a  " + providerName(otherAgent(m.agent)) + " first"
		case "preset:Agent":
			return "a  Use " + providerName(otherAgent(m.agent))
		}
	}
	return ""
}

func (s *sessionMenu) current() sideNode {
	if len(s.rows) == 0 {
		return sideNode{}
	}
	return s.rows[s.index]
}

func (m *sideModel) menuPage(page, key string) {
	m.mode = page
	s := &m.menu
	s.index = 0
	s.rows = nil
	switch page {
	case "pins":
		s.rows = repoOptions(m.data.trees)
	case "worktrees":
		s.rows = m.data.treeOptions(s.repo)
	case "presets":
		labels := map[string]string{"even-horizontal": "side by side", "even-vertical": "stacked", "main-vertical": "main + side", "pair-bottom": "pair + bottom", "wide-left": "wide left"}
		for i, p := range m.presets {
			first := p.Windows[0]
			layout := cmp.Or(labels[first.Layout], first.Layout)
			if len(p.Windows) > 1 {
				layout = fmt.Sprintf("%d windows", len(p.Windows))
			} else if len(first.Apps) == 1 {
				layout = "single pane"
			}
			s.rows = append(s.rows, sideNode{key: "preset:" + p.Name, label: p.Name, detail: layout, path: p.appNames(), mark: "▥", color: blue})
			if i == m.choice {
				s.index = i
			}
		}
	}
	for i, row := range s.rows {
		if row.key == key {
			s.index = i
			break
		}
	}
}

func repoOptions(trees map[string]item) []sideNode {
	var pins []item
	for _, t := range trees {
		if t.pin != 0 {
			pins = append(pins, t)
		}
	}
	slices.SortFunc(pins, func(a, b item) int { return cmp.Compare(a.pin, b.pin) })
	var rows []sideNode
	seen := map[string]bool{}
	for _, t := range pins {
		if seen[t.root] {
			continue
		}
		seen[t.root] = true
		rows = append(rows, sideNode{item: t, key: "pin:" + t.root, label: filepath.Base(t.root), mark: "▰", color: blue})
	}
	return rows
}

func (d sideData) treeOptions(repo item) []sideNode {
	rows := []sideNode{
		{item: repo, key: "new", label: "New worktree", mark: "+", color: green},
	}
	live := map[string]bool{}
	for _, n := range d.nodes {
		if n.root != repo.root || !n.sessionRow() {
			continue
		}
		live[n.path] = true
		n.detail = "live"
		if n.label == filepath.Base(n.branch) {
			n.label = n.branch
		} else if n.label != n.branch {
			n.label += " · " + n.branch
		}
		rows = append(rows, n)
	}
	start := len(rows)
	for _, t := range d.trees {
		if t.root == repo.root && !live[t.path] {
			rows = append(rows, sideNode{item: t, key: "tree:" + t.path, label: t.branch, detail: "open", mark: "○", color: muted})
		}
	}
	slices.SortFunc(rows[start:], func(a, b sideNode) int {
		return cmp.Or(strings.Compare(a.label, b.label), strings.Compare(a.path, b.path))
	})
	return rows
}

func (n sideNode) removableWorktree() bool {
	return n.key != "new" && n.linked()
}

func (m *sideModel) openPath(path string) tea.Cmd {
	if strings.HasPrefix(path, "~/") {
		path = filepath.Join(os.Getenv("HOME"), path[2:])
	} else if !filepath.IsAbs(path) {
		path = filepath.Join(m.origin, path)
	}
	root, err := command.Output("git", "-C", path, "rev-parse", "--show-toplevel")
	if err != nil || root == "" {
		m.message = "Enter a Git worktree path"
		return nil
	}
	root = canonical(root)
	for _, n := range m.data.nodes {
		if n.sessionRow() && n.path == root {
			m.target = n
			return m.run("visit")
		}
	}
	m.target = sideNode{key: "path", path: root}
	m.input = ""
	m.menu.newTree = false
	m.menuPage("presets", "")
	return nil
}

func (m *sideModel) menuKey(key string) tea.Cmd {
	s := &m.menu
	n := s.current()
	switch key {
	case "esc", "h", "left":
		switch m.mode {
		case "pins":
			m.mode = ""
		case "worktrees":
			m.menuPage("pins", "pin:"+s.repo.root)
		case "presets":
			if m.target.key == "path" {
				m.mode, m.input = "path", m.target.path
				return nil
			}
			m.menuPage("worktrees", m.target.key)
		}
	case "j", "down", "tab":
		s.index = min(s.index+1, max(0, len(s.rows)-1))
	case "k", "up", "shift+tab":
		s.index = max(0, s.index-1)
	case "o":
		if m.mode == "pins" {
			m.mode = "path"
		}
	case "ctrl+g":
		return m.refresh(true)
	case "a":
		if m.agentToggle() != "" {
			m.toggleAgent()
			m.menuPage("presets", n.key)
		}
	case "d":
		if m.mode == "worktrees" && n.removableWorktree() {
			m.target, m.mode = n, "remove"
		}
	case "enter", "l", "right":
		if n.key == "" {
			return nil
		}
		switch m.mode {
		case "pins":
			s.repo = n.item
			m.menuPage("worktrees", "")
		case "worktrees":
			m.target = n
			if n.session != "" {
				return m.run("visit")
			}
			s.newTree = n.key == "new"
			m.menuPage("presets", "")
		case "presets":
			m.choice = s.index
			if s.newTree {
				m.mode = "branch"
				return nil
			}
			return m.run("launch")
		}
	}
	return nil
}

func (m *sideModel) menuRow(i int) string {
	n := m.menu.rows[i]
	bg, fg := sidebar, ink
	left, right := " ", " "
	if i == m.menu.index {
		bg, fg, left, right = selected, bright, "◖", "◗"
	}
	inset := m.inset()
	margin := paint(inset, ink, sidebar, "")
	w := m.width - 2*inset
	bw := min(len(n.detail)+2, w/3+1)
	text := paint(w-bw-6, fg, bg, n.label)
	if m.mode == "presets" && m.modal && w >= 50 {
		bw = 0
		text = paint(11, fg, bg, n.label) + paint(w-17, ink, bg, n.path)
	} else if m.mode == "presets" && w >= 50 {
		bw = 15
		text = paint(15, fg, bg, n.label) + paint(w-bw-21, ink, bg, n.path)
	}
	return margin + paint(1, bg, sidebar, left) + paint(4, n.color, bg, " "+n.mark) + text + paint(bw, muted, bg, " "+n.detail) + paint(1, bg, sidebar, right) + margin
}
