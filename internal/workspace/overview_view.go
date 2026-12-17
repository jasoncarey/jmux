package workspace

import (
	"cmp"
	"fmt"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/jasoncarey/jmux/internal/attention"
	"github.com/jasoncarey/jmux/internal/store"
)

type shade uint32

const (
	base     shade = 0x1a1b26
	sidebar  shade = 0x16161e
	surface  shade = 0x1f2335
	selected shade = 0x283457
	ink      shade = 0xc0caf5
	bright   shade = 0xdae3ff
	muted    shade = 0x8994b8
	rule     shade = 0x414868
	blue     shade = 0x7aa2f7
	cyan     shade = 0x7dcfff
	green    shade = 0x9ece6a
	red      shade = 0xf7768e
	gold     shade = 0xe0af68
	purple   shade = 0xbb9af7
	plus     shade = 0x1e322f
	minus    shade = 0x372535
)

func (s shade) rgb() string { return fmt.Sprintf("%d;%d;%d", s>>16, s>>8&255, s&255) }

func paint(width int, fg, bg shade, text string) string {
	if width < 1 {
		return ""
	}
	text = ansi.Truncate(strings.ToValidUTF8(clean(text), "�"), width, "…")
	bold := ""
	if fg == bright {
		bold = "1;"
	}
	return "\033[" + bold + "38;2;" + fg.rgb() + ";48;2;" + bg.rgb() + "m" + text + strings.Repeat(" ", max(0, width-ansi.StringWidth(text))) + "\033[0m"
}

func stateColor(s string) shade {
	switch s {
	case "failed", "interrupted", "timeout":
		return red
	case "permission":
		return gold
	case "reply":
		return purple
	case "working", "running":
		return cyan
	}
	return muted
}

func dot(e entry) (string, shade) {
	if e.session == "" {
		return "○", muted
	}
	if len(e.runs) == 0 {
		return "●", muted
	}
	return stateDot(e.runs[0].State)
}

func stateDot(state string) (string, shade) {
	symbol := cmp.Or(map[string]string{"failed": "×", "timeout": "×", "permission": "!"}[state], "●")
	return symbol, stateColor(state)
}

func (o *overview) rail(w, h int) []string {
	var list []string
	focus := 0
	for i, e := range o.rows {
		section := groupOf(e.item)
		if !o.pinsOnly && (i == 0 || section != groupOf(o.rows[i-1].item)) {
			if h >= 18 {
				list = append(list, "")
			}
			title := [...]string{"Active sessions", "Pinned", "Worktrees", "Launcher"}[section]
			color := [...]shade{cyan, gold, purple, muted}[section]
			list = append(list, paint(w, color, sidebar, "  "+title))
		}
		bg, fg, prefix := sidebar, ink, " "
		if i == o.index {
			focus = len(list)
			bg, fg = surface, bright
			if o.focus == focusSidebar && o.direct == nil {
				bg, prefix = selected, "▌"
			}
		}
		mark, color := dot(e)
		label := e.label()
		switch {
		case o.pinsOnly || section == closedPins:
			label = treeName(e.root, e.path)
			mark, color = "★", gold
		case e.note.ID != "":
			label += "  " + e.note.Title
		case e.name != "":
			label = e.name
		}
		badge := ""
		if e.pending() && !o.pinsOnly {
			badge = " " + e.runs[0].State + " "
		}
		bw := ansi.StringWidth(badge)
		list = append(list, paint(4, blue, bg, prefix)+paint(2, color, bg, mark)+paint(w-6-bw, fg, bg, label)+paint(bw, color, bg, badge))
	}
	if len(list) == 0 {
		list = append(list, paint(w, muted, sidebar, "  No matches"))
	}
	start := min(max(0, focus-h/2), max(0, len(list)-h))
	out := make([]string, h)
	copy(out, list[start:])
	for i, line := range out {
		if line == "" {
			out[i] = paint(w, ink, sidebar, "")
		}
	}
	return out
}

func runLabel(r attention.Run) string {
	text := r.Detail()
	if r.Command != "" {
		text += "    " + r.Command
	}
	age := int(max(0, store.Now()-r.Changed))
	if age < 60 {
		return fmt.Sprintf("%s   ·   %ds ago", text, age)
	}
	if age < 3600 {
		return fmt.Sprintf("%s   ·   %dm ago", text, age/60)
	}
	return fmt.Sprintf("%s   ·   %dh ago", text, age/3600)
}

func (o *overview) bodyHeight() int {
	if o.mode != "" || o.query != "" {
		return o.height - 3
	}
	return o.height - 2
}

func (o *overview) panelSize() (int, int) {
	body := o.bodyHeight()
	if o.width >= 88 {
		left := min(34, max(25, o.width/4))
		return o.width - left - 1, body
	}
	if o.focus != focusSidebar || o.direct != nil {
		return o.width, body - 1
	}
	return o.width, body - max(2, body/3)
}

func (o *overview) panelHeader(w, h int) []string {
	var out []string
	add := func(fg shade, s string) { out = append(out, paint(w, fg, base, "  "+s)) }
	gap := func() {
		if h >= 22 {
			add(ink, "")
		}
	}
	line := func() { add(rule, strings.Repeat("─", max(0, w-4))) }
	if len(o.rows) == 0 {
		if o.pinsOnly && o.query == "" {
			add(gold, "No pinned checkouts found")
			add(ink, "Add one repository path per line")
			add(cyan, pinsLocation("~"))
			add(muted, "Ctrl+G refresh   Esc back")
		} else {
			add(bright, "No matches")
			if o.mode == "search" {
				add(muted, "Ctrl+W clears your search")
			} else if o.query != "" {
				add(muted, "Esc clears your filter")
			}
		}
	} else {
		e := o.rows[o.index]
		gap()
		add(cyan, e.group()+"  /  "+cmp.Or(e.branch, e.name))
		path := e.path
		if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(path, home+"/") {
			path = "~" + strings.TrimPrefix(path, home)
		}
		add(muted, path)
		if e.note.ID != "" {
			gap()
			add(bright, e.note.ID+"   "+e.note.Title)
		}
		if e.note.Handoff != "" {
			gap()
			add(purple, "Last handoff")
			add(ink, e.note.Handoff)
		}
		if len(e.runs) > 0 {
			gap()
			for _, r := range e.runs[:min(3, len(e.runs))] {
				if o.panes[r.Pane].HasReview {
					add(purple, "●  "+runLabel(r)+"   ·   H  Preview feedback")
				} else {
					add(stateColor(r.State), "●  "+runLabel(r))
				}
			}
			if e.pending() {
				add(blue, "↵  Jump to "+e.runs[0].Detail()+"  ·  "+e.runs[0].Pane)
			}
		}
		gap()
		line()
		switch {
		case e.root == "":
			add(ink, "tmux session  ·  "+e.session)
		case o.loading && len(o.detail.changes) == 0:
			add(muted, "Reading changes…")
		case o.detail.issue != "":
			add(gold, o.detail.issue)
		case len(o.detail.changes) == 0:
			add(green, o.detail.cleanLabel())
		default:
			if len(out)+5 > h {
				out = out[:max(0, h-5)]
			}
			c := o.detail.changes[o.file]
			accent, bg := cyan, surface
			if o.focus == focusChanges {
				accent, bg = base, cyan
			}
			label := o.detail.heading()
			n := min(w/2, ansi.StringWidth(label)+4)
			out = append(out, paint(n, accent, bg, "  "+label)+paint(w-n, bright, surface, fmt.Sprintf("  %d / %d    %s", o.file+1, len(o.detail.changes), c.file)))
			gap()
		}
	}
	return out
}

func (o *overview) stackedFiles(w, h int) int {
	if w >= 58 || o.focus != focusChanges {
		return 0
	}
	return min(3, len(o.detail.changes), max(0, h-1))
}

func (o *overview) patchHeight() int {
	w, h := o.panelSize()
	available := h - len(o.panelHeader(w, h))
	return max(1, available-o.stackedFiles(w, available))
}

func (o *overview) panel(w, h int) []string {
	if o.focus != focusChanges && o.detail.agentPane != "" && (h >= 8 || o.direct != nil || o.focus == focusOutput) {
		return o.livePanel(w, h, o.selectedEntry())
	}
	out := o.panelHeader(w, h)
	if len(o.detail.changes) > 0 && len(out) < h {
		out = append(out, o.changes(w, h-len(out))...)
	}
	for len(out) < h {
		out = append(out, paint(w, ink, base, ""))
	}
	return out[:h]
}

func (o *overview) fileRow(w, i int) string {
	c := o.detail.changes[i]
	fg, bg, mark := ink, base, " "
	if i == o.file {
		fg, bg = bright, surface
		if o.focus == focusChanges {
			bg, mark = selected, "▌"
		}
	}
	color := gold
	switch {
	case strings.Contains(c.code, "D"):
		color = red
	case strings.Contains(c.code, "A"):
		color = green
	case c.code == "??":
		color = purple
	}
	return paint(2, cyan, bg, mark) + paint(3, color, bg, c.code) + paint(w-5, fg, bg, c.file)
}

func (o *overview) changes(w, h int) []string {
	d := o.detail
	left := 0
	if w >= 58 {
		left = min(32, w/3)
	}
	if n := o.stackedFiles(w, h); n > 0 {
		first := min(max(0, o.file-1), len(d.changes)-n)
		var rows []string
		for i := range n {
			rows = append(rows, o.fileRow(w, first+i))
		}
		return append(rows, o.patchRows(w, 0, h-n)...)
	}
	return o.patchRows(w, left, h)
}

func (o *overview) patchRows(w, left, h int) []string {
	d := o.detail
	start := max(0, o.file-h+1)
	scroll := min(o.scroll, max(0, len(d.patch)-h))
	out := make([]string, min(h, max(5, len(d.patch)-scroll, len(d.changes)-start)))
	for i := range out {
		if left > 0 {
			out[i] = paint(left, ink, base, "")
			if j := start + i; j < len(d.changes) {
				out[i] = o.fileRow(left, j)
			}
		}
		bg, fg, text := base, ink, ""
		if j := scroll + i; j < len(d.patch) {
			text = d.patch[j]
			switch {
			case strings.HasPrefix(text, "+"):
				fg, bg = green, plus
			case strings.HasPrefix(text, "-"):
				fg, bg = red, minus
			case strings.HasPrefix(text, "@@"):
				fg = blue
			}
		}
		out[i] += paint(2, ink, base, "") + paint(w-left-4, fg, bg, strings.ReplaceAll(text, "\t", "    ")) + paint(2, ink, base, "")
	}
	return out
}

func (o *overview) providerLabel() string {
	if os.Getenv("JMUX_WORKTREE") != "" {
		return "custom adapter"
	}
	return providerName(o.agent)
}

func (o *overview) View() tea.View {
	if a := o.direct; a != nil && a.blocked == nil && a.view.Content != "" {
		return a.view
	}
	w, h := o.width, o.height
	var lines []string
	if w < 38 || h < 8 {
		lines = []string{paint(w, blue, base, " jmux · enlarge terminal")}
	} else if o.handoff != nil {
		lines = []string{o.handoff.view(w, h)}
	} else if o.processes != nil {
		lines = []string{o.processes.view(w, h)}
	} else if o.help {
		lines = o.helpLines(w, h)
	} else if o.draft != nil {
		lines = []string{o.draft.view(w, h)}
	} else if o.pulls != nil {
		lines = []string{o.pulls.view(w, h)}
	} else {
		title := fmt.Sprintf("  ▰ jmux   %d workspaces", len(o.rows))
		if len(o.rows) == 1 {
			title = "  ▰ jmux   1 workspace"
		}
		if o.summary != "" {
			title += "    ·    " + o.summary
		}
		provider := "  " + o.providerLabel() + "  Ctrl+P"
		pins, fg, bg := " ★ Pins  Ctrl+B", gold, sidebar
		if o.pinsOnly {
			pins, fg, bg = " All    Ctrl+B", base, gold
			title = fmt.Sprintf("  ▰ jmux   Pins   %d", len(o.rows))
		}
		if o.direct != nil {
			pins, fg, provider = " ", cyan, "  Esc back"
		} else if w < 64 {
			title = fmt.Sprintf("  ▰ jmux  %d", len(o.rows))
			provider = " " + o.providerLabel() + " ^P"
		}
		pw := min(w-13-16, ansi.StringWidth(provider)+2)
		lines = append(lines, paint(w-pw-16, blue, sidebar, title)+paint(16, fg, bg, pins)+paint(pw, cyan, sidebar, provider))
		if o.mode != "" {
			label := map[string]string{"search": "/", "branch": "New branch", "task": "Task ID and title"}[o.mode]
			lines = append(lines, paint(w, bright, selected, "  "+label+"  "+o.input+"▏"))
		} else if o.query != "" {
			lines = append(lines, paint(w, cyan, surface, "  Filter   "+o.query+"    ·    Esc clear"))
		}
		panelWidth, panelHeight := o.panelSize()
		panel := o.panel(panelWidth, panelHeight)
		if panelWidth < w {
			rail := o.rail(w-panelWidth-1, panelHeight)
			for j := range panelHeight {
				lines = append(lines, rail[j]+paint(1, rule, base, "│")+panel[j])
			}
		} else {
			lines = append(lines, o.rail(w, o.bodyHeight()-panelHeight)...)
			lines = append(lines, panel...)
		}
		lines = append(lines, o.footer(w))
	}
	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	if o.direct != nil {
		o.direct.view = v
	}
	return v
}

func (o *overview) footer(w int) string {
	if o.direct != nil {
		if err := o.direct.blocked; err != nil {
			return paint(w, red, sidebar, "  Input paused · Esc back    "+err.Error())
		}
		return paint(w, base, cyan, "  INPUT    Esc back    Enter submit    Ctrl+] send Esc")
	}
	if o.closing != "" {
		return paint(w, red, sidebar, "  y close / n cancel    Stop all panes in "+o.selectedEntry().session+"?")
	}
	if o.message != "" {
		return paint(w, gold, sidebar, "  "+o.message)
	}
	if o.mode == "search" {
		return paint(w, cyan, sidebar, "  Enter apply   Esc cancel   ^W clear")
	}
	if o.mode != "" {
		return paint(w, blue, sidebar, "  Enter save   Esc cancel")
	}
	accent := blue
	var keys []shortcut
	switch {
	case o.focus == focusOutput:
		accent = cyan
		keys = []shortcut{{"h", "sidebar"}, {"j/k", "scroll"}, {"↵", "type"}}
		if len(o.detail.changes) > 0 {
			keys = append(keys, shortcut{"l", "changes"})
		}
		keys = append(keys, shortcut{"Esc", "back"}, shortcut{"i", "implement"}, shortcut{"r", "review"}, shortcut{"b", "branch diff"}, shortcut{"c", "create PR"})
	case o.focus == focusChanges:
		accent = cyan
		left := "sidebar"
		if o.detail.agentPane != "" {
			left = "agent"
		}
		keys = []shortcut{{"h", left}, {"j/k", "files"}, {"[ ]", "hunk"}, {"^D/U", "scroll"}, {"b", "branch"}, {"i/r", "agents"}, {"c", "create PR"}, {"Esc", "back"}}
	case len(o.rows) == 0:
		keys = []shortcut{{"Ctrl+W", "clear"}, {"Esc", "back"}}
	default:
		if o.pinsOnly {
			accent = gold
		}
		keys = []shortcut{{"j/k", "select"}}
		if o.detail.agentPane != "" {
			keys = append(keys, shortcut{"l", "agent"})
		} else if len(o.detail.changes) > 0 {
			keys = append(keys, shortcut{"l", "changes"})
		}
		if o.rows[o.index].session != "" {
			keys = append(keys, shortcut{"i", "implement"}, shortcut{"r", "review"}, shortcut{"c", "create PR"}, shortcut{"b", "branch diff"}, shortcut{"↵", "jump"}, shortcut{"X", "close session"}, shortcut{"H", "handoff"}, shortcut{"/", "search"}, shortcut{"Esc", "back"}, shortcut{"^R", "reviewer"}, shortcut{"^E", "Neovim"}, shortcut{"^V", "CodeDiff"}, shortcut{"^X", "LazyGit"}, shortcut{"^Y", "draft"})
		} else {
			keys = append(keys, shortcut{"↵", "open"}, shortcut{"i", "start agent"}, shortcut{"b", "branch diff"}, shortcut{"c", "create PR"}, shortcut{"/", "search"}, shortcut{"Esc", "back"})
		}
		keys = append(keys, shortcut{"^N", "branch"}, shortcut{"^T", "task"}, shortcut{"^O", "PRs"}, shortcut{"^G", "refresh"})
	}
	var line strings.Builder
	space := w - 9
	for _, k := range keys {
		if w >= 80 && strings.HasPrefix(k.key, "^") {
			k.key = "Ctrl+" + k.key[1:]
		}
		key, label := "  "+k.key, " "+k.action+" "
		kw, lw := ansi.StringWidth(key), ansi.StringWidth(label)
		if kw+lw > space {
			break
		}
		line.WriteString(paint(kw, accent, sidebar, key))
		line.WriteString(paint(lw, ink, sidebar, label))
		space -= kw + lw
	}
	return line.String() + paint(space, ink, sidebar, "") + paint(2, accent, sidebar, " ?") + paint(7, ink, sidebar, " help")
}
