package workspace

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type shade uint32
type shortcut struct{ key, action string }

const (
	red      shade = 0xf7768e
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

func (s shade) rgb() string { return fmt.Sprintf("%d;%d;%d", s>>16, s>>8&255, s&255) }

func foreground(width int, color shade, text string) string {
	if width < 1 {
		return ""
	}
	text = ansi.Truncate(strings.ToValidUTF8(clean(text), "�"), width, "…")
	return "\033[38;2;" + color.rgb() + "m" + text + strings.Repeat(" ", max(0, width-ansi.StringWidth(text))) + "\033[0m"
}

func paint(width int, fg, bg shade, text string) string {
	if width < 1 {
		return ""
	}
	return "\033[48;2;" + bg.rgb() + "m" + foreground(width, fg, text)
}

func cleanBody(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = clean(line)
	}
	return strings.Join(lines, "\n")
}

func providerName(s string) string {
	if s == "claude" {
		return "Claude"
	}
	return "Codex"
}

func tint(w int, color shade, text string) string {
	line := foreground(w, color, text)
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

func (d *dashboard) numberedBox(number int, body []string, w, h int) []string {
	color := border
	title := fmt.Sprintf("[%d]", number)
	badge := tint(3, lavender, title)
	if d.focusedBox() == number {
		color = sky
		badge = paint(3, canvas, sky, title)
	}
	lines := dashboardBox(body, w, h, color)
	if number == notesBox {
		badge += tint(7, lavender, " Notes ")
	}
	rest := w - 2 - ansi.StringWidth(badge)
	lines[0] = tint(2, color, "╭─") + badge + tint(rest, color, strings.Repeat("─", rest-1)+"╮")
	return lines
}

func (d *dashboard) listHeading(list, w int) string {
	if list == agentsList {
		return d.agentHeading(w)
	}
	if list == historyList {
		return d.historyHeading(w)
	}
	total := len(d.lists[list].rows)
	for _, row := range d.lists[list].rows {
		if row.parent != "" {
			total--
		}
	}
	return tint(11, lavender, " Projects  ") + tint(w-11, label, fmt.Sprintf("(%d)", total))
}

func (d *dashboard) listBox(list, w, h int) []string {
	l := &d.lists[list]
	width := w - 2
	lines := []string{d.listHeading(list, width)}
	var limits []string
	if list == historyList && h >= 10 {
		limits = d.accountLines(width)
	}
	if h >= 8 {
		lines = append(lines, "")
	}
	if len(l.rows) == 0 {
		empty := [...]string{"No tracked agents", "No pinned projects", "No local conversations"}[list]
		if list == historyList && d.loading {
			empty = "Reading local history…"
		} else if l.query != "" {
			empty = "No matches"
		}
		lines = append(lines, tint(width, label, " "+empty))
	}
	count := h - 2 - len(lines) - len(limits)
	if list == agentsList && len(l.rows) > 0 {
		lines = append(lines, d.agentList(width, count)...)
		return d.numberedBox(list+1, lines, w, h)
	}
	start := max(0, min(l.index-count/2, len(l.rows)-count))
	for i := start; i < min(len(l.rows), start+count); i++ {
		r := l.rows[i]
		mark, fg := "  ", bodyText
		if i == l.index && list == d.list {
			mark, fg = " ▌", lavender
		}
		if list == projectsList {
			lines = append(lines, d.projectLine(i, width, mark))
			continue
		}
		left := tint(3, peach, mark)
		if d.providerIndex == 0 {
			left += tint(8, agentTint(r.app), providerName(r.app))
		}
		age := agentAge(float64(r.conversation.Updated.Unix()))
		right := tint(6, label, fmt.Sprintf("%4s  ", age))
		lines = append(lines, left+tint(width-ansi.StringWidth(left)-6, fg, r.title)+right)
	}
	if len(limits) > 0 {
		lines = append(lines, make([]string, h-2-len(lines)-len(limits))...)
		lines = append(lines, limits...)
	}
	if list == historyList {
		return dashboardBox(lines, w, h, lavender)
	}
	return d.numberedBox(list+1, lines, w, h)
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
		if d.list == agentsList {
			add(label, "Start an agent with jmux run codex or jmux run claude.")
		}
	case d.preview.generation == 0 && d.generation != 0:
		add(label, "Loading…")
	case d.preview.err != nil:
		add(red, d.preview.err.Error())
	case len(d.preview.Messages) > 0:
		app := cmp.Or(d.preview.thread.Provider, row.app)
		for i, m := range d.preview.Messages {
			if i > 0 {
				add(label, "")
			}
			if m.Role == "user" {
				add(peach, "You")
			} else {
				add(agentTint(app), providerName(app))
			}
			text := m.Text
			if !d.reading {
				text = compactLinks(text)
			}
			add(bodyText, text)
		}
	case d.list == agentsList:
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
		if d.list != historyList {
			top = min(14, max(9, h/2), h-6)
			h -= top
			return
		}
		top = min(7, d.height/3)
		if d.height >= 24 {
			top = 10
		}
		h -= top
	} else {
		left = min(68, d.width*45/100)
		if d.list != historyList {
			left = d.width * 55 / 100
		}
		w -= left + 2
	}
	return
}

func (p dashboardPreview) tokenText() string {
	if p.Usage.Input == 0 && p.Usage.Output == 0 {
		return ""
	}
	return fmt.Sprintf("%d in   ·   %d out", p.Usage.Input, p.Usage.Output)
}

func (d *dashboard) previewSize() (int, int) {
	_, _, w, h := d.dimensions()
	if h >= 15 && !d.reading {
		h -= 6
		if d.preview.tokenText() != "" {
			h--
		}
	} else {
		h--
	}
	return max(1, w-4), max(1, h-2)
}

func (d *dashboard) detailBox(w, h int) []string {
	if d.list != historyList && !d.reading {
		return d.projectBox(w, h)
	}
	r := d.current()
	width, height := d.previewSize()
	title := "Conversations"
	meta := tint(w-2, bodyText, "")
	if r.key != "" {
		title = providerName(cmp.Or(d.preview.thread.Provider, r.app)) + "  ·  " + r.title
		meta = tint(w-2, bodyText, " Updated   "+r.conversation.Updated.Format("02 Jan 2006   15:04"))
	}
	var out, body []string
	heading := tint(w-2, lavender, " "+title)
	if h >= 15 && !d.reading {
		summary := []string{heading, tint(w-2, label, " "+shortDir(r.path)), meta}
		if tokens := d.preview.tokenText(); tokens != "" {
			summary = append(summary, tint(w-2, mint, " Tokens    "+tokens))
		}
		out = dashboardBox(summary, w, len(summary)+2, border)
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
	text.WriteString(tint(7, mauve, "  jmux"))
	active := "Agents"
	if d.list == historyList {
		active = "Conversations"
	}
	for _, name := range []string{"Agents", "Conversations"} {
		tab := "  " + name + " "
		if name == active {
			text.WriteString(paint(len(tab), canvas, lavender, tab))
		} else {
			text.WriteString(tint(len(tab), label, tab))
		}
	}
	rest := w - ansi.StringWidth(text.String())
	hint := "ctrl+a n/p "
	if rest < len(hint) {
		hint = ""
	}
	return text.String() + tint(rest-len(hint), label, "") + tint(len(hint), peach, hint)
}

func (d *dashboard) status() (shade, string) {
	r := d.current()
	switch {
	case d.prefix:
		return peach, "n next tab   ·   p previous tab"
	case d.notice != "":
		return red, d.notice
	case d.adding:
		return sky, "Git path   " + d.input + "▏"
	case d.removing:
		return peach, "Unpin " + shortDir(r.path) + "?"
	case d.deleting != nil:
		action := "Delete worktree"
		if d.deleting.sessionID != "" {
			action += " and close session"
		}
		return rose, action + " · " + shortDir(d.deleting.path) + "?"
	case d.searching:
		return sky, "/ " + d.active().query + "▏"
	case d.typeToFilter() && d.active().query != "":
		return sky, "Filter   " + d.active().query + "▏"
	case d.active().query != "":
		return label, "Filter   " + d.active().query
	case d.list == projectsList:
		return label, "Local pins   ·   " + shortDir(pinsLocation(os.Getenv("HOME")))
	case d.loading && d.list == historyList:
		return label, "Reading local history…"
	case d.project != "":
		return mint, "Local history   ·   " + shortDir(d.project) + "   ·   ctrl+o all projects"
	case d.list == historyList:
		return mint, "Local history   ·   " + shortDir(r.path)
	case len(d.preview.Messages) > 0:
		return mint, "● Local transcript   ·   " + cmp.Or(d.live.Summary(), "No alerts")
	default:
		return label, "Live pane   ·   " + cmp.Or(d.live.Summary(), "No alerts")
	}
}

func (d *dashboard) footer(w int) string {
	action := [...]string{"jump", "open", "resume"}[d.list]
	keys := []shortcut{{"enter", action}, {"ctrl+j/k", "move"}}
	if d.notePath() != "" {
		keys = append(keys, shortcut{"ctrl+e", "notes"})
	}
	if d.list == agentsList {
		if d.live.Panes[d.current().run.Pane].Question {
			action = "chat"
			keys[0].action = action
			keys = append(keys, shortcut{"ctrl+x", "close question"})
		}
		keys = append(keys, shortcut{"ctrl+n", "ask"})
	}
	if d.typeToFilter() {
		if d.active().query == "" {
			keys = append(keys, shortcut{"type", "to filter"})
		} else {
			keys = append(keys, shortcut{"esc", "clear"})
		}
	}
	switch d.list {
	case projectsList:
		row := d.current()
		if row.bare() {
			keys[0].action = "worktrees"
		}
		if projectSession(d.live, row.path) != "" {
			keys = append(keys, shortcut{"ctrl+x", "close session"})
		}
		if row.parent != "" {
			keys = append(keys, shortcut{"ctrl+d", "delete worktree"})
		}
		if (row.hasChildren || row.parent != "") && d.active().query == "" {
			keys = append(keys, shortcut{"ctrl+h/l", "fold/expand"})
		}
		keys = append(keys, shortcut{"ctrl+n", "add"})
		if slices.Contains(d.pins, row.path) {
			keys = append(keys, shortcut{"ctrl+p", "unpin"})
		}
		keys = append(keys, shortcut{"ctrl+o", "chats"})
	case historyList:
		keys = append(keys, shortcut{"ctrl+h/l", "agent"}, shortcut{"space", "read"}, shortcut{"/", "filter"})
	case agentsList:
		keys = append(keys, shortcut{"ctrl+l", "read"})
	}
	if d.active().query == "" || d.list == historyList {
		keys = append(keys, shortcut{"esc", "exit"})
	}
	if d.list != projectsList {
		keys = append(keys, shortcut{"pgup/dn", "scroll"})
	}
	keys = append(keys, shortcut{"ctrl+r", "refresh"})
	switch {
	case d.reading:
		keys = []shortcut{{"ctrl+h", "back"}, {"ctrl+j/k", "scroll"}, {"home/end", "first/last"}, {"enter", action}}
	case d.detail != 0:
		keys = []shortcut{{"ctrl+j/k", "scroll"}, {"esc", "back"}}
		if d.detail == conversationBox {
			keys = append(keys, shortcut{"space", "read"})
		} else if d.notePath() != "" {
			keys = append(keys, shortcut{"ctrl+e", "notes"})
		}
	case d.searching:
		keys = []shortcut{{"enter", "apply"}, {"esc", "clear"}}
	case d.adding:
		keys = []shortcut{{"enter", "pin project"}, {"esc", "cancel"}}
	case d.removing:
		keys = []shortcut{{"y", "unpin only"}, {"esc", "cancel"}}
	case d.deleting != nil:
		keys = []shortcut{{"type yes", d.input + "▏"}, {"enter", "delete"}, {"esc", "cancel"}}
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

func (d *dashboard) leftBoxes(w, h int) []string {
	if d.list == historyList {
		return d.listBox(historyList, w, h)
	}
	if h < 9 {
		active := d.listBox(d.list, w, h-1)
		if d.list == agentsList {
			return append(active, tint(w, label, "  [2] Projects"))
		}
		return append([]string{tint(w, label, "  [1] Agents")}, active...)
	}
	top := (h + 1) / 2
	return append(d.listBox(agentsList, w, top), d.listBox(projectsList, w, h-top)...)
}

func (d *dashboard) View() tea.View {
	w, h := d.width, d.height
	if w < 34 || h < 16 {
		return tea.NewView("Enlarge terminal · esc close")
	}
	if d.ask != nil {
		return d.questionView()
	}
	lines := []string{d.header(w)}
	gap := tint(1, label, "")
	left, top, dw, dh := d.dimensions()
	details := d.detailBox(dw, dh)
	if left > 0 {
		for i, line := range d.leftBoxes(left, dh) {
			lines = append(lines, gap+line+gap+gap+details[i]+gap)
		}
	} else {
		if top > 0 {
			for _, line := range d.leftBoxes(w-2, top) {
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
