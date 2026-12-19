package workspace

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/jasoncarey/jmux/internal/command"
)

// Read the visible screen only. The pane stays in its original tmux layout.
func (d *details) captureAgent(ctx context.Context, session string, reviewer bool) {
	if session == "" || ctx.Err() != nil {
		return
	}
	layout, err := deskPanes("=" + session + ":")
	if err != nil {
		return
	}
	d.agentPane = layout.ids["implement"]
	if reviewer && layout.ids["reviewer"] != "" {
		d.agentPane = layout.ids["reviewer"]
		d.reviewing = true
	}
	if d.agentPane == "" {
		return
	}
	screen, err := command.LimitedOutput(ctx, 256<<10, "tmux", "capture-pane", "-p", "-J", "-t", d.agentPane)
	if err != nil {
		d.screen = "Preview unavailable"
		return
	}
	d.screen = strings.TrimSpace(cleanBody(ansi.Strip(screen)))
}

type agentPanel struct {
	top           []string
	header        string
	lines         []string
	width, height int
}

func (o *overview) agentPanel(w, h int, e entry) agentPanel {
	title := e.group() + "  /  " + cmp.Or(e.branch, e.name)
	if e.note.ID != "" {
		title += "     " + e.note.ID + "   " + e.note.Title
	}
	rows := []string{paint(w, bright, base, "  "+title)}
	if h >= 19 && e.note.Handoff != "" && (o.direct == nil || w >= 104) {
		rows = append(rows, paint(w, muted, base, "  Last handoff   "+e.note.Handoff))
	}
	label := "Implementer"
	if o.detail.reviewing {
		label = "Reviewer"
	}
	agent, state, color := label, "", cyan
	for _, r := range e.runs {
		if r.Pane == o.detail.agentPane && r.Command == "" {
			if o.panes[r.Pane].HasReview && o.direct == nil {
				rows = append(rows, paint(w, purple, base, "  H  Preview feedback"))
			}
			agent = providerName(r.Provider) + "  /  " + label
			state = r.StateLabel()
			color = stateColor(r.State)
			continue
		}
		if o.direct != nil {
			continue
		}
		if o.panes[r.Pane].HasReview {
			rows = append(rows, paint(w, purple, base, "  "+r.Detail()+"   ·   H  Preview feedback"))
		} else if r.Pending() {
			rows = append(rows, paint(w, stateColor(r.State), base, "  ↵  Jump to "+r.Detail()))
		}
	}
	if h > 25 {
		rows = append(rows, paint(w, ink, base, ""))
	}
	if len(rows) > h-4 {
		rows = rows[:h-4]
	}
	remaining := h - len(rows)
	width, height := w, remaining-1
	if len(o.detail.changes) > 0 {
		if w >= 104 && remaining >= 10 {
			width, height = (w-1)/2, remaining
		} else if o.direct != nil || o.focus == focusOutput {
			height = min(remaining-2, remaining*2/3)
		} else {
			height = max(2, remaining*2/5)
		}
	}
	header := paint(width, cyan, surface, "  "+agent)
	if state != "" {
		n := ansi.StringWidth(agent) + 4
		header = paint(n, cyan, surface, "  "+agent) + paint(width-n, color, surface, "●  "+state)
	}
	if o.focus == focusOutput {
		header = paint(width, bright, selected, "▌ "+agent+"   ·   "+cmp.Or(state, "focused"))
	}
	if o.direct != nil {
		header = paint(width, base, cyan, "  ▸ "+agent+"   ·   INPUT")
	}
	text := cmp.Or(o.outputSnapshot, o.detail.screen, "Waiting for output…")
	body := agentLines(text, width-4)
	return agentPanel{top: rows, header: header, lines: body, width: width, height: height}
}

func promptRule(line string) bool {
	line = strings.TrimSpace(line)
	return strings.HasPrefix(line, "────────") && strings.Trim(line, "─") == ""
}

// A full-screen agent pads its prompt down to the bottom of the source pane.
// Keep the prompt next to the reply when fitting it into a shorter preview.
func agentLines(text string, width int) []string {
	var rows []string
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimRight(lines[i], " ")
		switch {
		case line == "":
			if len(rows) > 0 && rows[len(rows)-1] != "" {
				rows = append(rows, "")
			}
		case promptRule(line):
			rows = append(rows, strings.Repeat("─", width))
		default:
			wrapped, consumed := wrapAgentRows(lines[i:], width)
			rows = append(rows, wrapped...)
			i += consumed - 1
		}
	}
	return rows
}

func wrapAgentRows(lines []string, width int) ([]string, int) {
	line := strings.TrimRight(lines[0], " ")
	if ansi.StringWidth(line) <= width {
		return []string{line}, 1
	}
	prefix := ""
	switch {
	case strings.HasPrefix(line, "● "):
		prefix = "● "
	case strings.HasPrefix(line, "  ⎿  "):
		prefix = "  ⎿  "
	default:
		return strings.Split(ansi.Wrap(line, width, ""), "\n"), 1
	}
	indent := strings.Repeat(" ", ansi.StringWidth(prefix))
	paragraph := []string{strings.TrimPrefix(line, prefix)}
	for _, line := range lines[1:] {
		next, ok := strings.CutPrefix(line, indent)
		if !ok || next == "" || strings.HasPrefix(next, " ") || promptRule(next) {
			break
		}
		paragraph = append(paragraph, next)
	}
	body := ansi.Wrap(strings.Join(paragraph, " "), width-len(indent), "")
	return strings.Split(prefix+strings.ReplaceAll(body, "\n", "\n"+indent), "\n"), len(paragraph)
}

func (o *overview) scrollOutput(key string, delta int) {
	if o.detail.agentPane == "" {
		return
	}
	if o.outputScroll == 0 {
		if delta > 0 || key == "pgdown" || key == "ctrl+d" {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		screen, err := command.LimitedOutput(ctx, 256<<10, "tmux", "capture-pane", "-p", "-J", "-S", "-200", "-t", o.detail.agentPane)
		o.outputSnapshot = o.detail.screen
		if err == nil {
			o.outputSnapshot = strings.TrimSpace(cleanBody(ansi.Strip(screen)))
		}
	}
	w, h := o.panelSize()
	p := o.agentPanel(w, h, o.selectedEntry())
	if delta == 0 {
		delta = pageDelta(key, p.height-1)
	}
	o.outputScroll = max(0, min(len(p.lines)-p.height+1, o.outputScroll-delta))
	if o.outputScroll == 0 {
		o.outputSnapshot = ""
	}
}

func (p agentPanel) render(offset int) []string {
	last := max(0, len(p.lines)-p.height+1)
	first := max(0, last-offset)
	body := p.lines[first:]
	if first < last {
		p.header = paint(p.width, bright, selected, fmt.Sprintf("▌ Agent   ·   %d lines up   j down", last-first))
	}
	out := []string{p.header}
	for i := range p.height - 1 {
		text := ""
		if i < len(body) {
			text = body[i]
		}
		fg := ink
		switch line := strings.TrimSpace(text); {
		case promptRule(line):
			fg = rule
		case strings.HasPrefix(line, "›"), strings.HasPrefix(line, "❯"):
			fg = blue
		case strings.HasPrefix(line, "$ "):
			fg = green
		case strings.HasPrefix(line, "● "):
			fg = bright
		}
		out = append(out, paint(p.width, fg, base, "  "+text))
	}
	return out
}

func (o *overview) livePanel(w, h int, e entry) []string {
	p := o.agentPanel(w, h, e)
	rows := p.top
	a := p.render(o.outputScroll)
	if len(o.detail.changes) == 0 {
		rows = append(rows, a...)
		if o.detail.issue != "" {
			return append(rows, paint(w, gold, surface, "  "+o.detail.issue))
		}
		text := "  " + o.detail.cleanLabel()
		if o.direct == nil {
			text += "   ·   b toggle branch diff"
		}
		return append(rows, paint(w, green, surface, text))
	}
	if p.width < w {
		b := o.diffPreview(w-p.width-1, p.height)
		for i := range a {
			rows = append(rows, a[i]+paint(1, rule, base, "│")+b[i])
		}
	} else {
		rows = append(rows, a...)
		rows = append(rows, o.diffPreview(w, h-len(rows))...)
	}
	return rows
}

func (o *overview) diffPreview(w, h int) []string {
	d := o.detail
	title := fmt.Sprintf("  %s   ·   %d files", d.heading(), len(d.changes))
	if len(d.changes) == 1 {
		title = "  " + d.heading() + "   ·   1 file"
	}
	if o.direct == nil && o.focus == focusOutput {
		title += "    l expand"
	}
	rows := []string{paint(w, blue, surface, title)}
	count := min(len(d.changes), max(1, min(6, h/4)))
	start := max(0, o.file-count+1)
	for i := start; i < start+count; i++ {
		rows = append(rows, o.fileRow(w, i))
	}
	if h > 10 {
		rows = append(rows, paint(w, rule, base, strings.Repeat("─", w)))
	}
	rows = append(rows, o.patchRows(w, 0, h-len(rows))...)
	for len(rows) < h {
		rows = append(rows, paint(w, ink, base, ""))
	}
	return rows
}
