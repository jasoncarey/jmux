// Package workspace discovers Git worktrees and manages the picker, previews and tmux session setup.
package workspace

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/jasoncarey/jmux/internal/attention"
	"github.com/jasoncarey/jmux/internal/command"
	"github.com/jasoncarey/jmux/internal/store"
	"github.com/jasoncarey/jmux/internal/tmux"
)

type model struct {
	pickerList
	db                           *store.DB
	origin                       string
	mode, text, message, summary string
	preview                      string
}

type pickerList struct {
	all, filtered        []item
	width, height, index int
	query                string
	selected             *item
}

func matches(q, s string) bool {
	s = strings.ToLower(s)
	for _, c := range strings.ToLower(q) {
		if c == ' ' {
			continue
		}
		_, rest, found := strings.Cut(s, string(c))
		if !found {
			return false
		}
		s = rest
	}
	return true
}

func (m *pickerList) filter() {
	m.filtered = nil
	m.index = 0
	for _, i := range m.all {
		if matches(m.query, i.name+" "+i.branch+" "+i.badge()) {
			m.filtered = append(m.filtered, i)
		}
	}
}

func (m *model) load() error {
	s, err := attention.Read(m.db)
	if err != nil {
		return err
	}
	m.summary = s.Summary()
	m.all, err = inventory(s, m.origin)
	m.filter()
	return err
}

func (m *pickerList) current() *item {
	if len(m.filtered) == 0 {
		return nil
	}
	return &m.filtered[m.index]
}

type previewMsg struct{ path, body string }

func (m *model) inspect() tea.Cmd {
	m.preview = ""
	i := m.current()
	if i == nil {
		return nil
	}
	path := i.path
	return func() tea.Msg {
		status, _ := command.Output("git", "--no-optional-locks", "-C", path, "status", "--short", "--branch")
		log, _ := command.Output("git", "-C", path, "log", "--oneline", "-3")
		return previewMsg{path, status + "\n" + log}
	}
}

type activityMsg struct {
	snapshot attention.Snapshot
	err      error
}

func watchActivity(db *store.DB) tea.Cmd {
	return tea.Tick(2*time.Second, func(time.Time) tea.Msg {
		s, err := attention.Peek(db)
		return activityMsg{s, err}
	})
}

func (m *model) Init() tea.Cmd { return tea.Batch(m.inspect(), watchActivity(m.db)) }

func back(s string) string {
	_, n := utf8.DecodeLastRuneInString(s)
	return s[:len(s)-n]
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch k := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = k.Width, k.Height
	case activityMsg:
		if k.err != nil {
			m.message = k.err.Error()
		} else {
			m.summary = k.snapshot.Summary()
			// Keep the selection and any confirmation prompt on the same workspace.
			runs := sessionRuns(k.snapshot)
			for _, rows := range [][]item{m.all, m.filtered} {
				for i := range rows {
					rows[i].runs = runs[rows[i].session]
				}
			}
		}
		return m, watchActivity(m.db)
	case previewMsg:
		if i := m.current(); i != nil && i.path == k.path {
			m.preview = k.body
		}
	case tea.KeyPressMsg:
		if k.String() == "ctrl+c" {
			return m, tea.Quit
		}
		if m.mode != "" {
			return m, m.editPrompt(k)
		}
		return m, m.search(k)
	}
	return m, nil
}

func (m *model) editPrompt(k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "esc":
		m.mode, m.text = "", ""
	case "backspace":
		m.text = back(m.text)
	case "enter":
		if i := m.current(); m.text != "" && i != nil {
			m.selected = i
			return tea.Quit
		}
	default:
		m.text += k.Text
	}
	return nil
}

func (i item) linked() bool {
	return i.root != "" && i.path != i.root
}

func (m *model) search(k tea.KeyPressMsg) tea.Cmd {
	i := m.current()
	switch k.String() {
	case "ctrl+n":
		if i != nil {
			m.mode = "new"
		}
		return nil
	case "ctrl+r":
		if i != nil && i.session != "" {
			m.mode = "rename"
		}
		return nil
	case "ctrl+d":
		if i != nil && i.linked() {
			m.mode = "remove"
		}
		return nil
	case "ctrl+x":
		if i != nil && i.session != "" {
			m.mode = "close"
		}
		return nil
	case "ctrl+g":
		if err := m.load(); err != nil {
			m.message = err.Error()
		}
	default:
		before := m.current()
		if cmd := m.navigate(k); cmd != nil {
			return cmd
		}
		if before == m.current() {
			return nil
		}
	}
	return m.inspect()
}

func (m *pickerList) navigate(k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "esc", "ctrl+c":
		return tea.Quit
	case "down", "ctrl+j", "tab":
		if m.index+1 < len(m.filtered) {
			m.index++
		}
	case "up", "ctrl+k", "shift+tab":
		m.index = max(m.index-1, 0)
	case "enter":
		if i := m.current(); i != nil {
			m.selected = i
			return tea.Quit
		}
	case "backspace":
		m.query = back(m.query)
		m.filter()
	case "ctrl+u":
		m.query = ""
		m.filter()
	default:
		if k.Text == "" {
			return nil
		}
		m.query += k.Text
		m.filter()
	}
	return nil
}

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

func clip(s string, width int) string {
	chars := []rune(clean(s))
	if len(chars) > width {
		return string(chars[:max(0, width-1)]) + "…"
	}
	return string(chars)
}

func (m *model) prompt() string {
	i := m.current()
	if i == nil || m.mode == "" {
		return "Search  " + m.query + "▏"
	}
	switch m.mode {
	case "new":
		return "new branch in " + i.name + ": " + m.text + "▏"
	case "rename":
		return "rename " + i.name + " to " + m.text + "▏"
	default:
		return m.mode + " " + i.name + "? Type yes  " + m.text
	}
}

func (m *model) View() tea.View {
	width := max(12, m.width-3)
	lines := []string{}
	add := func(style, text string) { lines = append(lines, " \033["+style+"m"+clip(text, width)+"\033[0m") }
	title := "JMUX   " + fmt.Sprintf("%d workspaces", len(m.filtered))
	if m.summary != "" {
		title += "   ·   " + m.summary
	}
	add("1;36", title)
	add("1", m.prompt())
	if m.mode == "remove" {
		add("33", "This deletes ignored files too.")
	}
	if m.message != "" {
		add("33", m.message)
	}
	height := max(1, m.height/2-2)
	start := max(0, m.index-height+1)
	if len(m.filtered) == 0 {
		add("2", "No matches · Ctrl-U clears the search")
	}
	for n := start; n < min(len(m.filtered), start+height); n++ {
		i := m.filtered[n]
		dot := "○"
		if i.session != "" {
			dot = "●"
		}
		style := "0"
		if i.pending() {
			style = "33"
		}
		if n == m.index {
			style = "1;7"
		}
		nameWidth := min(32, width/2)
		add(style, fmt.Sprintf("%s %-*s  %-18s %s", dot, nameWidth, clip(i.name, nameWidth), i.badge(), i.branch))
	}
	if i := m.current(); i != nil {
		add("2", strings.Repeat("─", width))
		add("36", i.path)
		for _, r := range i.runs {
			label := fmt.Sprintf("%s  %s  %.0fs", r.Pane, r.Detail(), max(0, store.Now()-r.Changed))
			if r.Command != "" {
				label += "  ·  jmux log " + r.ID[:8] + "  " + r.Command
			}
			add("0", label)
		}
		for line := range strings.SplitSeq(m.preview, "\n") {
			if line != "" {
				add("2", line)
			}
		}
	}
	lines = lines[:min(len(lines), max(1, m.height-3))]
	add("36", "Enter jump   ^N new   ^G refresh   Esc back")
	add("2", "^R rename   ^X close session   ^D remove worktree")
	view := tea.NewView(strings.Join(lines, "\n"))
	view.AltScreen = true
	return view
}

func Pick(db *store.DB, client, origin string) error {
	m := &model{db: db, origin: origin}
	m.width, m.height = 80, 24
	if err := m.load(); err != nil {
		return err
	}
	if _, err := tea.NewProgram(m).Run(); err != nil {
		return err
	}
	if m.selected == nil {
		return nil
	}
	i := *m.selected
	switch m.mode {
	case "new":
		return Open(i.path, m.text, client)
	case "rename":
		return tmux.Run("rename-session", "-t", "="+i.session+":", m.text)
	case "close", "remove":
		if m.text != "yes" {
			return nil
		}
		return i.close(client, "", m.mode == "remove", command.Interactive)
	}
	if i.session == "" {
		return Open(i.path, "", client)
	}
	s, err := attention.Read(db)
	if err != nil {
		return err
	}
	return s.Jump(db, client, i.session)
}

func (i item) close(client, sessionID string, remove bool, run func(string, ...string) error) error {
	current, err := tmux.Output("display-message", "-p", "-c", client, "#{session_name}")
	if err != nil {
		return err
	}
	if current == i.session {
		return fmt.Errorf("switch away from the current session first")
	}
	if sessionID == "" {
		sessionID = "=" + i.session + ":"
	}
	if i.session != "" {
		actual, err := tmux.Output("display-message", "-p", "-t", sessionID, "#{session_path}")
		if err != nil || canonical(actual) != i.path {
			return fmt.Errorf("session changed, refresh and retry")
		}
	}
	if remove {
		if err := i.checkRemoval(); err != nil {
			return err
		}
		if err := run("git", "-C", i.root, "worktree", "remove", i.path); err != nil {
			return err
		}
	}
	if i.session != "" {
		return tmux.Run("kill-session", "-t", sessionID)
	}
	return nil
}

func (i item) checkRemoval() error {
	if !i.linked() {
		return fmt.Errorf("refusing to remove main checkout")
	}
	branch, err := command.Output("git", "-C", i.path, "branch", "--show-current")
	if err != nil || branch != "" {
		return err
	}
	// Git allows removing a clean detached checkout even when its HEAD is
	// the only reference to a commit. Only count refs that survive removal.
	ref, err := command.Output("git", "-C", i.path, "for-each-ref", "--contains=HEAD", "--count=1",
		"--format=%(refname)", "refs/heads", "refs/remotes", "refs/tags")
	if err != nil {
		return err
	}
	if ref == "" {
		return fmt.Errorf("create a branch or tag for the detached commit before deleting this worktree")
	}
	return nil
}
