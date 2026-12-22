package workspace

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/jasoncarey/jmux/internal/transcript"
)

var historyProviders = [...]string{"", "claude", "codex"}

func (d *dashboard) historyHeading(width int) string {
	var line strings.Builder
	names := [...]string{"All", "Claude", "Codex"}
	if len(fmt.Sprintf("  All %d  Claude %d  Codex %d", d.counts[""], d.counts["claude"], d.counts["codex"])) > width {
		names = [...]string{"All", "Cl", "Cx"}
	}
	for i, app := range historyProviders {
		mark, color := " ", label
		if i == d.providerIndex {
			mark, color = "▶", lavender
			if app != "" {
				color = agentTint(app)
			}
		}
		text := fmt.Sprintf(" %s%s %d", mark, names[i], d.counts[app])
		n := min(width, ansi.StringWidth(text))
		line.WriteString(tint(n, color, text))
		width -= n
	}
	return line.String() + tint(width, label, "")
}

type limitsMsg map[string]transcript.Limits

func (d *dashboard) readLimits() tea.Cmd {
	history := d.conversations
	d.limitsChecked = time.Now()
	return func() tea.Msg {
		return limitsMsg{"claude": transcript.ClaudeLimits(), "codex": transcript.CodexLimits(history)}
	}
}

func (d *dashboard) accountLines(width int) []string {
	now := time.Now()
	name, short, week := 9, 8, 8
	heading, fiveTitle, weekTitle := " Account", "5h left", "7d left"
	if width >= 52 {
		name, short, week = 15, 14, 18
		heading, fiveTitle, weekTitle = " Account left", "5h · resets", "7d · resets"
	}
	age := width - name - short - week
	header := tint(name, lavender, heading) + tint(short, label, fiveTitle) + tint(week, label, weekTitle) + tint(age, label, "Seen")
	lines := []string{tint(width, border, strings.Repeat("─", width)), header}
	for _, app := range historyProviders[1:] {
		q := d.limits[app]
		line := tint(name, agentTint(app), " "+providerName(app))
		_, five := q.FiveHour.Remaining(now)
		_, weekly := q.Weekly.Remaining(now)
		if !five && !weekly {
			lines = append(lines, line+tint(width-name, label, "No current snapshot"))
			continue
		}
		line += windowText(q.FiveHour, now, short, "15:04")
		line += windowText(q.Weekly, now, week, "Mon 15:04")
		lines = append(lines, line+tint(age, label, agentAge(float64(q.Seen.Unix()))))
	}
	return lines
}

func windowText(window transcript.Window, now time.Time, width int, layout string) string {
	left, ok := window.Remaining(now)
	if !ok {
		return tint(width, label, "   —")
	}
	color := mint
	if left <= 10 {
		color = rose
	} else if left <= 25 {
		color = peach
	}
	text := fmt.Sprintf("%3.0f%%", left)
	if left > 0 && left < 1 {
		text = " <1%"
	}
	reset := ""
	if width > 8 {
		reset = "  " + time.Unix(window.Reset, 0).Format(layout)
	}
	return tint(4, color, text) + tint(width-4, label, reset)
}
