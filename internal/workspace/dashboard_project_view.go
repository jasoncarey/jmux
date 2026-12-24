package workspace

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func (d *dashboard) projectLine(i, width int, mark string) string {
	projects := &d.lists[projectsList]
	row := projects.rows[i]
	name, fg := row.title, lavender
	edge := "  "
	edgeColor := mauve
	if row.parent != "" {
		fg, edgeColor = bodyText, label
		edge = "  └─ "
		if i+1 < len(projects.rows) && projects.rows[i+1].parent == row.parent {
			edge = "  ├─ "
		}
	} else if row.hasChildren {
		edge = "▾ "
		if d.folded[row.path] && projects.query == "" {
			edge = "▸ "
		}
	}
	status, color := "", mint
	if session := projectSession(d.live, row.path); session != "" {
		status = "open"
		if row.parent != "" {
			edgeColor = mint
		}
		for _, run := range d.live.Runs {
			if d.live.Panes[run.Pane].Session != session || run.Command != "" {
				continue
			}
			status, color = agentState(run)
			break
		}
	}
	left := tint(3, peach, mark) + tint(ansi.StringWidth(edge), edgeColor, edge)
	available := width - ansi.StringWidth(left) - ansi.StringWidth(status) - 2
	nameWidth := min(available, ansi.StringWidth(clean(name)))
	branch := ""
	if row.branch != "" {
		branch = "  ·  " + row.branch
	}
	if d.list == projectsList && i == projects.index {
		fg = peach
	}
	return left + tint(nameWidth, fg, name) + tint(available-nameWidth, sky, branch) + tint(ansi.StringWidth(status)+2, color, " "+status)
}

type projectCard struct {
	width, height int
	lines         []string
}

func (card *projectCard) line(color shade, text string) {
	card.lines = append(card.lines, tint(card.width, color, " "+text))
}

func (card *projectCard) field(key string, color shade, text string) {
	card.lines = append(card.lines, tint(11, label, " "+key)+tint(card.width-11, color, text))
}

func (d *dashboard) cardBox(number int, card projectCard) []string {
	start := 0
	if d.detail == number {
		start = min(d.cardOffset, max(0, len(card.lines)-card.height))
	}
	lines := card.lines[start:]
	if number == notesBox && d.preview.notes != "" {
		// Format only the visible rows of a long note.
		card.lines = nil
		for _, text := range lines[:min(card.height, len(lines))] {
			card.line(bodyText, text)
		}
		lines = card.lines
	}
	return d.numberedBox(number, lines, card.width+2, card.height+2)
}

func (d *dashboard) projectBox(w, h int) []string {
	var out []string
	for i, card := range d.projectCards(w, h) {
		if card.height == 0 {
			continue
		}
		if len(out) > 0 && h >= 26 {
			out = append(out, tint(w, label, ""))
		}
		out = append(out, d.cardBox(detailsBox+i, card)...)
	}
	return out
}

func (d *dashboard) projectCards(w, h int) [3]projectCard {
	details := d.projectDetails(w)
	notes := d.projectNotes(w)
	available := h - 6 // Three pairs of borders.
	if h >= 26 {
		available -= 2
	}
	notes.height = min(len(notes.lines), max(1, available/4))
	available -= notes.height
	details.height = min(len(details.lines), available/2)
	// A short, stacked terminal fits only two cards with content.
	if h < 9 {
		available += 2
		details.height = 0
		if d.detail == detailsBox {
			details.height = available
		}
	}
	history := projectCard{width: w - 2, height: available - details.height}
	if history.height > 0 {
		d.projectHistory(&history)
	}
	return [3]projectCard{details, history, notes}
}

func (d *dashboard) projectDetails(w int) projectCard {
	row := d.current()
	card := projectCard{width: w - 2}
	line, field := card.line, card.field
	if row.key == "" {
		if d.list == agentsList {
			line(lavender, "Agents")
			if d.active().query == "" {
				line(label, "Start an agent with jmux run codex or jmux run claude.")
			}
		} else {
			line(lavender, "Projects")
			if d.active().query == "" {
				line(label, "Press Ctrl-N to pin a Git checkout.")
			}
		}
		return card
	}
	name, branch := row.title, row.branch
	if d.list == agentsList {
		name = filepath.Base(cmp.Or(row.parent, row.path, row.title))
	} else if row.parent != "" {
		name, branch = filepath.Base(row.parent), row.title
	}
	line(lavender, name)
	if d.deleting != nil {
		line(rose, "Deletes ignored files too.")
	}
	if branch != "" {
		line(sky, branch)
	}
	line(label, shortDir(row.path))
	line(label, "")
	pane := projectPane(d.live, row.path)
	if d.list == agentsList {
		pane = d.live.Panes[row.run.Pane]
	}
	session := pane.Session
	switch {
	case row.bare():
		field("State", mauve, "Bare repository")
	case session == "":
		field("State", label, "○ Closed")
		agent := cmp.Or(os.Getenv("JMUX_PROVIDER"), "claude")
		field("On open", agentTint(agent), providerName(agent))
	default:
		state := "● Open   ·   detached"
		if pane.Attached {
			state = "● Open   ·   attached"
		}
		field("State", mint, state)
		field("Session", bodyText, pane.Name)
		if pane.Created > 0 {
			field("Created", bodyText, time.Unix(pane.Created, 0).Format("02 Jan 2006  15:04"))
		}
		for _, run := range d.live.Runs {
			if d.live.Panes[run.Pane].Session != session || run.Command != "" || pane.Question {
				continue
			}
			role := "Agent"
			if run.Reviewer {
				role = "Reviewer"
			}
			badge, color := agentState(run)
			field(role, color, providerName(run.Provider)+"   ·   "+badge)
		}
	}
	for _, run := range d.live.Runs {
		if p := d.live.Panes[run.Pane]; p.Question && p.Path == row.path && run.Command == "" {
			badge, color := agentState(run)
			field("Question", color, "Claude "+run.Pane+"   ·   "+badge)
		}
	}
	if row.hasChildren {
		count, open := 0, 0
		for _, tree := range d.trees {
			if tree.root == row.path && tree.path != tree.root {
				count++
				if projectSession(d.live, tree.path) != "" {
					open++
				}
			}
		}
		field("Linked", mauve, fmt.Sprintf("%d of %d open", open, count))
	}
	return card
}

func (d *dashboard) projectHistory(card *projectCard) {
	height := card.height
	line, field := card.line, card.field
	width := card.width
	row := d.current()
	c := d.preview.thread
	switch {
	case d.preview.err != nil:
		line(peach, "Conversation unavailable")
	case d.preview.screen != "":
		line(lavender, "Live pane")
		lines := d.previewLines(width - 2)
		if d.detail != conversationBox {
			lines = lines[max(0, len(lines)-height+1):]
		}
		for _, l := range lines {
			line(l.color, l.text)
		}
	case c.ID == "":
		line(lavender, "Conversations")
		if d.loading || d.inspecting {
			line(label, "Reading local history…")
		} else if row.key != "" {
			line(label, "No saved conversations for this checkout.")
			d.otherSessions(card, row, height)
		}
	default:
		title := "Latest conversation"
		run := row.run
		if d.list == projectsList {
			run = d.projectAgent(row.path)
		}
		if d.list == agentsList || (run.Conversation == c.ID && run.Provider == c.Provider) {
			title = "Live conversation"
		}
		line(lavender, title)
		who := providerName(c.Provider)
		if d.preview.Model != "" {
			who += "  ·  " + d.preview.Model
		}
		line(agentTint(c.Provider), who)
		field("Updated", bodyText, c.Updated.Format("02 Jan 2006  15:04"))
		usage := d.preview.Usage
		if tokens := d.preview.tokenText(); tokens != "" {
			field("Tokens", mint, tokens)
			if usage.Input > 0 && usage.Cached > 0 && usage.Cached <= usage.Input {
				fraction := float64(usage.Cached) / float64(usage.Input)
				size := min(22, width-20)
				n := int(float64(size)*fraction + 0.5)
				field("Cached in", sky, strings.Repeat("━", n)+strings.Repeat("·", size-n)+fmt.Sprintf(" %.0f%%", 100*fraction))
			}
		}
		var question, answer string
		for _, msg := range slices.Backward(d.preview.Messages) {
			if msg.Role == "user" {
				question = msg.Text
				break
			}
			if answer == "" {
				answer = msg.Text
			}
		}
		for _, part := range []struct {
			title, text string
			color       shade
			limit       int
		}{
			{"You", question, peach, 3}, {providerName(c.Provider), answer, agentTint(c.Provider), 7},
		} {
			if part.text == "" {
				continue
			}
			remaining := height - len(card.lines) - 2
			if d.detail != conversationBox && remaining < 1 {
				continue
			}
			line(label, "")
			line(part.color, part.title)
			text := strings.Join(strings.Fields(compactLinks(ansi.Strip(part.text))), " ")
			wrapped := strings.Split(ansi.Wrap(text, width-2, ""), "\n")
			n := len(wrapped)
			if d.detail != conversationBox {
				n = min(n, remaining, part.limit)
			}
			if n < len(wrapped) {
				wrapped[n-1] = ansi.Truncate(wrapped[n-1], width-3, "") + "…"
			}
			for _, s := range wrapped[:n] {
				line(bodyText, s)
			}
		}
	}
}

func (d *dashboard) otherSessions(card *projectCard, row dashboardRow, height int) {
	var branches []string
	for _, tree := range d.trees {
		if tree.root == cmp.Or(row.parent, row.path) && tree.path != row.path && projectSession(d.live, tree.path) != "" {
			branches = append(branches, tree.branch)
		}
	}
	if len(branches) == 0 || len(card.lines)+3 > height {
		return
	}
	slices.Sort(branches)
	card.line(label, "")
	card.line(lavender, "Other open checkouts")
	for _, branch := range branches[:min(len(branches), height-len(card.lines))] {
		card.line(mint, "● "+branch)
	}
}
