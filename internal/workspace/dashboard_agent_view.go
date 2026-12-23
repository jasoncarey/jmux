package workspace

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/jasoncarey/jmux/internal/attention"
)

const (
	rose   shade = 0xf38ba8
	butter shade = 0xf9e2af
)

func agentState(run attention.Run) (string, shade) {
	state := agentLabel(run.StateLabel())
	switch run.State {
	case "permission":
		return "! " + state, peach
	case "reply":
		return "● " + state, mauve
	case "working", "running":
		return "▶ " + state, mint
	case "idle":
		return "◌ " + state, sky
	case "failed", "timeout":
		return "× " + state, rose
	case "interrupted":
		return "– " + state, peach
	default:
		return "? " + state, butter
	}
}

func (d *dashboard) agentHeading(w int) string {
	title := fmt.Sprintf(" Agents  (%d)", len(d.lists[agentsList].rows))
	var line strings.Builder
	line.WriteString(tint(len(title), lavender, title))
	left := w - len(title)
	totals := make(map[string]int)
	var states []attention.Run
	for _, row := range d.lists[agentsList].rows {
		name := agentLabel(row.run.StateLabel())
		if totals[name] == 0 {
			states = append(states, row.run)
		}
		totals[name]++
	}
	slices.SortStableFunc(states, attention.Run.ComparePriority)
	for _, run := range states {
		name := agentLabel(run.StateLabel())
		text := fmt.Sprintf("%d %s", totals[name], name)
		if left < 3+len(text) {
			break
		}
		_, color := agentState(run)
		line.WriteString(tint(3, label, " · ") + tint(len(text), color, text))
		left -= 3 + len(text)
	}
	return line.String() + tint(left, label, "")
}

// Only agents are selectable. Reserve room for the project heading even
// when the visible list starts in the middle of a long group.
func (d *dashboard) agentList(width, height int) []string {
	agents := &d.lists[agentsList]
	start, used := agents.index, 2
	for start > 0 {
		cost := 1
		if agents.rows[start-1].parent != agents.rows[start].parent {
			cost++
		}
		if used+cost > height {
			break
		}
		used += cost
		start--
	}
	var lines []string
	for i := start; i < len(agents.rows) && len(lines) < height; i++ {
		r := agents.rows[i]
		if i == start || r.parent != agents.rows[i-1].parent {
			if len(lines)+2 > height {
				break
			}
			title := r.parent
			if filepath.IsAbs(title) {
				title = filepath.Base(title)
			}
			n := min(width, ansi.StringWidth(clean(title))+3)
			lines = append(lines, tint(n, lavender, " "+title)+tint(width-n, border, strings.Repeat("─", max(0, width-n-1))))
		}
		lines = append(lines, d.agentLine(i, width))
	}
	return lines
}

func (d *dashboard) agentLine(i, width int) string {
	r := d.lists[agentsList].rows[i]
	mark := ""
	if d.list == agentsList && i == d.lists[agentsList].index {
		mark = " ▌"
	}
	left := tint(4, peach, mark) + tint(8, agentTint(r.app), providerName(r.app))
	badge, color := agentState(r.run)
	right := tint(15, color, " "+badge)
	if width >= 48 && r.run.Changed > 0 {
		right += tint(6, label, fmt.Sprintf("%5s ", agentAge(r.run.Changed)))
	}
	space := width - ansi.StringWidth(left) - ansi.StringWidth(right)
	if r.run.Reviewer {
		role := "reviewer"
		if space < 9 {
			role = "rev"
		}
		n := min(space, len(role)+1)
		right = tint(n, label, role) + right
		space -= n
	}
	if d.live.Panes[r.run.Pane].Question {
		title := cmp.Or(d.questionTitles[r.run.Conversation], r.title)
		return left + tint(space, butter, "? "+title) + right
	}
	return left + tint(space, bodyText, r.branch) + right
}

func agentAge(changed float64) string {
	elapsed := max(0, time.Since(time.Unix(int64(changed), 0)))
	switch {
	case elapsed >= 24*time.Hour:
		return fmt.Sprintf("%dd", elapsed/(24*time.Hour))
	case elapsed >= time.Hour:
		return fmt.Sprintf("%dh", elapsed/time.Hour)
	case elapsed >= time.Minute:
		return fmt.Sprintf("%dm", elapsed/time.Minute)
	default:
		return fmt.Sprintf("%ds", elapsed/time.Second)
	}
}

func agentLabel(state string) string {
	switch state {
	case "permission":
		return "approval"
	case "reply":
		return "unread"
	}
	return state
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
