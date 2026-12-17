package workspace

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/jasoncarey/jmux/internal/attention"
	"github.com/jasoncarey/jmux/internal/check"
	"github.com/jasoncarey/jmux/internal/task"
)

func sampleSidebar() *sideModel {
	s := attention.Snapshot{
		Panes: map[string]attention.Pane{
			"%0": {Name: "studio", Session: "$0", Path: "/api", Command: "bash", Index: 2},
			"%1": {Name: "studio", Session: "$0", Path: "/api", Command: "jmux"},
			"%2": {Name: "studio", Session: "$0", Path: "/api", Command: "node", Index: 1},
		},
		Runs: []attention.Run{{Provider: "claude", Pane: "%2", State: "permission"}},
	}
	trees := map[string]item{
		"/api": {root: "/api", path: "/api", branch: "main"},
		"/wt":  {root: "/api", path: "/wt", branch: "feat/会話"},
	}
	notes := map[string][]task.Summary{"/api": {{ID: "API-42", Title: "Handle currency conversion"}}}
	m := &sideModel{fold: map[string]bool{}, presets: standardPresets("claude"), width: 34, height: 24}
	m.data.nodes = sideTree(combine(s, trees), s, notes, "%1")
	m.filter("")
	return m
}

func TestSidebarTree(t *testing.T) {
	m := sampleSidebar()
	var labels []string
	for _, n := range m.rows {
		labels = append(labels, n.label)
	}
	if !slices.Equal(labels, []string{"api", "studio", "Claude", "bash", "API-42"}) {
		t.Fatal(labels)
	}
	if m.current().detail != "permission" {
		t.Fatal(m.current())
	}
	m.foldNode(true)
	if len(m.rows) != 2 || m.current().label != "studio" {
		t.Fatal(m.rows)
	}
	m.mode = "search"
	m.typeText("currency")
	if len(m.rows) != 1 || m.current().note.ID != "API-42" {
		t.Fatal(m.rows)
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyEsc})
	if len(m.rows) != 2 {
		t.Fatal("search changed fold state")
	}
	m.index = 0
	m.toggle()
	if len(m.rows) != 1 {
		t.Fatal(m.rows)
	}
}

func TestSidebarSize(t *testing.T) {
	m := sampleSidebar()
	m.target = m.rows[4]
	m.input = strings.Repeat("横", 99)
	for _, m.mode = range []string{"", "note", "instruction", "help", "setup", "remove"} {
		for _, m.width = range []int{16, 22, 34, sideWidth, 48} {
			for _, m.height = range []int{10, 18, 38} {
				lines := strings.Split(m.View().Content, "\n")
				if len(lines) != m.height {
					t.Fatalf("%s: %d rows", m.mode, len(lines))
				}
				for _, line := range lines {
					if got := ansi.StringWidth(line); got != m.width {
						t.Fatalf("width %d, want %d in %q", got, m.width, ansi.Strip(line))
					}
				}
			}
		}
	}
}

func TestSidebarOpenTaskFollowsRefresh(t *testing.T) {
	m := sampleSidebar()
	m.index = 4
	m.popup, m.mode, m.target = true, "note", m.current()
	next := m.data
	next.nodes = slices.Clone(next.nodes)
	next.nodes[4].note.Handoff = "Reproduced rounding error"
	m.Update(next)
	if m.mode != "note" || !strings.Contains(ansi.Strip(m.View().Content), "Reproduced rounding error") {
		t.Fatal(ansi.Strip(m.View().Content))
	}
	next.nodes = next.nodes[:4]
	m.Update(next)
	if m.mode != "" {
		t.Fatal("still showing a task from a closed session")
	}
}

func TestSidebarPresets(t *testing.T) {
	root := t.TempDir()
	presets := standardPresets("codex")
	for _, bad := range []preset{
		{"Shell", "tiled", []string{"codex"}},
		{"custom", "tiled", []string{"rm -r"}},
		{"custom", "unknown", []string{"shell"}},
		{"custom", "tiled", nil},
	} {
		if _, _, err := savePreset(root, presets, bad); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	p := preset{"Studio", "tiled", []string{"shell", "codex"}}
	next, idx, err := savePreset(root, presets, p)
	if err != nil {
		t.Fatal(err)
	}
	p.Apps = []string{"nvim", "shell"}
	if _, _, err := savePreset(root, next, p); err != nil {
		t.Fatal(err)
	}
	saved, err := readPresets(root, "claude")
	if err != nil || len(saved) != len(next) || !slices.Equal(saved[idx].Apps, p.Apps) {
		t.Fatal(saved, err)
	}
}

func TestSidebarSearchPrefersAgentName(t *testing.T) {
	m := sampleSidebar()
	m.data.nodes = []sideNode{
		{key: "pane:%4", parent: "session:$0", label: "Claude", detail: "unconfirmed", name: "home", root: "/tmp/jmux-test/api"},
		{key: "pane:%3", parent: "session:$0", label: "codex-logs"},
		{key: "pane:%5", parent: "session:$0", label: "Codex", detail: "unconfirmed"},
	}
	m.mode = "search"
	m.typeText("codex")
	if m.current().label != "Codex" {
		t.Fatalf("selected %q", m.current().label)
	}
}

func TestSessionMenu(t *testing.T) {
	m := sampleSidebar()
	m.data.trees = map[string]item{
		"/api":   {root: "/api", path: "/api", branch: "main", pin: 1},
		"/wt":    {root: "/api", path: "/wt", branch: "feat/会話", pin: 3},
		"/docs":  {root: "/docs", path: "/docs", branch: "main", pin: 2},
		"/other": {root: "/other", path: "/other", branch: "main"},
	}
	m.menuPage("pins", "")
	if len(m.menu.rows) != 2 || m.menu.current().label != "api" || m.menu.rows[1].label != "docs" {
		t.Fatal(m.menu.rows)
	}
	m.menuKey("enter")
	if len(m.menu.rows) != 4 || m.menu.rows[2].session != "studio" || m.menu.rows[3].branch != "feat/会話" {
		t.Fatal(m.menu.rows)
	}
	m.menuKey("enter")
	if m.menu.current().label != "Classic" || m.menu.current().detail != "windows" {
		t.Fatal(m.menu.current())
	}
	m.menuKey("esc")
	m.menuKey("j")
	m.menuKey("j")
	m.menuKey("j")
	m.menuKey("enter")
	if m.target.path != "/wt" || m.menu.newTree {
		t.Fatal(m.target)
	}
	m.menuKey("esc")
	if m.menu.current().path != "/wt" {
		t.Fatal("lost selection")
	}
	m.menuKey("esc")
	m.menuKey("esc")
	if m.mode != "" || m.current().session != "studio" {
		t.Fatal(m.mode, m.current())
	}
	m.query = "会話"
	m.filter("")
	if len(m.rows) > 0 {
		t.Fatal("search exposed a closed worktree")
	}
}

func TestBugFixMenu(t *testing.T) {
	m := sampleSidebar()
	m.popup, m.agent, m.width = true, "claude", 70
	m.menu.repo = item{root: "/api", path: "/wt"}
	m.menuPage("worktrees", "")
	screen := ansi.Strip(m.View().Content)
	if len(m.menu.rows) < 2 || m.menu.rows[0].label != "New worktree" || m.menu.rows[1].label != "Bug fix" || strings.Contains(screen, "t  Bug fix") {
		t.Fatal(screen)
	}
	m.menuKey("t")
	if m.mode != "worktrees" {
		t.Fatal("t still starts a bug fix")
	}
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	m.menuKey("d")
	if m.mode != "worktrees" || m.menu.current().label != "Bug fix" || strings.Contains(ansi.Strip(m.View().Content), "d  Remove") {
		t.Fatal("bug fix treated as a removable worktree")
	}
	m.menuKey("enter")
	if m.mode != "bug fix" || m.target.path != "/wt" {
		t.Fatal(m.mode, m.target)
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.mode != "worktrees" || m.menu.current().label != "Bug fix" {
		t.Fatal("lost selection when returning from bug fix")
	}
	m.Update(tea.MouseClickMsg{X: 8, Y: m.bodyTop() + 1, Button: tea.MouseLeft})
	if m.mode != "bug fix" {
		t.Fatal("second row did not open bug fix")
	}
}

func TestSessionMenuEmptyPins(t *testing.T) {
	m := sampleSidebar()
	m.menuPage("pins", "")
	if m.menuKey("enter") != nil || m.mode != "pins" || !strings.Contains(ansi.Strip(m.View().Content), "No pinned repositories") {
		t.Fatal(m.mode)
	}
}

func TestSidebarSpacing(t *testing.T) {
	m := sampleSidebar()
	m.width, m.height = sideWidth, 37
	m.rows = append(m.rows, sideNode{key: "session:$1", parent: "repo:/api", label: "payments"}, sideNode{key: "repo:/web", label: "website"})
	lines := strings.Split(ansi.Strip(m.View().Content), "\n")
	find := func(label string) int {
		t.Helper()
		for i, line := range lines {
			if strings.Contains(line, label) {
				return i
			}
		}
		t.Fatalf("missing %q", label)
		return -1
	}
	if find("studio")-find("api") != 1 || find("payments")-find("API-42") != 1 || find("website")-find("payments") != 2 {
		t.Fatalf("expected blank lines only between repositories\n%s", strings.Join(lines, "\n"))
	}
	if find("API-42")-find("studio") != 3 {
		t.Fatalf("expected panes and tasks to stay together\n%s", strings.Join(lines, "\n"))
	}
	click := func(y int) {
		m.Update(tea.MouseClickMsg{X: 10, Y: y, Button: tea.MouseLeft})
	}
	click(find("website") - 1)
	if m.busy || m.current().label != "studio" || m.mode != "" {
		t.Fatal("gap selected an item")
	}
	click(find("API-42"))
	if m.mode != "" || !m.busy || m.target.note.ID != "API-42" {
		t.Fatal("wrong task selected")
	}
	m.busy = false
	m.menuPage("presets", "")
	lines = strings.Split(ansi.Strip(m.View().Content), "\n")
	if find("Shell")-find("Classic") != 1 {
		t.Fatal("extra space between presets")
	}
}

func TestSidebarScrolling(t *testing.T) {
	m := sampleSidebar()
	m.rows = slices.Insert(m.rows, 3, m.rows[1])
	for range 10 {
		m.rows = append(m.rows, m.data.nodes...)
	}
	for _, m.height = range []int{10, 16, 21, 22, 24, 37, 60} {
		for i := range m.rows {
			m.index = i
			indexes := m.visibleRows()
			if i == 4 && m.height == 22 && indexes[0] < 0 {
				t.Fatal("blank line displaced repository heading")
			}
			if len(indexes) > m.body() || !slices.Contains(indexes, i) {
				t.Fatalf("height %d lost row %d in %v", m.height, i, indexes)
			}
		}
	}
}

func TestBugFixBranch(t *testing.T) {
	m := sampleSidebar()
	m.mode, m.input = "bug fix", "Fix totals"
	m.submit()
	if m.mode != "fix branch" || m.input != "" || m.branch != "" || m.instruction != "Fix totals" {
		t.Fatal(m.mode, m.input, m.branch, m.instruction)
	}
	m.input = "fix/totals"
	m.key(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.mode != "bug fix" || m.input != "Fix totals" {
		t.Fatal(m.mode, m.input)
	}
	m.typeText(" on refunds")
	m.submit()
	if m.mode != "fix branch" || m.input != "fix/totals" || m.instruction != "Fix totals on refunds" {
		t.Fatal(m.mode, m.input, m.instruction)
	}
}

func TestBugFixReviewOptIn(t *testing.T) {
	m := sampleSidebar()
	m.agent = "claude"
	m.mode, m.instruction, m.branch = "send fix", "Fix totals", "fix/totals"
	if m.autoReview {
		t.Fatal("unexpected opt in")
	}
	m.panelKey("r")
	if !m.autoReview || !strings.Contains(ansi.Strip(m.View().Content), "Auto review with Codex") {
		t.Fatal(ansi.Strip(m.View().Content))
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.mode != "fix branch" || m.input != "fix/totals" || !m.autoReview {
		t.Fatal("lost branch or review choice while editing")
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyEsc})
	m.key(tea.KeyPressMsg{Code: tea.KeyEsc})
	m.menuKey("enter")
	if m.mode != "bug fix" || m.autoReview || m.branch != "" || m.input != "" {
		t.Fatal("previous task leaked into another bug fix")
	}
}

func TestSidebarCheckDoesNotReplaceAgent(t *testing.T) {
	s := attention.Snapshot{
		Panes: map[string]attention.Pane{"%1": {Name: "fix", Session: "$1", Command: "node"}},
		Runs: []attention.Run{
			{ID: "test", Pane: "%1", Command: "make test", State: "failed"},
			{ID: "worker", Pane: "%1", Provider: "claude", State: "working"},
		},
	}
	m := &sideModel{}
	m.data.nodes = sideTree(combine(s, nil), s, nil, "")
	var rows []string
	for _, n := range m.data.nodes[1:] {
		rows = append(rows, n.label+" "+n.detail)
	}
	if !slices.Equal(rows, []string{"fix working", "Claude working", "Check failed"}) {
		t.Fatal(rows)
	}
	if !strings.Contains(m.heading(), "1 agent") || m.data.nodes[1].mark != "●" {
		t.Fatal(m.heading(), m.data.nodes)
	}
	s.Runs[0].State, s.Runs[1].State = "exit 0", "idle"
	nodes := sideTree(combine(s, nil), s, nil, "")
	if len(nodes) != 3 || nodes[2].label != "Claude" || nodes[2].detail != "idle" {
		t.Fatal(nodes)
	}
}

func TestTaskBadge(t *testing.T) {
	n := sideNode{note: task.Summary{ID: "task-test", Title: "Fix totals"}}
	d := task.Delegation{Worker: "worker", Provider: "claude"}
	n.runs = []attention.Run{{ID: "other", State: "failed"}, {ID: "worker", State: "reply"}}
	n.setProgress(d)
	if n.detail != "reply" || n.color != purple {
		t.Fatal(n)
	}
	d.Checks = check.WorkerResults{{Status: "exit 0"}, {Status: "failed"}}
	n.setProgress(d)
	if n.detail != "blocked" || n.color != gold {
		t.Fatal(n)
	}
	n.runs[1].State = "working"
	n.setProgress(d)
	if n.detail != "working" || n.color != cyan || !strings.Contains(strings.Join(n.taskPanel(), "\n"), "failed ·") {
		t.Fatal(n)
	}
	m := sampleSidebar()
	m.width = sideWidth
	m.rows[4] = n
	if got := ansi.Strip(m.row(4)); !strings.Contains(got, "Fix totals") || !strings.Contains(got, "working") {
		t.Fatal(got)
	}
	d.Checks = append(d.Checks, check.WorkerResult{Status: "running"})
	n.setProgress(d)
	if n.detail != "checking" {
		t.Fatal(n)
	}
	n.runs[1].State = "permission"
	n.setProgress(d)
	if n.detail != "permission" {
		t.Fatal(n)
	}
}

func TestSidebarReviewLaunch(t *testing.T) {
	n := sideNode{}
	d := task.Delegation{Worker: "worker", AutoReview: true, ReviewState: "starting"}
	n.setProgress(d)
	if n.detail != "starting" || strings.Contains(strings.Join(n.taskPanel(), "\n"), "Blocked") {
		t.Fatal(n)
	}
	d.ReviewState = "launch failed"
	n.setProgress(d)
	if n.detail != "retry" || !strings.Contains(strings.Join(n.taskPanel(), "\n"), "--review") {
		t.Fatal(n)
	}
}

func TestPopupPresetsAndInputs(t *testing.T) {
	m := sampleSidebar()
	m.popup, m.agent, m.width, m.height = true, "claude", 70, 24
	m.menu.newTree = true
	m.menuPage("presets", "")
	screen := ansi.Strip(m.View().Content)
	m.menuKey("t")
	if m.mode != "presets" || strings.Contains(screen, "Bug fix") {
		t.Fatal("bug fix still available as a preset")
	}
	for _, want := range []string{"Neovim · Claude · Shell", "Neovim · Shell", "Claude · Codex", "Session preset"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("missing %q\n%s", want, screen)
		}
	}
	m.target = m.current()
	for _, mode := range []string{"presets", "task branch", "instruction", "rename", "name", "working", "error", "fix branch", "send fix", "note"} {
		m.mode = mode
		for _, width := range []int{18, 36, 70} {
			m.width = width
			lines := strings.Split(ansi.Strip(m.View().Content), "\n")
			if len(lines) != m.height {
				t.Fatalf("%s: got %d lines", mode, len(lines))
			}
			for _, line := range lines {
				if ansi.StringWidth(line) != width || strings.Contains(line, "API-42") || strings.Contains(line, "Workspaces") {
					t.Fatalf("%s: unexpected popup row %q", mode, line)
				}
			}
		}
	}
}
