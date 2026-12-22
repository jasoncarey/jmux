package workspace

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/jasoncarey/jmux/internal/attention"
	"github.com/jasoncarey/jmux/internal/transcript"
)

func TestDashboardAgentOrderAndSelection(t *testing.T) {
	d := dashboard{live: attention.Snapshot{
		Panes: map[string]attention.Pane{"%1": {Name: "api"}, "%2": {Name: "api"}, "%3": {Name: "app"}},
		Runs: []attention.Run{
			{ID: "review", Pane: "%2", Provider: "codex", State: "working", Reviewer: true},
			{ID: "check", Pane: "%3", Command: "make test", State: "failed"},
			{ID: "main", Pane: "%1", Provider: "claude", State: "working"},
		},
	}}
	d.filter("")
	if len(d.rows) != 2 || d.current().key != "main" {
		t.Fatal(d.rows)
	}
	d.live.Runs[0].State = "permission"
	d.filter(d.current().key)
	if d.rows[0].key != "review" || d.current().key != "main" {
		t.Fatal(d.rows)
	}
	d.query = "api codex"
	d.filter("")
	if len(d.rows) != 1 || d.current().key != "review" {
		t.Fatal(d.rows)
	}
	d.inspect(true)
	d.Update(dashboardPreview{generation: 0, screen: "stale"})
	if d.preview.screen != "" {
		t.Fatal("accepted stale preview")
	}
}

func TestDashboardLayout(t *testing.T) {
	d := dashboard{history: true, conversations: []transcript.Conversation{{Provider: "codex", Title: "Fix 税 totals", Directory: "/code/api", ID: "demo"}}}
	d.filter("")
	d.preview.messages = []transcript.Message{{Role: "user", Text: "first turn\x1b]52;c;hidden\a"}, {Role: "assistant", Text: strings.Repeat("line\n", 60) + "last turn"}}
	for _, size := range [][2]int{{34, 16}, {56, 19}, {80, 24}, {136, 36}} {
		d.width, d.height = size[0], size[1]
		d.offset = 0
		screen := ansi.Strip(d.View().Content)
		if !strings.Contains(screen, "last turn") || strings.Contains(screen, "first turn") {
			t.Fatal(screen)
		}
		lines := strings.Split(screen, "\n")
		if len(lines) != d.height {
			t.Fatal(screen)
		}
		for _, line := range lines {
			if ansi.StringWidth(line) != d.width {
				t.Fatalf("width %d want %d: %q", ansi.StringWidth(line), d.width, line)
			}
		}
		d.key(tea.KeyPressMsg{Code: tea.KeyHome})
		screen = ansi.Strip(d.View().Content)
		if !strings.Contains(screen, "first turn") || strings.Contains(screen, "hidden") {
			t.Fatal(screen)
		}
	}
}

func TestResumedCodexAwaitsHook(t *testing.T) {
	r := attention.Run{Provider: "codex", State: "unconfirmed", Conversation: "saved"}
	if !r.WaitingForFirstHook() || r.Pending() {
		t.Fatal(r.Detail())
	}
}
