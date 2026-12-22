package workspace

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	canvas   shade = 0x1e1e2e
	border   shade = 0x454559
	label    shade = 0xa6adc8
	bodyText shade = 0xcdd6f4
	lavender shade = 0xb4befe
	peach    shade = 0xfab387
	mauve    shade = 0xcba6f7
	sky      shade = 0x89dceb
	mint     shade = 0xa6e3a1
)

func tint(w int, color shade, text string) string {
	line := paint(w, color, canvas, text)
	switch color {
	case lavender, peach, mauve, sky:
		if w > 0 {
			return "\x1b[1m" + line
		}
	}
	return line
}

func agentTint(app string) shade {
	if app == "claude" {
		return mauve
	}
	return sky
}

func shortDir(path string) string {
	if home := os.Getenv("HOME"); home != "" && strings.HasPrefix(path, home+"/") {
		return "~" + path[len(home):]
	}
	return path
}

func dashboardBox(body []string, w, h int, color shade) []string {
	bar := strings.Repeat("─", w-2)
	lines := []string{tint(w, color, "╭"+bar+"╮")}
	edge := tint(1, color, "│")
	blank := tint(w-2, bodyText, "")
	for i := range h - 2 {
		line := blank
		if i < len(body) && body[i] != "" {
			line = body[i]
		}
		lines = append(lines, edge+line+edge)
	}
	return append(lines, tint(w, color, "╰"+bar+"╯"))
}

var tabNames = [...]string{"Agents", "Projects", "Conversations"}

func (d *dashboard) listHeading(w int) string {
	title := " " + tabNames[d.tab] + "  "
	n := len(title)
	total := len(d.rows)
	if d.tab == projectsTab {
		for _, row := range d.rows {
			if row.parent != "" {
				total--
			}
		}
	}
	count := fmt.Sprintf("(%d", total)
	start := tint(n, lavender, title)
	if d.tab == agentsTab && w >= 40 {
		active, idle := 0, 0
		for _, r := range d.rows {
			switch r.run.State {
			case "working", "running":
				active++
			case "idle":
				idle++
			}
		}
		prefix := count + " · "
		a, b := fmt.Sprintf("%d active", active), fmt.Sprintf("%d idle", idle)
		used := n + ansi.StringWidth(prefix) + len(a) + 3 + len(b)
		if used < w {
			return start + tint(ansi.StringWidth(prefix), label, prefix) +
				tint(len(a), mint, a) + tint(3, label, " · ") + tint(len(b), sky, b) + tint(w-used, label, ")")
		}
	}
	return start + tint(w-n, label, count+")")
}

func (d *dashboard) listBox(w, h int) []string {
	width := w - 2
	lines := []string{d.listHeading(width)}
	if h >= 8 {
		lines = append(lines, "")
	}
	if len(d.rows) == 0 {
		empty := [...]string{"No tracked agents", "No pinned projects", "No local conversations"}[d.tab]
		if d.tab == conversationsTab && d.loading {
			empty = "Reading local history…"
		} else if d.query != "" {
			empty = "No matches"
		}
		lines = append(lines, tint(width, label, " "+empty))
	}
	count := h - 2 - len(lines)
	start := max(0, min(d.index-count/2, len(d.rows)-count))
	for i := start; i < min(len(d.rows), start+count); i++ {
		r := d.rows[i]
		mark, fg := "  ", bodyText
		if d.tab == agentsTab {
			fg = lavender
		}
		if r.run.Reviewer {
			fg = label
		}
		if i == d.index {
			mark, fg = " ▌", lavender
		}
		left := tint(3, lavender, mark)
		title, status, color := r.title, "", label
		switch d.tab {
		case projectsTab:
			switch {
			case r.parent != "":
				edge := "  └─ "
				if i+1 < len(d.rows) && d.rows[i+1].parent == r.parent {
					edge = "  ├─ "
				}
				left += tint(5, label, edge)
			case r.hasChildren:
				arrow := "▾"
				if d.folded[r.path] && d.query == "" {
					arrow = "▸"
				}
				left += tint(2, lavender, arrow)
			default:
				left += tint(2, label, "")
			}
			if r.branch != "" {
				title += "  ·  " + r.branch
			}
			if projectSession(d.live, r.path) != "" {
				status, color = "open", mint
			}
		case conversationsTab:
			left += tint(2, agentTint(r.app), "●")
			status = r.conversation.Updated.Format("02 Jan")
		case agentsTab:
			icon := "◌ "
			status = agentLabel(r.run.StateLabel())
			if r.run.Pending() {
				icon, color = "! ", peach
			} else if r.run.State == "working" {
				icon, color = "▶ ", mint
			}
			left += tint(2, agentTint(r.app), "●") + tint(2, color, icon)
			if r.run.Reviewer {
				title += " · review"
			}
			if width >= 39 {
				left += tint(8, agentTint(r.app), providerName(r.app))
			}
		}
		right := tint(len(status)+2, color, " "+status)
		lines = append(lines, left+tint(width-ansi.StringWidth(left)-len(status)-2, fg, title)+right)
	}
	return dashboardBox(lines, w, h, lavender)
}

type dashboardLine struct {
	color shade
	text  string
}

var (
	markdownLink = regexp.MustCompile(`\[([^\]\n]+)\]\(https?://[^)\s]+\)`)
	githubFile   = regexp.MustCompile(`https://github\.com/[^/\s]+/[^/\s]+/blob/[^/\s]+/([^\s)#]+)(?:#L([0-9]+))?`)
	githubPull   = regexp.MustCompile(`https://github\.com/[^/\s]+/([^/\s]+)/pull/([0-9]+)`)
)

func compactLinks(text string) string {
	text = markdownLink.ReplaceAllString(text, "$1")
	text = githubPull.ReplaceAllString(text, "$1#$2")
	return githubFile.ReplaceAllStringFunc(text, func(link string) string {
		parts := githubFile.FindStringSubmatch(link)
		name := filepath.Base(parts[1])
		if parts[2] != "" {
			name += ":" + parts[2]
		}
		return name
	})
}

func (d *dashboard) previewLines(width int) []dashboardLine {
	if d.preview.width == width && d.preview.expanded == d.reading {
		return d.preview.lines
	}
	var lines []dashboardLine
	add := func(color shade, s string) {
		for part := range strings.SplitSeq(ansi.Wrap(cleanBody(ansi.Strip(s)), width, ""), "\n") {
			lines = append(lines, dashboardLine{color, part})
		}
	}
	row := d.current()
	switch {
	case row.key == "":
		if d.tab == agentsTab {
			add(label, "Start an agent with jmux run codex or jmux run claude.")
		}
	case d.preview.generation == 0 && d.generation != 0:
		add(label, "Loading…")
	case d.preview.err != nil:
		add(red, d.preview.err.Error())
	case len(d.preview.messages) > 0:
		for i, m := range d.preview.messages {
			if i > 0 {
				add(label, "")
			}
			if m.Role == "user" {
				add(peach, "You")
			} else {
				add(agentTint(row.app), providerName(row.app))
			}
			text := m.Text
			if !d.reading {
				text = compactLinks(text)
			}
			add(bodyText, text)
		}
	case d.tab == agentsTab:
		text := cleanBody(ansi.Strip(d.preview.screen))
		if !d.reading {
			text = compactLinks(text)
		}
		for _, line := range agentLines(text, width) {
			lines = append(lines, dashboardLine{bodyText, line})
		}
	default:
		add(label, "No readable messages")
	}
	d.preview.width, d.preview.lines, d.preview.expanded = width, lines, d.reading
	return lines
}

func (d *dashboard) dimensions() (left, top, w, h int) {
	w, h = d.width-2, d.height-3
	if d.reading {
		return
	}
	if d.width < 80 {
		top = min(7, d.height/3)
		h -= top
	} else {
		left = min(68, d.width*45/100)
		if d.tab == projectsTab {
			left = d.width * 55 / 100
		}
		w -= left + 2
	}
	return
}

func (d *dashboard) previewSize() (int, int) {
	_, _, w, h := d.dimensions()
	if h >= 15 && !d.reading {
		h -= 6
	} else {
		h--
	}
	return max(1, w-4), max(1, h-2)
}

func (d *dashboard) projectBox(w, h int) []string {
	r := d.current()
	width := w - 2
	var lines []string
	line := func(color shade, s string) { lines = append(lines, tint(width, color, " "+s)) }
	if r.key != "" {
		title := r.title
		if r.parent != "" {
			title = filepath.Base(r.parent) + "  ·  " + title
		}
		line(lavender, title)
		line(label, shortDir(r.path))
		line(label, "")
		if r.branch != "" {
			line(bodyText, "Branch    "+r.branch)
		}
		session := projectSession(d.live, r.path)
		if r.bare() {
			line(label, "Bare repository · select a worktree")
		} else if session != "" {
			for _, p := range d.live.Panes {
				if p.Session == session {
					line(bodyText, "Session   "+p.Name)
					break
				}
			}
			for _, run := range d.live.Runs {
				if d.live.Panes[run.Pane].Session == session && run.Command == "" {
					line(agentTint(run.Provider), providerName(run.Provider)+"     "+agentLabel(run.StateLabel()))
				}
			}
		} else {
			line(bodyText, "Opens with "+providerName(cmp.Or(os.Getenv("JMUX_PROVIDER"), "claude")))
		}
		line(label, "")
	}
	if r.parent != "" && !slices.Contains(d.pins, r.path) {
		line(label, "Linked worktree of "+filepath.Base(r.parent))
		return dashboardBox(lines, w, h, border)
	}
	line(lavender, "Pins")
	line(label, shortDir(pinsLocation(os.Getenv("HOME"))))
	line(label, "")
	line(bodyText, "Unpin keeps files and sessions intact.")
	return dashboardBox(lines, w, h, border)
}

func (d *dashboard) detailBox(w, h int) []string {
	if d.tab == projectsTab {
		return d.projectBox(w, h)
	}
	r := d.current()
	width, height := d.previewSize()
	title := tabNames[d.tab]
	meta := ""
	if r.key != "" {
		title = providerName(r.app) + "  ·  " + r.title
		meta = r.conversation.Updated.Format("02 Jan 2006   15:04")
		if d.tab == agentsTab {
			role := "Agent"
			if r.run.Reviewer {
				role = "Reviewer"
			}
			changed := time.Unix(int64(r.run.Changed), 0)
			age := max(0, time.Since(changed).Truncate(time.Second))
			when := age.String() + " ago"
			if age >= 24*time.Hour {
				when = changed.Format("02 Jan 15:04")
			}
			meta = fmt.Sprintf("%s  %s   ·   %s   ·   %s", role, r.run.Pane, agentLabel(r.run.StateLabel()), when)
			if r.run.WaitingForFirstHook() {
				meta = "No Codex event yet · check /hooks after first prompt"
			}
		}
	}
	var out, body []string
	heading := tint(w-2, lavender, " "+title)
	if h >= 15 && !d.reading {
		out = dashboardBox([]string{heading, tint(w-2, label, " "+shortDir(r.path)), tint(w-2, bodyText, " "+meta)}, w, 5, border)
		out = append(out, tint(w, label, ""))
	} else {
		body = append(body, heading)
	}
	lines := d.previewLines(width)
	end := max(min(len(lines), height), len(lines)-d.offset)
	for _, line := range lines[max(0, end-height):end] {
		body = append(body, tint(w-2, line.color, " "+line.text))
	}
	return append(out, dashboardBox(body, w, h-len(out), border)...)
}

func (d *dashboard) header(w int) string {
	var text strings.Builder
	text.WriteString(paint(7, mauve, sidebar, "  jmux"))
	names := tabNames
	if w < 52 {
		names = [...]string{"Live", "Pins", "Chat"}
	}
	for i, name := range names {
		color := label
		if i == d.tab {
			color = lavender
		}
		tab := fmt.Sprintf(" [%d] %s", i+1, name)
		if w >= 52 {
			tab += " "
		}
		text.WriteString(tint(len(tab), color, tab))
	}
	return text.String() + tint(w-ansi.StringWidth(text.String()), label, "")
}

func (d *dashboard) status() (shade, string) {
	r := d.current()
	switch {
	case d.notice != "":
		return red, d.notice
	case d.adding:
		return sky, "Git path   " + d.input + "▏"
	case d.removing:
		return peach, "Unpin " + shortDir(r.path) + "?"
	case d.searching:
		return sky, "/ " + d.query + "▏"
	case d.query != "":
		return label, "Filter   " + d.query
	case d.tab == projectsTab:
		return label, "Local pins   ·   " + shortDir(r.path)
	case d.loading && d.tab == conversationsTab:
		return label, "Reading local history…"
	case d.project != "":
		return mint, "Local history   ·   " + shortDir(d.project) + "   ·   3 all projects"
	case d.tab == conversationsTab:
		return mint, "Local history   ·   " + shortDir(r.path)
	case len(d.preview.messages) > 0:
		return mint, "● Local transcript   ·   " + cmp.Or(d.live.Summary(), "No alerts")
	default:
		return label, "Live pane   ·   " + cmp.Or(d.live.Summary(), "No alerts")
	}
}

func (d *dashboard) footer(w int) string {
	action := [...]string{"jump", "open", "resume"}[d.tab]
	keys := []shortcut{{"enter", action}}
	if d.tab == projectsTab {
		row := d.current()
		if row.bare() {
			keys[0].action = "worktrees"
		}
		if row.hasChildren && d.query == "" {
			if d.folded[row.path] {
				keys = append(keys, shortcut{"→", "expand"})
			} else {
				keys = append(keys, shortcut{"←", "collapse"})
			}
		} else if row.parent != "" {
			keys = append(keys, shortcut{"←", "project"})
		}
		keys = append(keys, shortcut{"n", "add"})
		if slices.Contains(d.pins, row.path) {
			keys = append(keys, shortcut{"x", "unpin"})
		}
		keys = append(keys, shortcut{"c", "conversations"})
	} else {
		keys = append(keys, shortcut{"space", "read"})
	}
	keys = append(keys, shortcut{"/", "filter"}, shortcut{"q", "close"})
	if d.tab != projectsTab {
		keys = append(keys, shortcut{"pgup/dn", "scroll"})
	}
	if d.tab != agentsTab {
		keys = append(keys, shortcut{"r", "refresh"})
	}
	switch {
	case d.reading:
		keys = []shortcut{{"esc", "back"}, {"↑↓", "scroll"}, {"home/end", "first/last"}, {"enter", action}}
	case d.searching:
		keys = []shortcut{{"enter", "apply"}, {"esc", "clear"}}
	case d.adding:
		keys = []shortcut{{"enter", "pin project"}, {"esc", "cancel"}}
	case d.removing:
		keys = []shortcut{{"y", "unpin only"}, {"esc", "cancel"}}
	}
	var footer strings.Builder
	for i, k := range keys {
		sep := " · "
		if i == 0 {
			sep = " "
		}
		n, m := ansi.StringWidth(k.key), ansi.StringWidth(k.action)+1
		size := ansi.StringWidth(sep) + n + m
		if size > w {
			break
		}
		footer.WriteString(tint(ansi.StringWidth(sep), label, sep) + tint(n, peach, k.key) + tint(m, label, " "+k.action))
		w -= size
	}
	return footer.String() + tint(w, label, "")
}

func (d *dashboard) View() tea.View {
	w, h := d.width, d.height
	if w < 34 || h < 16 {
		return tea.NewView("Enlarge terminal · q close")
	}
	lines := []string{d.header(w)}
	gap := tint(1, label, "")
	left, top, dw, dh := d.dimensions()
	details := d.detailBox(dw, dh)
	if left > 0 {
		for i, line := range d.listBox(left, dh) {
			lines = append(lines, gap+line+gap+gap+details[i]+gap)
		}
	} else {
		if top > 0 {
			for _, line := range d.listBox(w-2, top) {
				lines = append(lines, gap+line+gap)
			}
		}
		for _, line := range details {
			lines = append(lines, gap+line+gap)
		}
	}
	color, status := d.status()
	lines = append(lines, tint(w, color, " "+status), d.footer(w))
	view := tea.NewView(strings.Join(lines, "\n"))
	view.AltScreen = true
	return view
}
