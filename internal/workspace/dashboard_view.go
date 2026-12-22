package workspace

import (
	"cmp"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func (d *dashboard) previewSize() (int, int) {
	if d.width < 80 {
		return max(1, d.width-6), max(1, d.height-9-min(7, d.height/3))
	}
	return d.width - min(56, d.width*2/5) - 8, max(1, d.height-9)
}

func agentTint(app string) shade {
	if app == "claude" {
		return purple
	}
	return cyan
}

func dashboardBox(title string, body []string, w, h int, color shade) []string {
	top := "╭─ " + ansi.Truncate(clean(title), w-6, "…") + " "
	lines := []string{paint(w, color, base, top+strings.Repeat("─", max(0, w-1-ansi.StringWidth(top)))+"╮")}
	edge := paint(1, color, base, "│")
	for i := range h - 2 {
		line := paint(w-2, ink, base, "")
		if i < len(body) {
			line = body[i]
		}
		lines = append(lines, edge+line+edge)
	}
	return append(lines, paint(w, color, base, "╰"+strings.Repeat("─", w-2)+"╯"))
}

func (d *dashboard) listBox(w, h int) []string {
	title := "Agents"
	empty := "No tracked agents"
	if d.history {
		title = "Conversations"
		empty = "No local conversations"
		if d.loading {
			empty = "Reading local history…"
		}
	}
	title += fmt.Sprintf("  %d", len(d.rows))
	if len(d.rows) == 0 {
		if d.query != "" {
			empty = "No matches"
		}
		return dashboardBox(title, []string{paint(w-2, muted, base, "  "+empty)}, w, h, blue)
	}
	var lines []string
	count := h - 2
	start := max(0, min(d.index-count/2, len(d.rows)-count))
	for i := start; i < min(len(d.rows), start+count); i++ {
		r := d.rows[i]
		bg, fg, mark := base, ink, "  "
		if r.run.Reviewer {
			fg = muted
		}
		if i == d.index {
			bg, fg, mark = selected, bright, "▌ "
		}
		label := r.title
		status, color := agentLabel(r.run.StateLabel()), stateColor(r.run.State)
		if r.run.Reviewer {
			label = "↳ " + label + " · review"
		}
		if d.history {
			status = r.conversation.Updated.Format("02 Jan")
			color = muted
		}
		left := paint(2, blue, bg, mark) + paint(9, agentTint(r.app), bg, "● "+providerName(r.app))
		right := paint(len(status)+2, color, bg, " "+status)
		lines = append(lines, left+paint(w-2-ansi.StringWidth(left)-ansi.StringWidth(right), fg, bg, label)+right)
	}
	return dashboardBox(title, lines, w, h, blue)
}

type dashboardLine struct {
	color shade
	text  string
}

// A long conversation only needs rewrapping when its content or width changes.
func (d *dashboard) previewLines(width int) []dashboardLine {
	if d.preview.width == width {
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
		if !d.history {
			add(muted, "Start an agent with jmux run codex or jmux run claude.")
		}
	case d.preview.generation == 0 && d.generation != 0:
		add(muted, "Loading…")
	case d.preview.err != nil:
		add(red, d.preview.err.Error())
	case !d.history:
		add(ink, d.preview.screen)
	case len(d.preview.messages) == 0:
		add(muted, "No readable messages")
	default:
		for i, m := range d.preview.messages {
			if i > 0 {
				add(muted, "")
			}
			if m.Role == "user" {
				add(gold, "You")
			} else {
				add(agentTint(row.app), providerName(row.app))
			}
			add(ink, m.Text)
		}
	}
	d.preview.width, d.preview.lines = width, lines
	return lines
}

func (d *dashboard) detailBox(w, h int) []string {
	r := d.current()
	title := "Live pane"
	if d.history {
		title = "Conversation"
	}
	var body []string
	if r.key != "" {
		title = providerName(r.app) + "  ·  " + r.title
		path := r.path
		if d.history {
			path = r.conversation.Updated.Format("02 Jan 2006  15:04") + "   " + path
		} else {
			path = fmt.Sprintf("%s   %s   %s", r.run.Pane, r.run.StateLabel(), path)
		}
		if r.run.WaitingForFirstHook() {
			path = "No Codex event yet · check /hooks after first prompt"
		}
		body = append(body, paint(w-2, muted, base, " "+path), paint(w-2, rule, base, " "+strings.Repeat("─", w-4)))
	}
	lines := d.previewLines(w - 4)
	available := h - 2 - len(body)
	end := max(min(len(lines), available), len(lines)-d.offset)
	for _, line := range lines[max(0, end-available):end] {
		body = append(body, paint(w-2, line.color, base, " "+line.text))
	}
	return dashboardBox(title, body, w, h, rule)
}

func (d *dashboard) View() tea.View {
	w, h := d.width, d.height
	if w < 34 || h < 16 {
		return tea.NewView("Enlarge terminal · q close")
	}
	active, history := bright, muted
	if d.history {
		active, history = muted, bright
	}
	header := paint(8, purple, base, "  jmux") + paint(12, active, base, "[1] Agents") + paint(min(19, w-20), history, base, "[2] Conversations")
	if w >= 60 {
		status := cmp.Or(d.live.Summary(), "No alerts")
		header += paint(w-39, gold, base, "  "+status)
	} else {
		header += paint(max(0, w-39), ink, base, "")
	}
	lines := []string{header, paint(w, ink, base, "")}
	gap := paint(1, ink, base, "")
	if w >= 80 {
		left := min(56, w*2/5)
		a, b := d.listBox(left, h-5), d.detailBox(w-left-4, h-5)
		for i := range a {
			lines = append(lines, gap+a[i]+gap+gap+b[i]+gap)
		}
	} else {
		top := min(7, h/3)
		for _, box := range [][]string{d.listBox(w-2, top), d.detailBox(w-2, h-5-top)} {
			for _, line := range box {
				lines = append(lines, gap+line+gap)
			}
		}
	}
	hint := d.notice
	color := red
	switch {
	case d.searching || d.query != "":
		if hint == "" {
			color = cyan
			hint = "/ " + d.query
			if d.searching {
				hint += "▏"
			}
		}
	case hint == "":
		color = muted
		r := d.current()
		if d.history && d.loading {
			hint = "Reading local history…"
		} else if r.key != "" {
			if d.history {
				hint = filepath.Base(r.path) + "   ·   " + r.conversation.ID
			} else {
				ago := max(0, time.Since(time.Unix(int64(r.run.Changed), 0)).Truncate(time.Second))
				hint = fmt.Sprintf("%s   ·   %s ago   ·   %s", providerName(r.app), ago, r.path)
			}
		}
	}
	action := "jump"
	if d.history {
		action = "resume"
	}
	keys := []shortcut{{"↵", action}, {"/", "filter"}, {"Tab", "switch"}, {"q", "close"}}
	if d.history {
		keys = append(keys, shortcut{"r", "reload"})
	}
	keys = append(keys, shortcut{"j k", "move"}, shortcut{"^U ^D", "scroll"}, shortcut{"Home", "first"}, shortcut{"End", "last"})
	if d.searching {
		keys = []shortcut{{"↵", "apply"}, {"Esc", "clear"}}
	}
	var footer strings.Builder
	remaining := w
	for _, k := range keys {
		n := 2 + ansi.StringWidth(k.key)
		size := n + 1 + len(k.action)
		if size > remaining {
			break
		}
		footer.WriteString(paint(n, gold, base, "  "+k.key))
		footer.WriteString(paint(size-n, ink, base, " "+k.action))
		remaining -= size
	}
	footer.WriteString(paint(remaining, ink, base, ""))
	lines = append(lines, paint(w, color, base, "  "+hint), footer.String(), paint(w, ink, base, ""))
	view := tea.NewView(strings.Join(lines, "\n"))
	view.AltScreen = true
	return view
}
