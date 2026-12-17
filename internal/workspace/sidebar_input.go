package workspace

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func (m *sideModel) multiline() bool {
	return m.mode == "bug fix" || m.mode == "instruction"
}

// Row offsets refer to the original input. Wrapping never adds bytes to the prompt.
type descriptionRow struct {
	start int
	text  string
}

type descriptionLayout struct {
	rows               []descriptionRow
	top, height, first int
	row, column        int
}

func descriptionBreak(line string, width int) int {
	cells, space := 0, 0
	for pos := 0; pos < len(line); {
		cluster, w := ansi.FirstGraphemeCluster(line[pos:], ansi.GraphemeWidth)
		if cells+w > width && pos > 0 {
			if cluster == " " && pos+1 < len(line) {
				return pos + 1
			}
			if space > 0 {
				return space
			}
			return pos
		}
		cells += w
		pos += len(cluster)
		if cluster == " " {
			space = pos
		}
	}
	return len(line)
}

func (m *sideModel) descriptionLayout() descriptionLayout {
	d := descriptionLayout{top: 4}
	if m.height >= 16 {
		d.top = 7
	}
	d.height = max(1, m.height-d.top-4)
	width := max(2, m.width-9)
	text := strings.ReplaceAll(m.input, "\t", " ")
	start := 0
	for line := range strings.SplitSeq(text, "\n") {
		for {
			pos := descriptionBreak(line, width)
			if start <= m.caret {
				d.row = len(d.rows)
			}
			d.rows = append(d.rows, descriptionRow{start, line[:pos]})
			start += pos
			line = line[pos:]
			if line == "" {
				break
			}
		}
		start++
	}
	row := d.rows[d.row]
	d.column = ansi.StringWidth(row.text[:m.caret-row.start])
	last := max(0, len(d.rows)-d.height)
	centered := min(max(0, d.row-d.height/2), last)
	d.first = min(max(0, centered+m.scroll), last)
	return d
}

func (d descriptionLayout) offset(y, x int) int {
	r := d.rows[y]
	pos := r.start + len(ansi.Truncate(r.text, max(0, x), ""))
	if y+1 < len(d.rows) && pos == d.rows[y+1].start {
		pos = r.start + previousCluster(r.text)
	}
	return pos
}

func previousCluster(s string) int {
	last := 0
	for i := 0; i < len(s); {
		last = i
		cluster, _ := ansi.FirstGraphemeCluster(s[i:], ansi.GraphemeWidth)
		i += len(cluster)
	}
	return last
}

func (m *sideModel) clickDescription(x, y int) {
	d := m.descriptionLayout()
	if y >= d.top && y < d.top+d.height {
		m.caret = d.offset(min(d.first+y-d.top, len(d.rows)-1), x-4)
		m.scroll = 0
	}
}

func (m *sideModel) editDescription(k tea.KeyPressMsg) {
	key := k.String()
	switch key {
	case "ctrl+j", "shift+enter", "alt+enter":
		m.typeText("\n")
	case "ctrl+u":
		m.input, m.caret = "", 0
	case "backspace", "left":
		prev := previousCluster(m.input[:m.caret])
		if key == "backspace" {
			m.input = m.input[:prev] + m.input[m.caret:]
		}
		m.caret = prev
	case "delete", "right":
		if m.caret < len(m.input) {
			cluster, _ := ansi.FirstGraphemeCluster(m.input[m.caret:], ansi.GraphemeWidth)
			if key == "delete" {
				m.input = m.input[:m.caret] + m.input[m.caret+len(cluster):]
			} else {
				m.caret += len(cluster)
			}
		}
	case "up", "down", "home", "end":
		d := m.descriptionLayout()
		switch key {
		case "up":
			m.caret = d.offset(max(0, d.row-1), d.column)
		case "down":
			m.caret = d.offset(min(len(d.rows)-1, d.row+1), d.column)
		case "home":
			m.caret = d.rows[d.row].start
		case "end":
			m.caret = d.offset(d.row, m.width)
		}
	default:
		m.typeText(k.Text)
	}
}

func (m *sideModel) descriptionView() tea.View {
	w := m.width
	d := m.descriptionLayout()
	label, hint, _ := m.footer()
	lines := make([]string, 0, m.height)
	add := func(fg shade, s string) { lines = append(lines, paint(w, fg, sidebar, "  "+s)) }
	title := "Delegate task"
	if m.mode == "bug fix" {
		title = "Bug fix"
	}
	add(bright, title+"  /  "+m.target.groupName())
	add(rule, strings.Repeat("─", w-4))
	if d.top == 7 {
		if m.mode == "bug fix" {
			add(ink, providerName(m.agent)+"  ·  New worktree")
			add(muted, "Reproduce the bug, add a test, fix it, run checks and draft a PR.")
		} else {
			add(ink, "Branch  "+m.branch)
			add(muted, "The agent will run checks and draft a pull request for review.")
		}
		add(ink, "")
	}
	add(cyan, label)
	add(blue, "╭"+strings.Repeat("─", w-6)+"╮")
	for i := range d.height {
		text := ""
		if index := d.first + i; index < len(d.rows) {
			text = d.rows[index].text
		}
		lines = append(lines, paint(3, blue, sidebar, "  │")+paint(w-6, ink, surface, " "+text)+paint(3, blue, sidebar, "│"))
	}
	add(blue, "╰"+strings.Repeat("─", w-6)+"╯")
	switch {
	case m.message != "":
		add(red, m.message)
	case len(d.rows) > d.height:
		add(muted, fmt.Sprintf("Rows %d–%d of %d", d.first+1, d.first+d.height, len(d.rows)))
	default:
		add(muted, "")
	}
	add(muted, "Ctrl+J  New line    "+hint)
	add(muted, "")
	v := tea.NewView(strings.Join(lines, "\n"))
	if d.row >= d.first && d.row < d.first+d.height {
		v.Cursor = tea.NewCursor(4+d.column, d.top+d.row-d.first)
		v.Cursor.Shape = tea.CursorBar
	}
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	return v
}
