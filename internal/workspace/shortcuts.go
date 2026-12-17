package workspace

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

type shortcut struct{ key, action string }

type keyGroup struct {
	title string
	color shade
	keys  []shortcut
}

var overviewKeys = []keyGroup{
	{"Find work", cyan, []shortcut{
		{"/", "Search tasks and pins"},
		{"j / k", "Next / previous item"},
		{"Enter", "Open or jump to task"},
		{"h / l", "Sidebar / agent / diff"},
		{"Ctrl+D/U", "Scroll agent or diff"},
		{"^B / ^G", "Pins / refresh"},
	}},
	{"Work here", green, []shortcut{
		{"i / r", "Implementer / reviewer"},
		{"Esc", "Leave agent input"},
		{"b", "Branch / working tree"},
		{"[ / ]", "Previous / next hunk"},
		{"c / ^O", "Create PR / list PRs"},
		{"H", "Preview review handoff"},
	}},
	{"Manage tasks", purple, []shortcut{
		{"Ctrl+P", "Choose Claude or Codex"},
		{"^N / ^T", "New branch / set task"},
		{"P / X", "Processes / end session"},
		{"Ctrl+R", "Toggle reviewer"},
		{"^E ^V ^X", "Neovim / diff / Git"},
		{"Ctrl+Y", "Draft from copied text"},
	}},
}

var workspaceKeys = []keyGroup{
	{"Switch views", purple, []shortcut{
		{"f", "Return to overview"},
		{"1", "Solo implementer"},
		{"r", "Show or hide reviewer"},
		{"2", "Neovim"},
		{"3", "CodeDiff"},
		{"4", "LazyGit"},
		{"x", "Close focused pane"},
		{"X", "Close session"},
		{"d", "Detach, keep running"},
	}},
	{"Arrange panes", blue, []shortcut{
		{"h j k l", "Move focus"},
		{"H J K L", "Resize pane"},
		{"v / s", "Split right / below"},
		{"z", "Zoom or restore"},
	}},
	{"Attention and output", gold, []shortcut{
		{"a", "Next pending agent"},
		{"A", "Acknowledge alert"},
		{"[", "Copy mode · Space then y"},
		{"p", "Session processes"},
	}},
}

func keyColumn(w int, title, hint string, accent shade, groups []keyGroup, roomy bool) []string {
	lines := []string{paint(13, base, accent, "  "+title) + paint(w-13, bright, surface, "  "+hint)}
	for _, group := range groups {
		if roomy {
			lines = append(lines, paint(w, ink, base, ""))
		}
		label := "  " + group.title + "  "
		lines = append(lines, paint(len(label), group.color, base, label)+paint(w-len(label), rule, base, strings.Repeat("─", w-len(label))))
		if roomy {
			lines = append(lines, paint(w, ink, base, ""))
		}
		for _, k := range group.keys {
			lines = append(lines, paint(1, ink, base, "")+paint(11, group.color, surface, " "+k.key)+paint(w-12, ink, base, "  "+k.action))
		}
	}
	return lines
}

func keyRows(w, h int) []string {
	width := min(52, w)
	if w >= 80 {
		width = min(52, (w-4)/2)
	}
	left := keyColumn(width, "Overview", "Press directly", cyan, overviewKeys, h >= 30)
	right := keyColumn(width, "Workspace", "Ctrl+A then key", purple, workspaceKeys, h >= 30)
	if w < 80 {
		return append(append(left, paint(width, ink, base, "")), right...)
	}
	rows := make([]string, max(len(left), len(right)))
	column := func(lines []string, i int) string {
		if i < len(lines) {
			return lines[i]
		}
		return paint(width, ink, base, "")
	}
	for i := range rows {
		rows[i] = column(left, i) + paint(4, ink, base, "") + column(right, i)
	}
	return rows
}

func (o *overview) helpKey(key string) {
	switch key {
	case "?", "esc", "q", "f1":
		o.help = false
		return
	case "up", "ctrl+k":
		o.helpScroll--
	case "down", "ctrl+j":
		o.helpScroll++
	case "pgdown", "pgup", "ctrl+d", "ctrl+u":
		o.helpScroll += pageDelta(key, o.height-2)
	}
	o.helpScroll = max(0, min(o.helpScroll, len(keyRows(o.width, o.height))-o.height+2))
}

func (o *overview) helpLines(w, h int) []string {
	rows := keyRows(w, h)
	n := h - 2
	first := min(o.helpScroll, max(0, len(rows)-n))
	top := max(0, (n-len(rows))/2)
	lines := []string{paint(10, blue, sidebar, "  ▰ jmux") + paint(w-10, bright, sidebar, "Keyboard shortcuts")}
	for i := range n {
		index := first + i - top
		if index < 0 || index >= len(rows) {
			lines = append(lines, paint(w, ink, base, ""))
			continue
		}
		row := rows[index]
		gap := w - ansi.StringWidth(row)
		lines = append(lines, paint(gap/2, ink, base, "")+row+paint(gap-gap/2, ink, base, ""))
	}
	hint := "  Back to overview"
	if len(rows) > n {
		hint = "  Back   j/k  ^D/U  Scroll"
	}
	return append(lines, paint(10, cyan, sidebar, "  Esc / ?")+paint(w-10, muted, sidebar, hint))
}
