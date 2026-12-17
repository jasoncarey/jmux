package workspace

import (
	"cmp"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/jasoncarey/jmux/internal/provider"
	"github.com/jasoncarey/jmux/internal/store"
	"github.com/jasoncarey/jmux/internal/tmux"
)

type sideModel struct {
	menu                            sessionMenu
	db                              *store.DB
	origin, pane, agent             string
	data                            sideData
	rows                            []sideNode
	fold                            map[string]bool
	width, height, index, scroll    int
	mode, query, input, message     string
	caret                           int
	presets                         []preset
	choice                          int
	edit                            preset
	target                          sideNode
	branch, instruction             string
	autoReview                      bool
	popup, launchOnStart            bool
	completed                       string
	refreshing, again, busy, follow bool
}

func Sidebar(db *store.DB, origin string, launch bool) error {
	pane := os.Getenv("TMUX_PANE")
	if pane == "" {
		return errors.New("sidebar requires a tmux pane")
	}
	m := &sideModel{db: db, origin: origin, pane: pane, agent: cmp.Or(os.Getenv("JMUX_PROVIDER"), "claude"), width: sideWidth, height: 24, fold: map[string]bool{}}
	if !provider.Supported(m.agent) {
		return errors.New("JMUX_PROVIDER must be claude or codex")
	}
	var err error
	m.presets, err = readPresets(db.Root, m.agent)
	if err != nil {
		return err
	}
	m.launchOnStart = launch
	if err = tmux.Run("set-option", "-p", "-t", pane, "@jmux_sidebar", "1"); err != nil {
		return err
	}
	_, err = tea.NewProgram(m, tea.WithColorProfile(colorprofile.TrueColor)).Run()
	return err
}

func (m *sideModel) Init() tea.Cmd {
	if m.popup {
		return sideTimer()
	}
	if m.launchOnStart {
		return tea.Batch(m.refresh(false), sideTimer(), m.dialog("pins"))
	}
	return tea.Batch(m.refresh(false), sideTimer())
}
func sideTimer() tea.Cmd {
	return tea.Tick(2*time.Second, func(time.Time) tea.Msg { return sideTick{} })
}

func (m *sideModel) refresh(force bool) tea.Cmd {
	if m.refreshing {
		m.again = m.again || force || m.follow
		return nil
	}
	m.refreshing = true
	old := m.data
	if force {
		old.trees = nil
		old.discovered = time.Time{}
	}
	return func() tea.Msg { return loadSide(m.db, m.origin, m.pane, old) }
}

type sideTick struct{}
type sideDone struct {
	action string
	err    error
}

func (m *sideModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmd := m.update(msg)
	if m.popup && m.mode == "" && !m.busy {
		return m, tea.Quit
	}
	return m, cmd
}

func (m *sideModel) update(msg tea.Msg) tea.Cmd {
	switch k := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = k.Width, k.Height
	case sideTick:
		return tea.Batch(m.refresh(false), sideTimer())
	case sideData:
		m.refreshing = false
		if m.again {
			m.again = false
			return m.refresh(true)
		}
		if k.err != nil {
			m.message = k.err.Error()
		} else {
			key := m.current().key
			if m.follow {
				key = ""
				m.follow = false
			}
			m.data = k
			m.filter(key)
			if m.mode == "note" {
				if n := m.current(); n.key == m.target.key && n.path == m.target.path {
					m.target = n
				} else {
					m.mode, m.scroll = "", 0
				}
			}
			if m.inMenu() {
				m.menuPage(m.mode, m.menu.current().key)
			}
		}
		return nil
	case popupResult:
		if k.presets != nil {
			m.presets, m.choice = k.presets, k.choice
		}
		return m.update(k.sideDone)
	case sideDone:
		m.busy = false
		m.message = ""
		if m.popup {
			if k.err != nil {
				m.mode, m.message = "error", k.err.Error()
				return nil
			}
			m.completed, m.mode = k.action, ""
			return tea.Quit
		}
		if k.err != nil {
			m.message = k.err.Error()
		} else if k.action == "new" || k.action == "launch" || k.action == "visit" {
			m.query = ""
			m.follow = true
		}
		return m.refresh(k.action == "remove" || k.action == "new" || k.action == "send")
	case tea.PasteMsg:
		if m.multiline() {
			m.typeText(cleanAgentPaste(k.Content))
		} else if m.typing() {
			m.typeText(clean(k.Content))
		}
	case tea.KeyPressMsg:
		if !m.busy {
			return m.key(k)
		}
	case tea.MouseWheelMsg:
		if m.multiline() {
			d := m.descriptionLayout()
			if k.Button == tea.MouseWheelUp && d.first > 0 {
				m.scroll--
			}
			if k.Button == tea.MouseWheelDown && d.first+d.height < len(d.rows) {
				m.scroll++
			}
			return nil
		}
		if m.popup && !m.busy && !m.inMenu() && !m.typing() {
			if k.Button == tea.MouseWheelUp {
				return m.panelKey("up")
			}
			if k.Button == tea.MouseWheelDown {
				return m.panelKey("down")
			}
		}
		if !m.busy && m.inMenu() {
			if k.Button == tea.MouseWheelUp {
				return m.menuKey("up")
			}
			if k.Button == tea.MouseWheelDown {
				return m.menuKey("down")
			}
		}
		if !m.busy && m.mode == "" {
			if k.Button == tea.MouseWheelUp {
				m.index = max(0, m.index-1)
			}
			if k.Button == tea.MouseWheelDown {
				m.index = min(m.index+1, max(0, len(m.rows)-1))
			}
		}
	case tea.MouseClickMsg:
		if m.multiline() && k.Button == tea.MouseLeft {
			m.clickDescription(k.X, k.Y)
			return nil
		}
		if m.busy || k.Button != tea.MouseLeft || (m.mode != "" && !m.inMenu()) {
			break
		}
		lines := m.visibleRows()
		y := k.Y - m.bodyTop()
		if y < 0 || y >= len(lines) || lines[y] < 0 {
			break
		}
		if m.inMenu() {
			m.menu.index = lines[y]
			return m.menuKey("enter")
		}
		m.index = lines[y]
		if !m.current().leaf() && k.X < 6+m.inset() {
			m.toggle()
			return nil
		}
		return m.open()
	}
	return nil
}

func (m *sideModel) typing() bool {
	switch m.mode {
	case "search", "name", "branch", "bug fix", "fix branch", "task branch", "instruction", "close", "remove", "rename":
		return true
	}
	return false
}

func (m *sideModel) typeText(s string) {
	if len(m.input)+len(s) > 4096 {
		m.message = "Input too long"
		return
	}
	if m.multiline() {
		m.scroll = 0
		m.input = m.input[:m.caret] + s + m.input[m.caret:]
		m.caret += len(s)
		return
	}
	m.input += s
	if m.mode == "search" {
		m.query = m.input
		m.filter("-")
	}
}

func (m *sideModel) toggle() {
	n := m.current()
	m.fold[n.key] = !m.fold[n.key]
	m.filter(n.key)
}

func (m *sideModel) key(k tea.KeyPressMsg) tea.Cmd {
	key := k.String()
	if m.multiline() {
		m.scroll = 0
	}
	if key == "ctrl+c" {
		return tea.Quit
	}
	if m.mode != "error" {
		m.message = ""
	}
	if key == "ctrl+n" || m.mode == "" && key == "n" {
		if !m.popup {
			return m.dialog("pins")
		}
		m.menu = sessionMenu{}
		m.caret = 0
		m.input, m.query, m.scroll = "", "", 0
		m.menuPage("pins", "")
		return m.refresh(true)
	}
	if m.inMenu() {
		return m.menuKey(key)
	}
	if key == "esc" {
		switch m.mode {
		case "send":
			m.mode, m.input, m.caret, m.scroll = "instruction", m.instruction, len(m.instruction), 0
			return nil
		case "send fix":
			m.mode, m.input, m.scroll = "fix branch", m.branch, 0
			return nil
		case "fix branch":
			m.branch, m.input, m.mode = m.input, m.instruction, "bug fix"
			m.caret = len(m.input)
			return nil
		case "branch":
			m.input = ""
			m.menuPage("presets", "")
			return nil
		case "bug fix":
			m.input, m.caret = "", 0
			m.menuPage("worktrees", "bug")
			return nil
		}
		if m.mode == "search" || m.mode == "" && m.query != "" {
			key := m.current().key
			if m.mode == "search" {
				key = m.target.key
			}
			m.query = ""
			m.filter(key)
		} else if m.mode == "" {
			return m.run("back")
		}
		m.mode, m.input, m.scroll = "", "", 0
		return nil
	}
	if m.multiline() {
		if key == "enter" {
			return m.submit()
		}
		m.editDescription(k)
		return nil
	}
	if m.typing() {
		switch key {
		case "backspace":
			m.input = back(m.input)
			m.typeText("")
		case "ctrl+u":
			m.input = ""
			m.typeText("")
		case "enter":
			return m.submit()
		default:
			m.typeText(k.Text)
		}
		return nil
	}
	if m.mode != "" {
		return m.panelKey(key)
	}
	n := m.current()
	switch key {
	case "q":
		return tea.Quit
	case "tab":
		return m.run("back")
	case "?":
		return m.dialog("help")
	case "/":
		m.target = n
		m.mode, m.input = "search", m.query
	case "j", "down":
		m.index = min(m.index+1, max(0, len(m.rows)-1))
	case "k", "up":
		m.index = max(0, m.index-1)
	case "g", "home":
		m.index = 0
	case "G", "end":
		m.index = max(0, len(m.rows)-1)
	case "h", "left":
		m.foldNode(true)
	case "l", "right":
		m.foldNode(false)
	case "ctrl+g":
		return m.refresh(true)
	case "a":
		m.agent = otherAgent(m.agent)
		copy(m.presets, standardPresets(m.agent))
		m.message = "Task agent · " + providerName(m.agent)
	case "p":
		m.choice = (m.choice + 1) % len(m.presets)
	case "e":
		return m.dialog("setup")
	case "enter":
		return m.open()
	default:
		if n.key == "" {
			return nil
		}
		m.target = n
		switch key {
		case "t":
			if n.root == "" {
				m.message = "Select a Git worktree"
				return nil
			}
			return m.dialog("task branch")
		case "w":
			if !n.folder() {
				return m.run("launch")
			}
		case "r":
			if !n.folder() && n.root != "" {
				return m.dialog("review")
			}
		case "x", "ctrl+x", "ctrl+r":
			if !n.folder() && n.session != "" {
				if key == "ctrl+r" {
					return m.dialog("rename")
				}
				return m.dialog("close")
			}
		case "d", "ctrl+d":
			if n.linked() && !n.folder() {
				return m.dialog("remove")
			} else {
				m.message = "Select a linked worktree"
			}
		}
	}
	return nil
}

func (m *sideModel) open() tea.Cmd {
	n := m.current()
	if n.key == "" {
		return nil
	}
	if n.folder() {
		m.toggle()
		return nil
	}
	m.target = n
	if n.note.ID != "" {
		return m.dialog("note")
	}
	return m.run("visit")
}

func (m *sideModel) panelKey(key string) tea.Cmd {
	if m.mode != "setup" {
		switch key {
		case "j", "down":
			m.scroll = min(m.scroll+1, max(0, len(m.panelRows())-m.body()))
			return nil
		case "k", "up":
			m.scroll = max(0, m.scroll-1)
			return nil
		}
	}
	switch m.mode {
	case "send", "send fix", "review":
		m.scroll = 0
		if key == "r" && m.mode == "send fix" {
			m.autoReview = !m.autoReview
		}
		if key == "y" {
			return m.run(m.mode)
		}
		if key == "n" {
			m.mode = ""
		}
	case "setup":
		switch key {
		case "1", "2", "3", "4":
			if len(m.edit.Apps) < 6 {
				m.edit.Apps = append(m.edit.Apps, apps[key[0]-'1'])
			}
		case "backspace":
			if n := len(m.edit.Apps); n > 0 {
				m.edit.Apps = m.edit.Apps[:n-1]
			}
		case "tab", "l", "right":
			m.edit.Layout = layouts[(slices.Index(layouts, m.edit.Layout)+1)%len(layouts)]
		case "enter":
			if len(m.edit.Apps) > 0 {
				m.mode = "name"
			}
		}
	default:
		switch key {
		case "q", "?", "enter":
			m.mode = ""
			m.scroll = 0
		}
	}
	return nil
}

func (m *sideModel) submit() tea.Cmd {
	val := strings.TrimSpace(m.input)
	if m.multiline() {
		m.caret = 0
	}
	if m.mode == "fix branch" {
		if err := m.target.validateFixBranch(val); err != nil {
			m.message = err.Error()
			return nil
		}
		m.branch, m.input, m.mode = val, "", "send fix"
		return nil
	}
	m.input = ""
	if m.mode == "search" {
		m.mode = ""
		n := m.current()
		if n.key != "" {
			delete(m.fold, n.parent)
			delete(m.fold, "repo:"+n.root)
			m.query = ""
			m.filter(n.key)
		}
		return m.open()
	}
	if val == "" {
		return nil
	}
	switch m.mode {
	case "name":
		m.edit.Name = val
		presets, i, err := savePreset(m.db.Root, m.presets, m.edit)
		if err != nil {
			m.message = err.Error()
			return nil
		}
		m.presets, m.choice, m.mode = presets, i, ""
		m.completed = "preset"
	case "branch":
		m.branch = val
		return m.run("new")
	case "bug fix":
		m.instruction, m.input, m.mode = val, m.branch, "fix branch"
	case "task branch":
		m.branch, m.mode = val, "instruction"
	case "instruction":
		m.instruction, m.mode = val, "send"
	case "rename":
		m.input = val
		return m.run("rename")
	case "close", "remove":
		if val == "yes" {
			return m.run(m.mode)
		}
		m.mode = ""
	}
	return nil
}

func (m *sideModel) run(action string) tea.Cmd {
	n, side, db := m.target, m.pane, m.db
	l := launch{node: n, preset: m.presets[m.choice]}
	if action == "send fix" {
		action = "send"
		l.bugFix = true
		l.autoReview = m.autoReview
	}
	if action == "new" || action == "send" {
		l.branch = m.branch
	}
	if action == "send" || action == "review" {
		agent := m.agent
		if action == "review" {
			l.review = true
			agent = otherAgent(cmp.Or(n.job.Provider, agent))
		} else {
			l.instruction = m.instruction
		}
		l.preset = preset{"Task", "tiled", []string{agent}}
	}
	name := m.input
	m.mode, m.input, m.busy = "", "", true
	if m.popup {
		m.mode = "working"
	}
	m.message = "Working…"
	nodes := m.data.nodes
	return func() tea.Msg {
		client, err := sidebarClient(side)
		if err != nil {
			return sideDone{action, err}
		}
		switch action {
		case "back":
			err = tmux.Run("last-pane", "-t", side)
		case "visit":
			target := n.pane
			if target == "" && n.pending() {
				target = n.runs[0].Pane
			}
			if target == "" {
				for _, child := range nodes {
					if child.parent == n.key && child.pane != "" && (target == "" || child.current) {
						target = child.pane
					}
				}
			}
			if target == "" {
				err = errors.New("no live panes")
			} else {
				err = visitPane(client, side, target)
			}
		case "rename":
			err = tmux.Run("rename-session", "-t", n.sessionID, "--", name)
		case "close", "remove":
			if err = n.checkSession(action == "remove"); err == nil {
				err = n.close(client, n.sessionID, action == "remove", sidebarCommand)
			}
		default:
			err = l.start(db, client, side)
		}
		return sideDone{action, err}
	}
}
