package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/jasoncarey/jmux/internal/attention"
	"github.com/jasoncarey/jmux/internal/task"
)

func TestOverviewSizes(t *testing.T) {
	e := entry{root: "/code/api", branch: "topic", path: "/tree", session: "app", runs: []attention.Run{{Provider: "codex", State: "permission"}},
		note: task.Summary{ID: "API-1", Title: strings.Repeat("作業🦊", 40), Handoff: "text\x1b[2J\nnext"}}
	d := details{agentPane: "%8", screen: "check 🇦🇺 " + strings.Repeat("x", 130), changes: []change{{"M", "test\tname"}}, patch: []string{"+inserted", "-deleted", "\x1b]52;clipboard\a"}}
	o := overview{rows: []entry{e}, detail: d, agent: "claude"}
	for _, size := range [][2]int{{1, 1}, {38, 8}, {52, 18}, {80, 24}, {88, 21}, {144, 38}} {
		w, h := size[0], size[1]
		o.Update(tea.WindowSizeMsg{Width: w, Height: h})
		for _, mode := range []string{"tasks", "pins", "output", "files", "help"} {
			o.help, o.pinsOnly = mode == "help", mode == "pins"
			o.focus = focusSidebar
			if mode == "output" {
				o.focus = focusOutput
			}
			if mode == "files" {
				o.focus = focusChanges
			}
			view := o.View()
			lines := strings.Split(view.Content, "\n")
			if !view.AltScreen || len(lines) != h {
				t.Fatalf("size %v got %d rows", size, len(lines))
			}
			for _, line := range lines {
				if ansi.StringWidth(line) != w || strings.Contains(line, "\x1b[2J") || strings.Contains(line, "\x1b]") {
					t.Fatalf("invalid line at %v: %q", size, line)
				}
			}
		}
	}
}

func TestOverviewSelection(t *testing.T) {
	o := overview{width: 140, height: 40, agent: "claude", all: []entry{
		{path: "/one", name: "alpha", session: "alpha"},
		{path: "/two", name: "beta", session: "beta", note: task.Summary{ID: "API-42", Title: "Retry cap"}},
	}}
	o.filter()
	o.key(tea.KeyPressMsg{Code: '/'})
	o.Update(tea.PasteMsg{Content: "retry"})
	o.key(tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(o.rows) != 1 || o.rows[0].note.ID != "API-42" {
		t.Fatal(o.rows)
	}
	o.Update(treeMsg{o.generation - 1, details{issue: "wrong branch"}})
	if o.detail.issue != "" {
		t.Fatal(o.detail)
	}
	o.Update(tea.KeyPressMsg{Mod: tea.ModCtrl, Code: 'w'})
	o.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	o.updateRuns(attention.Snapshot{Panes: map[string]attention.Pane{"%1": {Name: "alpha"}}, Runs: []attention.Run{{Pane: "%1", State: "reply"}}})
	if o.index != 1 || o.rows[o.index].session != "beta" || !o.rows[0].pending() {
		t.Fatal(o.rows)
	}
	t.Setenv("JMUX_WORKTREE", "")
	o.Update(tea.KeyPressMsg{Mod: tea.ModCtrl, Code: 'p'})
	if o.agent != "codex" {
		t.Fatal(o.agent)
	}
}

func TestOverviewHelp(t *testing.T) {
	o := overview{width: 80, height: 24, query: "retry", index: 2}
	o.key(tea.KeyPressMsg{Code: '?'})
	view := o.View().Content
	for _, s := range []string{"Press directly", "Ctrl+A then key", "Toggle reviewer", "Copy mode", purple.rgb(), cyan.rgb()} {
		if !strings.Contains(view, s) {
			t.Errorf("missing %q", s)
		}
	}
	if strings.Contains(view, "retry") || strings.Contains(view, "? help") {
		t.Fatal("overview items visible behind help")
	}
	o.Update(tea.WindowSizeMsg{Width: 40, Height: 14})
	for range 5 {
		o.key(tea.KeyPressMsg{Code: tea.KeyPgDown})
	}
	if !strings.Contains(o.View().Content, "Copy mode") {
		t.Fatal("could not reach final shortcut")
	}
	o.key(tea.KeyPressMsg{Code: tea.KeyEsc})
	if o.help || o.query != "retry" || o.index != 2 {
		t.Fatal("help changed selection")
	}
	o.key(tea.KeyPressMsg{Code: '?'})
	if !strings.Contains(o.View().Content, "Press directly") {
		t.Fatal("help did not start at the top")
	}
}

func TestOverviewFocus(t *testing.T) {
	o := overview{width: 132, height: 36, rows: []entry{
		{root: "/repo", path: "/repo", branch: "main"},
		{root: "/repo", path: "/tree", branch: "feature"},
	}, detail: details{changes: []change{{"M", "a.go"}, {"??", "b.go"}}}}
	defer o.stop()
	key := func(code rune) tea.Cmd { return o.key(tea.KeyPressMsg{Code: code}) }
	key(tea.KeyRight)
	if o.file != 0 {
		t.Fatal("entering Changes skipped the first file")
	}
	key(tea.KeyDown)
	if o.index != 0 || o.file != 1 {
		t.Fatal("down should move only the file selection")
	}
	key(tea.KeyLeft)
	if o.file != 1 {
		t.Fatal("leaving Changes lost the selected file")
	}
	key(tea.KeyRight)
	if key(tea.KeyEsc) != nil {
		t.Fatal("Esc should return to sidebar")
	}
	key(tea.KeyDown)
	if o.index != 1 || o.file != 0 {
		t.Fatal("task navigation did not resume")
	}
	key(tea.KeyRight)
	if key(tea.KeyEsc) == nil {
		t.Fatal("empty changes took focus")
	}
}

func TestOverviewPins(t *testing.T) {
	main := item{root: "/app", path: "/app", branch: "main"}
	feature := item{root: "/app", path: "/feature", branch: "change"}
	other := item{root: "/other", path: "/other", branch: "main"}
	trees := map[string]item{main.path: main, feature.path: feature, other.path: other}
	markPins(trees, []string{"/other", "/missing", "/app", "/other"})
	o := overview{width: 120, height: 30, query: "app", all: []entry{
		{item: trees["/app"], note: task.Summary{ID: "A-1"}},
		{item: trees["/app"], note: task.Summary{ID: "A-2"}},
		{item: trees["/feature"]},
		{item: trees["/other"]},
	}}
	defer o.stop()
	o.filter()
	o.index = 2
	o.key(tea.KeyPressMsg{Mod: tea.ModCtrl, Code: 'b'})
	if len(o.rows) != 2 || o.rows[0].path != "/other" || o.rows[1].path != "/app" {
		t.Fatal(o.rows)
	}
	o.key(tea.KeyPressMsg{Code: '/'})
	o.Update(tea.PasteMsg{Content: "app"})
	if len(o.rows) != 1 || o.rows[0].path != "/app" {
		t.Fatal(o.rows)
	}
	o.key(tea.KeyPressMsg{Code: tea.KeyEsc})
	o.key(tea.KeyPressMsg{Code: tea.KeyEsc})
	if o.query != "app" || o.rows[o.index].path != "/feature" {
		t.Fatal(o.rows)
	}
}

func TestOverviewVimKeys(t *testing.T) {
	o := overview{rows: []entry{{root: "/repo", session: "api", branch: "main"}}, query: "main", detail: details{changes: []change{{"M", "a.go"}}, patch: make([]string, 100)}}
	for i := range o.detail.patch {
		o.detail.patch[i] = "+test"
	}
	for _, size := range [][2]int{{144, 38}, {80, 24}, {52, 18}} {
		o.width, o.height = size[0], size[1]
		ctrl := func(r rune) tea.Cmd { return o.key(tea.KeyPressMsg{Mod: tea.ModCtrl, Code: r}) }
		if ctrl('l') != nil || o.focus != focusChanges || o.action != "" {
			t.Fatal("Ctrl+L should focus Changes")
		}
		visible := strings.Count(o.View().Content, "+test")
		if visible == 0 {
			t.Fatal("missing diff")
		}
		ctrl('d')
		if o.scroll != max(1, visible/2) {
			t.Fatalf("%v scrolled %d of %d", size, o.scroll, visible)
		}
		ctrl('u')
		if o.scroll != 0 || o.query != "main" {
			t.Fatal("Ctrl+U should scroll without clearing the filter")
		}
		o.scroll = 100 - visible
		ctrl('d')
		if o.scroll != 100-visible {
			t.Fatal("past end of diff", o.scroll, visible)
		}
		o.scroll = 0
		ctrl('u')
		if o.scroll != 0 {
			t.Fatal("past start of diff")
		}
		ctrl('h')
		if o.focus == focusChanges || o.query != "main" {
			t.Fatal("Ctrl+H should preserve search")
		}
	}
	if o.key(tea.KeyPressMsg{Mod: tea.ModCtrl, Code: 'x'}) == nil || o.action != "lazygit" {
		t.Fatal("missing LazyGit shortcut")
	}
}

func TestOverviewNormalAndSearch(t *testing.T) {
	o := overview{width: 100, height: 30, all: []entry{{name: "one"}, {name: "feat/hjkl"}, {name: "two"}}}
	o.filter()
	key := func(r rune) { o.key(tea.KeyPressMsg{Code: r, Text: string(r)}) }
	key('j')
	if o.index != 1 || o.query != "" {
		t.Fatal("j should select the next task", o.index, o.query)
	}
	key('k')
	if o.index != 0 {
		t.Fatal("k should select the previous task")
	}
	key('z')
	o.Update(tea.PasteMsg{Content: "abc"})
	if o.query != "" || len(o.rows) != 3 {
		t.Fatal("unexpected filter in normal mode")
	}
	key('j')
	key('/')
	for _, r := range "hjkl" {
		key(r)
	}
	if len(o.rows) != 1 || o.rows[0].name != "feat/hjkl" {
		t.Fatal(o.rows)
	}
	o.key(tea.KeyPressMsg{Code: tea.KeyEsc})
	if len(o.rows) != 3 || o.index != 1 || o.query != "" {
		t.Fatal("cancel did not restore selection")
	}
	key('/')
	o.Update(tea.PasteMsg{Content: "feat/"})
	key('h')
	if o.key(tea.KeyPressMsg{Code: tea.KeyEnter}) != nil || o.action != "" || o.mode != "" || o.query != "feat/h" {
		t.Fatal("Enter should accept the filter")
	}
	o.detail.changes = []change{{"M", "a.go"}, {"M", "b.go"}}
	key('l')
	key('j')
	if o.focus != focusChanges || o.file != 1 {
		t.Fatal("file navigation failed")
	}
	key('h')
	if o.focus == focusChanges || o.query != "feat/h" {
		t.Fatal("h should keep the filter")
	}
	o.key(tea.KeyPressMsg{Code: tea.KeyEsc})
	if o.query != "" || len(o.rows) != 3 || o.index != 1 {
		t.Fatal("clearing should keep the selected task")
	}
	for _, m := range []string{"task", "branch"} {
		o.mode, o.input = m, ""
		for _, r := range "hjkl/retry" {
			key(r)
		}
		if o.input != "hjkl/retry" {
			t.Fatal(m, o.input)
		}
	}
}

func TestSessionSummary(t *testing.T) {
	live := item{name: "api", root: "/api", session: "api", pin: 2}
	closed := item{root: "/web", pin: 1}
	if overviewOrder(live, closed) >= 0 || overviewOrder(closed, item{root: "/other"}) >= 0 {
		t.Fatal("expected active sessions, unopened pins, then other worktrees")
	}
	o := overview{rows: []entry{{item: live}}, width: 80, height: 24}
	o.detail = details{changes: []change{{"M", "retry.go"}}, patch: []string{"+new code"}}
	o.detail.agentPane, o.detail.screen = "%5", "Checking retry cap"
	summary := ansi.Strip(o.View().Content)
	if strings.Contains(summary, "processes") || !strings.Contains(summary, "Checking retry cap") || !strings.Contains(summary, "retry.go") || !strings.Contains(summary, "+new code") {
		t.Fatal(summary)
	}
	o.key(tea.KeyPressMsg{Code: 'l'})
	focused := ansi.Strip(o.View().Content)
	if !strings.Contains(focused, "Checking retry cap") || !strings.Contains(focused, "+new code") || o.direct != nil {
		t.Fatal("l should focus the agent without hiding either side of the overview or sending keys")
	}
	for _, step := range []struct {
		key  rune
		want overviewFocus
	}{
		{'j', focusOutput}, {'l', focusChanges}, {'h', focusOutput}, {'h', focusSidebar},
		{tea.KeyRight, focusOutput}, {tea.KeyRight, focusChanges}, {tea.KeyEsc, focusSidebar},
	} {
		o.key(tea.KeyPressMsg{Code: step.key})
		if o.focus != step.want || o.direct != nil {
			t.Fatalf("key %q: focus %v, want %v", step.key, o.focus, step.want)
		}
	}
	o.detail.changes = nil
	o.Update(treeMsg{o.generation, o.detail})
	o.key(tea.KeyPressMsg{Code: 'l'})
	o.Update(treeMsg{o.generation, o.detail})
	if o.focus != focusOutput || !strings.Contains(o.View().Content, "Checking retry cap") {
		t.Fatal("a clean checkout must still allow agent focus")
	}
}

func TestSessionProcesses(t *testing.T) {
	panes := []sessionPane{{id: "%1", tty: "ttys008", root: 401, label: "Tests"}}
	rows := parseProcesses(panes, `ttys008 401 0.0 2048 Thu Dec 17 07:50:11 2026 /bin/bash
ttys012 725 1.0 1072 Thu Dec 17 07:51:00 2026 vim
ttys008 402 5.1 512 Thu Dec 17 07:52:01 2026 /tmp/test runner`)
	if len(rows) != 2 || rows[0].pid != 401 || rows[1].root != 401 || rows[1].exe != "/tmp/test runner" || rows[1].rss != 512 {
		t.Fatal(rows)
	}
}

func TestReadHandoffToEnd(t *testing.T) {
	h := &handoff{text: strings.Repeat("check for leaks ", 90)}
	o := overview{width: 64, height: 12, handoff: h}
	o.handoffKey("y")
	if o.handoff == nil || !strings.Contains(o.View().Content, "read to end") {
		t.Fatal("must read the findings before approval")
	}
	for range 20 {
		o.handoffKey("pgdown")
	}
	if !strings.Contains(o.View().Content, "send once") {
		t.Fatal("approval missing after scrolling to end")
	}
}

func TestAgentPanelFitsPrompt(t *testing.T) {
	divider := strings.Repeat("─", 96)
	if got := agentScreen(divider+"\n❯ hello", 96, 7, 1, true); got != divider+"\n❯ hello▏" {
		t.Fatalf("full width rule swallowed prompt %q", got)
	}
	body := "● Could you check the retry limit for requests with a missing header\n  before merging?" +
		strings.Repeat("\n", 20) + divider + "\n❯ hello▏\n" + divider + "\n  auto mode"
	o := overview{detail: details{screen: body}}
	for _, input := range []*agentInput{nil, {role: "implement"}} {
		o.direct = input
		p := o.agentPanel(44, 19, entry{})
		got := strings.Join(p.lines, "\n")
		rule := strings.Repeat("─", 40)
		if strings.Count(got, "─") != 80 || !strings.Contains(got, rule+"\n❯ hello▏\n"+rule) ||
			strings.Contains(got, "\n\n\n") || !strings.Contains(got, "header before") {
			t.Fatalf("miswrapped agent screen:\n%s", got)
		}
	}
}

func TestCleanAgentPaste(t *testing.T) {
	input := "if ready:\r\n\tprint('作業')\r\n\rnext\x00\x03\x07\x1b\x7f\u009b"
	if got := cleanAgentPaste(input); got != "if ready:\n\tprint('作業')\n\nnext" {
		t.Fatalf("paste %q", got)
	}
}

func TestAgentTypingWaitsForEcho(t *testing.T) {
	a := &agentInput{role: "implement"}
	o := overview{width: 120, height: 30, direct: a, rows: []entry{{session: "api", root: "/repo"}}, detail: details{agentPane: "%1", screen: "ready"}}
	before := o.View().Content
	first := o.key(tea.KeyPressMsg{Text: "a"})
	second := o.key(tea.KeyPressMsg{Text: "ß"})
	if first == nil || second != nil || a.pending.String() != " 61 c3 9f" {
		t.Fatal("expected one ordered input batch")
	}
	o.Update(agentFrame{owner: &agentInput{}, screen: "stale"})
	if o.View().Content != before {
		t.Fatal("unconfirmed or stale input displayed")
	}
	o.Update(agentFrame{owner: a, screen: "confirmed"})
	if !strings.Contains(o.View().Content, "confirmed") {
		t.Fatal("agent echo missing")
	}
}

func TestAgentInputLayout(t *testing.T) {
	screen := agentScreen("check the cli\nent\n\n› abc", 13, 3, 3, true)
	if screen != "check the client\n\n› a▏bc" {
		t.Fatalf("screen %q", screen)
	}
	o := overview{direct: &agentInput{role: "implement"}, rows: []entry{{session: "api", root: "/repo"}}, detail: details{agentPane: "%1", screen: screen, changes: []change{{"M", "a.go"}}}}
	for _, size := range [][2]int{{38, 8}, {80, 24}, {144, 38}} {
		o.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		lines := strings.Split(o.View().Content, "\n")
		if len(lines) != o.height {
			t.Fatalf("%v got %d lines", size, len(lines))
		}
		for _, line := range lines {
			if ansi.StringWidth(line) != o.width || strings.Contains(line, "l expand") || strings.Contains(line, "Ctrl+P") {
				t.Fatalf("%v bad input line %q", size, line)
			}
		}
	}
}

func TestOverviewHunks(t *testing.T) {
	o := overview{width: 130, height: 25, focus: focusChanges, rows: []entry{{root: "/repo"}}, detail: details{changes: []change{{"M", "file"}}, patch: make([]string, 100)}}
	o.detail.patch[0], o.detail.patch[40] = "@@ first", "@@ next"
	o.key(tea.KeyPressMsg{Code: ']'})
	if o.scroll != 40 {
		t.Fatal("next hunk", o.scroll)
	}
	o.key(tea.KeyPressMsg{Code: '['})
	if o.scroll != 0 {
		t.Fatal("previous hunk", o.scroll)
	}
}

func TestUntrackedPreview(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("review this\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("new.txt", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if lines := untrackedLines(dir, "new.txt"); len(lines) != 2 || lines[1] != "+review this" {
		t.Fatal(lines)
	}
	for _, name := range []string{"link", "../new.txt"} {
		if lines := untrackedLines(dir, name); len(lines) != 1 || !strings.Contains(lines[0], "unavailable") {
			t.Fatal(lines)
		}
	}
}
