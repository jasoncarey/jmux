package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	if len(d.active().rows) != 2 || d.current().key != "main" {
		t.Fatal(d.active().rows)
	}
	d.live.Runs[0].State = "permission"
	d.filter(d.current().key)
	if d.active().rows[0].key != "review" || d.current().key != "main" {
		t.Fatal(d.active().rows)
	}
	d.active().query = "api codex"
	d.filter("")
	if len(d.active().rows) != 1 || d.current().key != "review" {
		t.Fatal(d.active().rows)
	}
	d.inspect(true)
	d.Update(dashboardPreview{generation: 0, screen: "stale"})
	if d.preview.screen != "" {
		t.Fatal("accepted stale preview")
	}
}

func TestDashboardTypingAndNavigation(t *testing.T) {
	d := dashboard{live: attention.Snapshot{
		Panes: map[string]attention.Pane{"%1": {Name: "jmux"}, "%2": {Name: "jmux"}, "%3": {Name: "api"}},
		Runs: []attention.Run{
			{ID: "one", Pane: "%1", Provider: "codex"},
			{ID: "two", Pane: "%2", Provider: "claude"},
			{ID: "three", Pane: "%3", Provider: "claude"},
		},
	}}
	d.filter("")
	for _, r := range "jmux" {
		d.key(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if len(d.active().rows) != 2 || d.active().query != "jmux" {
		t.Fatal(d.active().query, d.active().rows)
	}
	first := d.current().key
	d.key(tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl})
	if d.current().key == first || d.active().query != "jmux" {
		t.Fatal(d.current(), d.active().query)
	}
	d.key(tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl})
	if d.current().key != first {
		t.Fatal(d.current())
	}
	d.key(tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	if !d.reading {
		t.Fatal("expected reader")
	}
	d.key(tea.KeyPressMsg{Code: 'h', Mod: tea.ModCtrl})
	if d.reading || d.active().query != "jmux" {
		t.Fatal("expected filtered list")
	}
	d.key(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	d.Update(tea.PasteMsg{Content: "codex"})
	if len(d.active().rows) != 1 || d.current().key != "one" || d.active().query != "jmux codex" {
		t.Fatal(d.active().rows, d.active().query)
	}
	d.key(tea.KeyPressMsg{Code: tea.KeyEsc})
	if d.active().query != "" || len(d.active().rows) != 3 {
		t.Fatal(d.active().rows, d.active().query)
	}

	d.list = projectsList
	d.pins = []string{"/api", "/cnxqjrk123"}
	d.filter("")
	for _, r := range "cnxqjrk123z" {
		d.key(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if d.list != projectsList || d.adding || d.removing || len(d.active().rows) != 0 {
		t.Fatal(d.active().rows, d.active().query)
	}
	d.key(tea.KeyPressMsg{Code: tea.KeyBackspace})
	if d.current().path != "/cnxqjrk123" {
		t.Fatal(d.active().rows, d.active().query)
	}
	d.key(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	if d.active().query != "" || len(d.active().rows) != 2 {
		t.Fatal(d.active().rows, d.active().query)
	}
}

func TestDashboardLayout(t *testing.T) {
	d := dashboard{list: historyList, conversations: []transcript.Conversation{{Provider: "codex", Title: "Fix 税 totals", Directory: "/code/api", ID: "demo"}}}
	d.filter("")
	d.preview.Messages = []transcript.Message{{Role: "user", Text: "first turn\x1b]52;c;hidden\a"}, {Role: "assistant", Text: strings.Repeat("line\n", 60) + "last turn"}}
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

func TestConversationProvidersAndAccountLimits(t *testing.T) {
	now := time.Now()
	used := 34.0
	q := transcript.Limits{Seen: now, Weekly: transcript.Window{Used: &used, Reset: now.Add(time.Hour).Unix()}}
	d := dashboard{list: historyList, width: 140, height: 26, project: "/api",
		limits: limitsMsg{"codex": q}, conversations: []transcript.Conversation{
			{Provider: "codex", ID: "1", Directory: "/api", Title: "Fix totals", Updated: now.Add(-2 * time.Hour)},
			{Provider: "claude", ID: "2", Directory: "/api", Title: "Check totals", Updated: now},
			{Provider: "codex", ID: "3", Directory: "/other", Title: "More totals", Updated: now},
		}}
	d.filter("")
	screen := ansi.Strip(d.View().Content)
	for _, want := range []string{"▶All 2", "Claude 1", "Codex 1", "2h", "Updated", "66%", "7d · resets"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("missing %q in %s", want, screen)
		}
	}
	d.key(tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	screen = ansi.Strip(d.View().Content)
	if len(d.active().rows) != 1 || d.current().app != "claude" || !strings.Contains(screen, "66%") || strings.Contains(screen, "Fix totals") {
		t.Fatal(screen)
	}
	d.key(tea.KeyPressMsg{Code: 'f', Text: "f"})
	d.Update(tea.PasteMsg{Content: "ignored"})
	if d.active().query != "" {
		t.Fatal("conversation search should require /")
	}
	d.key(tea.KeyPressMsg{Code: '/', Text: "/"})
	d.Update(tea.PasteMsg{Content: "fix"})
	d.key(tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(d.active().rows) != 0 || d.counts["claude"] != 0 || d.counts["codex"] != 1 {
		t.Fatal(d.counts)
	}
	d.key(tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	if d.current().key != "codex/1" {
		t.Fatal(d.active().rows)
	}
	d.key(tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	if d.providerIndex != 0 || d.current().key != "codex/1" {
		t.Fatal(d.active().rows)
	}
}

func TestResumedCodexAwaitsHook(t *testing.T) {
	r := attention.Run{Provider: "codex", State: "unconfirmed", Conversation: "saved"}
	if !r.WaitingForFirstHook() || r.Pending() {
		t.Fatal(r.Detail())
	}
}

func TestDashboardReading(t *testing.T) {
	const link = "https://github.com/example/api/blob/0123456789/src/billing/total.ts#L72"
	d := dashboard{width: 112, height: 24}
	d.active().rows = []dashboardRow{{key: "main", app: "codex", title: "api", path: "/api", run: attention.Run{Pane: "%5", State: "idle", Changed: 1700000000}}}
	d.preview.thread = transcript.Conversation{ID: "live", Provider: "codex"}
	d.preview.Messages = []transcript.Message{
		{Role: "user", Text: "Has the fix landed?"},
		{Role: "assistant", Text: "Yes, [#8542](https://github.com/example/api/pull/8542) has merged.\n\nSee " + link + " for details."},
	}
	screen := ansi.Strip(d.View().Content)
	if !strings.Contains(screen, "total.ts:72") || !strings.Contains(screen, "Yes, #8542") || strings.Contains(screen, "https:") {
		t.Fatal(screen)
	}
	d.key(tea.KeyPressMsg{Code: tea.KeySpace})
	if !strings.Contains(ansi.Strip(d.View().Content), link) {
		t.Fatal("reader lost original link")
	}
	d.key(tea.KeyPressMsg{Code: tea.KeyEsc})
	if d.reading {
		t.Fatal("Esc did not return to the list")
	}
}

func TestDashboardSizes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, tab := range []int{agentsList, projectsList, historyList} {
		d := dashboard{list: tab}
		d.active().rows = []dashboardRow{{key: "x", app: "claude", title: "fix 税", path: "/api"}}
		for _, size := range [][2]int{{34, 16}, {51, 20}, {52, 20}, {79, 21}, {80, 16}, {98, 24}, {150, 43}} {
			d.width, d.height = size[0], size[1]
			lines := strings.Split(ansi.Strip(d.View().Content), "\n")
			if len(lines) != d.height {
				t.Fatal(size, lines)
			}
			for _, line := range lines {
				if ansi.StringWidth(line) != d.width {
					t.Fatalf("%d %v width %d: %q", tab, size, ansi.StringWidth(line), line)
				}
			}
		}
	}
}

func TestDashboardPins(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	file := filepath.Join(home, "pins.local")
	link := filepath.Join(home, "pins")
	t.Setenv("JMUX_PINS", link)
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	const original = "# keep\n~/app # project\n~/other"
	if err := os.WriteFile(file, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(home, "app")
	if err := updatePin(app, false); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != original {
		t.Fatal(string(data), err)
	}
	if err := updatePin(app, true); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "# keep\n~/other" {
		t.Fatal(string(data), err)
	}
	if err := updatePin(app, false); err != nil {
		t.Fatal(err)
	}
	if paths, err := pinnedPaths(); err != nil || len(paths) != 2 || paths[1] != app {
		t.Fatal(paths, err)
	}
}

func TestDashboardProjectWorktrees(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(home, "api")
	fix := filepath.Join(home, "checkout")
	detached := filepath.Join(home, "snapshot")
	other := filepath.Join(home, "web")
	d := dashboard{
		list: projectsList, width: 100, height: 20,
		pins: []string{root, detached, other},
		trees: map[string]item{
			root:     {root: root, path: root, branch: "main"},
			fix:      {root: root, path: fix, branch: "fix/refunds"},
			detached: {root: root, path: detached, branch: "detached@123abcd"},
		},
	}
	d.filter("")
	screen := ansi.Strip(d.View().Content)
	if len(d.active().rows) != 4 || d.active().rows[1].path != detached || d.active().rows[2].path != fix || d.active().rows[3].path != other ||
		!strings.Contains(screen, "Projects  (2)") || !strings.Contains(screen, "▾ api  ·  main") || !strings.Contains(screen, "└─ fix/refunds") {
		t.Fatal(screen)
	}
	d.key(tea.KeyPressMsg{Code: 'h', Mod: tea.ModCtrl})
	if len(d.active().rows) != 2 || d.current().path != root {
		t.Fatal(d.active().rows)
	}
	d.active().query = "api refunds"
	d.filter("")
	if len(d.active().rows) != 2 || d.active().rows[0].path != root || d.current().path != fix {
		t.Fatal(d.active().rows)
	}
	d.key(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	if d.removing {
		t.Fatal("automatic worktree offered unpin")
	}
	d.key(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	if d.deleting == nil || d.deleting.path != fix || d.deleting.root != root {
		t.Fatal("expected confirmation for the selected linked worktree")
	}
	d.key(tea.KeyPressMsg{Code: 'y', Text: "y"})
	d.key(tea.KeyPressMsg{Code: tea.KeyEnter})
	if d.deleting != nil || d.notice != "" || d.current().path != fix {
		t.Fatal("incomplete confirmation should cancel deletion")
	}
	d.key(tea.KeyPressMsg{Code: 'h', Mod: tea.ModCtrl})
	if d.current().path != root {
		t.Fatal(d.active().rows)
	}
	d.active().query = ""
	d.key(tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	if len(d.active().rows) != 4 {
		t.Fatal(d.active().rows)
	}
	d.filter(fix)
	d.key(tea.KeyPressMsg{Code: tea.KeySpace})
	if len(d.active().rows) != 2 || d.current().path != root {
		t.Fatal(d.active().rows)
	}
	d.key(tea.KeyPressMsg{Code: tea.KeySpace})
	if len(d.active().rows) != 4 {
		t.Fatal(d.active().rows)
	}
	d.conversations = []transcript.Conversation{
		{Directory: root, ID: "root"}, {Directory: fix, ID: "child"}, {Directory: other, ID: "other"},
	}
	d.key(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
	if len(d.active().rows) != 2 || d.active().rows[1].path != fix {
		t.Fatal(d.active().rows)
	}
	d.project = fix
	d.filter("")
	if len(d.active().rows) != 1 || d.current().path != fix {
		t.Fatal(d.active().rows)
	}
}

func TestDashboardBareProject(t *testing.T) {
	d := dashboard{list: projectsList, pins: []string{"/api.git"}, trees: map[string]item{
		"/checkout": {root: "/api.git", path: "/checkout", branch: "feature"},
	}}
	d.filter("")
	d.key(tea.KeyPressMsg{Code: 'h', Mod: tea.ModCtrl})
	if len(d.active().rows) != 1 || !d.current().bare() {
		t.Fatal(d.active().rows)
	}
	d.key(tea.KeyPressMsg{Code: tea.KeyEnter})
	if d.current().path != "/checkout" {
		t.Fatal(d.active().rows)
	}
}

func TestProjectActivity(t *testing.T) {
	d := dashboard{list: projectsList, width: 116, height: 34,
		live: attention.Snapshot{
			Panes: map[string]attention.Pane{
				"%1": {Session: "$1", Name: "billing", Path: "/api", Created: 1700000000, Attached: true},
				"%2": {Session: "$1", Name: "billing", Path: "/api", Created: 1700000000, Attached: true},
			},
			Runs: []attention.Run{
				{Pane: "%2", Provider: "claude", Conversation: "review", State: "permission", Reviewer: true},
				{Pane: "%1", Provider: "codex", Conversation: "live", State: "working"},
			},
		},
	}
	d.active().rows = []dashboardRow{{key: "/api", path: "/api", title: "api", branch: "main"}}
	d.preview.thread = transcript.Conversation{Provider: "codex", ID: "live", Directory: "/api"}
	d.preview.Model = "demo"
	d.preview.Usage = transcript.Usage{Input: 800, Cached: 600, Output: 44}
	d.preview.Messages = []transcript.Message{
		{Role: "user", Text: "Earlier question"},
		{Role: "user", Text: "Did it work?"},
		{Role: "assistant", Text: "All tests passed."},
	}
	screen := ansi.Strip(d.View().Content)
	for _, want := range []string{"Live conversation", "Created", "attached", "Reviewer", "approval", "working", "800 in", "75%", "Did it work?", "All tests passed."} {
		if !strings.Contains(screen, want) {
			t.Fatalf("missing %q\n%s", want, screen)
		}
	}
	d.live = attention.Snapshot{}
	screen = ansi.Strip(d.View().Content)
	if !strings.Contains(screen, "Latest conversation") || !strings.Contains(screen, "Closed") || strings.Contains(screen, "Created") || strings.Contains(screen, "Earlier question") {
		t.Fatal(screen)
	}
}

func TestDashboardGroupsByUrgentProject(t *testing.T) {
	d := dashboard{width: 132, height: 26, live: attention.Snapshot{
		Panes: map[string]attention.Pane{
			"%1": {Name: "api", Path: "/api"},
			"%2": {Name: "api", Path: "/api"},
			"%3": {Name: "web", Path: "/web"},
			"%4": {Name: "dots", Path: "/dots"},
		},
		Runs: []attention.Run{
			{ID: "main", Pane: "%1", Provider: "codex", State: "idle"},
			{ID: "review", Pane: "%2", Provider: "claude", State: "permission", Reviewer: true},
			{ID: "active", Pane: "%3", Provider: "claude", State: "working"},
			{ID: "new", Pane: "%4", Provider: "codex", State: "unconfirmed"},
		},
	}}
	d.filter("main")
	if d.active().rows[0].key != "review" || d.active().rows[1].key != "main" || d.current().key != "main" {
		t.Fatal(d.active().rows)
	}
	screen := ansi.Strip(d.View().Content)
	for _, text := range []string{"! approval", "▶ working", "◌ idle", "? no hook yet", "reviewer"} {
		if !strings.Contains(screen, text) {
			t.Fatal(screen)
		}
	}
	d.live.Runs[1].State = "idle"
	d.filter(d.current().key)
	if d.active().rows[0].key != "active" || d.current().key != "main" {
		t.Fatal(d.active().rows)
	}
	d.active().query = "api reviewer"
	d.filter("")
	if len(d.active().rows) != 1 || d.current().key != "review" {
		t.Fatal(d.active().rows)
	}
}

func TestDashboardAgentViewport(t *testing.T) {
	d := dashboard{width: 34, height: 16}
	for _, group := range []string{"api", "api", "api", "web", "cli"} {
		d.active().rows = append(d.active().rows, dashboardRow{parent: group, title: group, branch: "main", app: "codex", run: attention.Run{State: "idle"}})
	}
	for i, row := range d.active().rows {
		d.active().index = i
		lines := d.listBox(agentsList, 32, 5)
		screen := ansi.Strip(strings.Join(lines, "\n"))
		if !strings.Contains(screen, row.parent) || strings.Count(screen, "▌") != 1 || !strings.Contains(screen, "◌ idle") {
			t.Fatal(i, screen)
		}
		for _, line := range lines {
			if ansi.StringWidth(line) != 32 {
				t.Fatal(line)
			}
		}
	}
}

func TestDashboardNotesBox(t *testing.T) {
	d := dashboard{width: 112, height: 24, agentTrees: map[string]item{
		"/api": {path: "/api"}, "/web": {path: "/web"},
	}}
	d.active().rows = []dashboardRow{
		{key: "a", title: "api", path: "/api", app: "codex"},
		{key: "b", title: "web", path: "/web", app: "claude"},
	}
	d.preview.thread = transcript.Conversation{ID: "chat", Provider: "codex"}
	d.preview.notes = "Check totals\n" + strings.Repeat("more notes\n", 120) + "Last reminder"
	screen := ansi.Strip(d.View().Content)
	before, after, ok := strings.Cut(screen, "[5] Notes")
	if !ok || !strings.Contains(before, "Live conversation") || !strings.Contains(after, "Check totals") || strings.Contains(screen, "Last reminder") {
		t.Fatal(screen)
	}
	d.key(tea.KeyPressMsg{Code: '5', Text: "5"})
	d.key(tea.KeyPressMsg{Code: tea.KeyEnd})
	if !strings.Contains(ansi.Strip(d.View().Content), "Last reminder") || d.current().key != "a" {
		t.Fatal(ansi.Strip(d.View().Content))
	}
	d.key(tea.KeyPressMsg{Code: tea.KeyEsc})
	d.key(tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl})
	d.Update(dashboardPreview{generation: d.generation - 1, notes: "Stale reminder"})
	if d.preview.notes != "" {
		t.Fatal("stale notes survived a selection change")
	}
	d.Update(dashboardPreview{generation: d.generation, notes: "Review tax"})
	screen = ansi.Strip(d.View().Content)
	if d.current().key != "b" || strings.Contains(screen, "reminder") || !strings.Contains(screen, "Review tax") {
		t.Fatal(screen)
	}
}

func TestDashboardBoxFocus(t *testing.T) {
	d := dashboard{width: 112, height: 16, pins: []string{"/api", "/web"}, live: attention.Snapshot{
		Panes: map[string]attention.Pane{
			"%1": {Name: "alpha", Session: "$1", Path: "/alpha"},
			"%2": {Name: "beta", Session: "$2", Path: "/beta"},
			"%3": {Name: "frontend", Session: "$3", Path: "/web", Created: 1700000000},
		},
		Runs: []attention.Run{
			{ID: "one", Pane: "%1", Provider: "codex"},
			{ID: "two", Pane: "%2", Provider: "claude"},
		},
	}}
	d.filter("")
	d.trees = map[string]item{"/web": {path: "/web", root: "/web", branch: "main"}}
	d.filterList(projectsList, "")
	next := tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl}
	focus := func(key rune) {
		t.Helper()
		d.key(tea.KeyPressMsg{Code: key, Text: string(key)})
		view := d.View().Content
		if !strings.Contains(view, paint(3, canvas, sky, "["+string(key)+"]")) || strings.Count(view, tint(2, sky, "╭─")) != 1 {
			t.Fatalf("expected only box %c highlighted\n%s", key, ansi.Strip(view))
		}
	}
	screen := ansi.Strip(d.View().Content)
	for _, label := range []string{"[1]", "[2]", "[3]", "[4]", "Agents  (2)", "Projects  (2)", "/alpha"} {
		if !strings.Contains(screen, label) {
			t.Fatalf("missing %q\n%s", label, screen)
		}
	}
	if strings.Contains(strings.Split(screen, "\n")[0], "Projects") {
		t.Fatal(screen)
	}

	d.key(next)
	focus('2')
	d.key(next)
	if d.current().path != "/web" {
		t.Fatal(d.current())
	}
	focus('3')
	d.key(next)
	if d.cardOffset != 1 || d.current().path != "/web" {
		t.Fatal("expected details to scroll independently")
	}
	d.key(tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl})
	if d.adding {
		t.Fatal("details forwarded pin shortcut to projects")
	}
	d.preview.thread = transcript.Conversation{ID: "web-chat", Provider: "claude"}
	d.preview.Messages = []transcript.Message{{Role: "assistant", Text: strings.Repeat("long answer ", 40) + "last word"}}
	focus('4')
	d.key(tea.KeyPressMsg{Code: tea.KeyEnd})
	if !strings.Contains(ansi.Strip(d.View().Content), "last word") || d.current().path != "/web" {
		t.Fatal(ansi.Strip(d.View().Content))
	}
	d.key(tea.KeyPressMsg{Code: tea.KeyEsc})
	if d.focusedBox() != 2 {
		t.Fatal("expected return to projects")
	}
	focus('1')
	if d.current().path != "/beta" {
		t.Fatal(d.current())
	}
	focus('2')
	if d.current().path != "/web" {
		t.Fatal(d.current())
	}
}
