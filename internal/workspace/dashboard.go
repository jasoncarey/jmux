package workspace

import (
	"cmp"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/jasoncarey/jmux/internal/attention"
	"github.com/jasoncarey/jmux/internal/command"
	"github.com/jasoncarey/jmux/internal/note"
	"github.com/jasoncarey/jmux/internal/provider"
	"github.com/jasoncarey/jmux/internal/store"
	"github.com/jasoncarey/jmux/internal/tmux"
	"github.com/jasoncarey/jmux/internal/transcript"
)

type dashboardRow struct {
	key, title, path, app string
	branch, parent        string
	hasChildren           bool
	run                   attention.Run
	conversation          transcript.Conversation
}

func (r dashboardRow) bare() bool { return r.hasChildren && r.branch == "" }

const (
	agentsList = iota
	projectsList
	historyList
	listCount
)

const (
	detailsBox      = 3
	conversationBox = 4
	notesBox        = 5
)

type dashboardList struct {
	rows  []dashboardRow
	index int
	query string
}

func (l *dashboardList) current() dashboardRow {
	if len(l.rows) == 0 {
		return dashboardRow{}
	}
	return l.rows[l.index]
}

type dashboard struct {
	db                          *store.DB
	ask                         *questionPicker
	questionTitles              map[string]string
	client                      string
	live                        attention.Snapshot
	list                        int
	detail, cardOffset          int
	prefix                      bool
	lists                       [listCount]dashboardList
	searching, loading, reading bool
	adding, removing            bool
	deleting                    *item
	input, project              string
	pins                        []string
	trees, agentTrees           map[string]item
	folded                      map[string]bool
	conversations               []transcript.Conversation
	providerIndex               int
	counts                      map[string]int
	limits                      limitsMsg
	limitsChecked               time.Time
	latest                      map[string]transcript.Conversation
	notice                      string
	width, height, offset       int
	preview                     dashboardPreview
	inspecting                  bool
	generation                  int
}

type dashboardPreview struct {
	notes      string
	notesErr   error
	notesWidth int
	notesLines []string
	expanded   bool
	generation int
	screen     string
	thread     transcript.Conversation
	transcript.Thread
	err   error
	width int
	lines []dashboardLine
}

type historyMsg struct {
	list   []transcript.Conversation
	latest map[string]transcript.Conversation
	err    error
}

func ShowDashboard() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	client, err := tmux.ClientName()
	if err != nil {
		return err
	}
	if client == "" {
		return errors.New("run inside an attached tmux client")
	}
	args := []string{"display-popup", "-c", client, "-B", "-EE", "-d", "#{pane_current_path}", "-w", "100%", "-h", "100%", "-e", "JMUX_CLIENT=" + client}
	for _, key := range []string{"JMUX_PROVIDER", "JMUX_PINS", "JMUX_WORKTREE", "JMUX_STATE_DIR", "JMUX_LEGACY_HOOKS", "CODEX_HOME", "CLAUDE_CONFIG_DIR"} {
		if value, ok := os.LookupEnv(key); ok {
			args = append(args, "-e", key+"="+value)
		}
	}
	return command.Interactive("tmux", append(args, exe, "__dashboard")...)
}

func Dashboard(db *store.DB, client string) error {
	s, err := attention.Peek(db)
	if err != nil {
		return err
	}
	d := &dashboard{db: db, client: client, live: s}
	d.refreshAgentTrees()
	d.filter("")
	d.loadProjects("")
	_, err = tea.NewProgram(d, tea.WithColorProfile(colorprofile.TrueColor)).Run()
	return err
}

func (d *dashboard) active() *dashboardList { return &d.lists[d.list] }
func (d *dashboard) current() dashboardRow  { return d.active().current() }

func (d *dashboard) matches(r dashboardRow, query string) bool {
	if query != "" {
		text := strings.ToLower(strings.Join([]string{r.title, r.app, r.path, r.branch, r.parent, r.run.StateLabel(), r.conversation.ID}, " "))
		if r.run.ID != "" {
			text += " " + agentLabel(r.run.StateLabel())
			if r.run.Reviewer {
				text += " reviewer"
			}
			if d.live.Panes[r.run.Pane].Question {
				text += " " + strings.ToLower(d.questionTitles[r.run.Conversation])
			}
		}
		for word := range strings.FieldsSeq(strings.ToLower(query)) {
			if !strings.Contains(text, word) {
				return false
			}
		}
	}
	return true
}

func (d *dashboard) filter(keep string) { d.filterList(d.list, keep) }

func (d *dashboard) filterList(list int, keep string) {
	l := &d.lists[list]
	l.rows = nil
	l.index = 0
	switch list {
	case projectsList:
		d.addProjects(l)
	case historyList:
		d.counts = make(map[string]int)
		for _, c := range d.conversations {
			if d.project != "" && !d.inProject(c.Directory) {
				continue
			}
			row := dashboardRow{key: c.Provider + "/" + c.ID, title: c.Title, path: c.Directory, app: c.Provider, conversation: c}
			if !d.matches(row, l.query) {
				continue
			}
			d.counts[""]++
			d.counts[c.Provider]++
			if app := historyProviders[d.providerIndex]; app == "" || app == c.Provider {
				l.rows = append(l.rows, row)
			}
		}
	default:
		d.addAgents(l)
	}
	for i, r := range l.rows {
		if r.key == keep {
			l.index = i
			break
		}
	}
}

// Discover branches when an agent appears in a new checkout, not on every
// status tick or keystroke. Keep the session name for non-Git directories.
func (d *dashboard) refreshAgentTrees() {
	var paths []string
	refresh := false
	for _, run := range d.live.Runs {
		if run.Command != "" || !provider.Supported(run.Provider) {
			continue
		}
		path := d.live.Panes[run.Pane].Path
		paths = append(paths, path)
		if _, ok := d.agentTrees[path]; !ok {
			refresh = true
		}
	}
	if !refresh {
		return
	}
	trees := worktrees(paths)
	d.agentTrees = make(map[string]item, len(paths))
	for _, path := range paths {
		d.agentTrees[path] = trees[canonical(path)]
	}
}

func (d *dashboard) addAgents(l *dashboardList) {
	best := make(map[string]attention.Run)
	for _, run := range d.live.Runs {
		if run.Command != "" || !provider.Supported(run.Provider) {
			continue
		}
		p := d.live.Panes[run.Pane]
		tree := d.agentTrees[p.Path]
		group := cmp.Or(tree.root, p.Name)
		row := dashboardRow{key: run.ID, title: p.Name, path: p.Path, app: run.Provider, run: run, parent: group, branch: tree.branch}
		if p.Question {
			row.title = "Question " + run.Pane
		}
		if !d.matches(row, l.query) {
			continue
		}
		l.rows = append(l.rows, row)
		if prev, ok := best[group]; !ok || run.Compare(prev) < 0 {
			best[group] = run
		}
	}
	// Promote the whole project for a pending request. Keep equally busy
	// projects in a stable order as their individual agents change state.
	slices.SortFunc(l.rows, func(a, b dashboardRow) int {
		if a.parent != b.parent {
			x, y := best[a.parent], best[b.parent]
			if x.Pending() || y.Pending() {
				if order := x.Compare(y); order != 0 {
					return order
				}
			}
			return cmp.Or(x.ComparePriority(y), strings.Compare(filepath.Base(a.parent), filepath.Base(b.parent)), strings.Compare(a.parent, b.parent))
		}
		if a.run.Pending() || b.run.Pending() {
			return cmp.Or(a.run.Compare(b.run), strings.Compare(a.key, b.key))
		}
		if a.run.Reviewer != b.run.Reviewer {
			if a.run.Reviewer {
				return 1
			}
			return -1
		}
		return cmp.Or(a.run.ComparePriority(b.run), strings.Compare(a.branch, b.branch), strings.Compare(a.app, b.app), strings.Compare(a.key, b.key))
	})
}

func (d *dashboard) Init() tea.Cmd { return tea.Batch(watchActivity(d.db), d.inspect(true)) }

func (d *dashboard) inspect(reset bool) tea.Cmd {
	if reset {
		d.offset, d.cardOffset = 0, 0
		d.preview = dashboardPreview{}
	}
	d.generation++
	row, gen := d.current(), d.generation
	d.inspecting = false
	if row.key == "" {
		d.reading = false
		return nil
	}
	if d.list == projectsList {
		row.run = d.projectAgent(row.path)
		row.app = row.run.Provider
		row.conversation = d.latest[row.path]
	}
	project := d.list == projectsList
	path := d.notePath()
	d.inspecting = true
	previous := d.preview
	return func() tea.Msg {
		p := readConversation(row, project, previous, gen)
		if path != "" {
			p.notes, p.notesErr = note.Worktree(d.db, path)
			if p.notes == previous.notes {
				p.notesWidth, p.notesLines = previous.notesWidth, previous.notesLines
			} else {
				p.notesWidth, p.notesLines = 0, nil
			}
		}
		return p
	}
}

func readConversation(row dashboardRow, project bool, previous dashboardPreview, gen int) dashboardPreview {
	p := dashboardPreview{generation: gen}
	c := row.conversation
	// Approval prompts live in the terminal and may not be in the transcript.
	if row.run.Conversation != "" && (project || (row.run.State != "permission" && row.run.State != "failed")) {
		if live, ok := transcript.Live(row.app, row.run.Conversation, previous.thread); ok {
			c = live
		}
	}
	if c.ID != "" {
		if previous.thread == c && previous.err == nil {
			previous.generation = gen
			return previous
		}
		p.thread = c
		p.Thread, p.err = c.Read()
		if p.err == nil && len(p.Messages) > 0 {
			return p
		}
	}
	if project || row.run.Pane == "" {
		return p
	}
	p = dashboardPreview{generation: gen}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	p.screen, p.err = command.LimitedOutput(ctx, 256<<10, "tmux", "capture-pane", "-p", "-J", "-S", "-200", "-t", row.run.Pane)
	p.screen = strings.TrimSpace(p.screen)
	return p
}

func (d *dashboard) loadHistory() tea.Cmd {
	if d.loading {
		return nil
	}
	d.loading = true
	return func() tea.Msg {
		list, err := transcript.History()
		latest := make(map[string]transcript.Conversation)
		for _, c := range list {
			if _, ok := latest[c.Directory]; !ok {
				latest[c.Directory] = c
				path := canonical(c.Directory)
				if _, ok := latest[path]; !ok {
					latest[path] = c
				}
			}
		}
		return historyMsg{list, latest, err}
	}
}

func (d *dashboard) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch k := msg.(type) {
	case notesClosed:
		if k.err != nil {
			d.notice = k.err.Error()
		}
		return d, d.inspect(true)
	case questionClosed:
		return d, d.afterQuestion(k)
	case tea.WindowSizeMsg:
		d.width, d.height = k.Width, k.Height
	case activityMsg:
		next := watchActivity(d.db)
		if k.err != nil {
			d.notice = k.err.Error()
			return d, next
		}
		d.live = k.snapshot
		if d.list == historyList && !d.loading && time.Since(d.limitsChecked) >= time.Minute {
			return d, tea.Batch(next, d.readLimits())
		}
		if d.list != historyList {
			before := d.current()
			d.refreshAgentTrees()
			d.filterList(agentsList, d.lists[agentsList].current().key)
			after := d.current()
			changed := before.key != after.key || before.run.Conversation != after.run.Conversation
			if changed || (after.run.State == "permission" && before.run.State != "permission") {
				return d, tea.Batch(next, d.inspect(true))
			}
			if d.offset == 0 && !d.inspecting {
				return d, tea.Batch(next, d.inspect(false))
			}
		}
		return d, next
	case limitsMsg:
		d.limits = k
	case historyMsg:
		d.loading = false
		d.conversations, d.latest = k.list, k.latest
		if d.list != agentsList {
			if k.err != nil {
				d.notice = "Some history unavailable · " + k.err.Error()
			}
			d.filter(d.current().key)
			if d.list == historyList {
				return d, tea.Batch(d.inspect(true), d.readLimits())
			}
			return d, d.inspect(true)
		}
	case dashboardPreview:
		if k.generation == d.generation {
			d.preview = k
			d.inspecting = false
			row := d.current()
			if d.live.Panes[row.run.Pane].Question && k.thread.Title != "" {
				if d.questionTitles == nil {
					d.questionTitles = make(map[string]string)
				}
				d.questionTitles[k.thread.ID] = k.thread.Title
			}
		}
	case tea.KeyPressMsg:
		return d, d.key(k)
	case tea.PasteMsg:
		if d.ask != nil {
			d.ask.filter(d.ask.query + clean(k.Content))
		} else if d.adding {
			d.input += clean(k.Content)
		} else if d.searching || d.typeToFilter() {
			return d, d.setQuery(d.active().query + clean(k.Content))
		}
	}
	return d, nil
}

func (d *dashboard) typeToFilter() bool {
	return d.list != historyList && d.detail == 0 && !d.reading && !d.adding && !d.removing && d.deleting == nil
}

func (d *dashboard) setQuery(query string) tea.Cmd {
	before := d.current().key
	d.active().query = query
	d.filter("")
	if before == d.current().key {
		return nil
	}
	return d.inspect(true)
}

func (d *dashboard) showHistory(project string) tea.Cmd {
	d.project, d.list, d.reading = project, historyList, false
	d.detail, d.providerIndex = 0, 0
	d.active().query = ""
	d.filter("")
	return tea.Batch(d.inspect(true), d.loadHistory())
}

func (d *dashboard) focusedBox() int {
	if d.detail != 0 {
		return d.detail
	}
	return d.list + 1
}

func (d *dashboard) focusBox(number int) tea.Cmd {
	d.reading = false
	d.offset, d.cardOffset = 0, 0
	if number >= detailsBox {
		d.detail = number
		return nil
	}
	d.detail = 0
	if d.list == number-1 {
		return nil
	}
	d.list = number - 1
	if d.list == projectsList {
		return tea.Batch(d.inspect(true), d.loadHistory())
	}
	return d.inspect(true)
}

func (d *dashboard) detailKey(key string) tea.Cmd {
	switch key {
	case "esc", "ctrl+h":
		d.detail, d.cardOffset = 0, 0
	case "space", "enter", "ctrl+l":
		if d.detail == conversationBox && d.current().key != "" {
			d.reading = true
			d.offset = 0
		}
	case "ctrl+j", "ctrl+k", "pgup", "pgdown", "ctrl+u", "ctrl+d", "home", "end":
		if d.width < 34 || d.height < 16 {
			return nil
		}
		_, _, w, h := d.dimensions()
		card := d.projectCards(w, h)[d.detail-detailsBox]
		d.cardOffset = scrollPosition(key, d.cardOffset, card.height, len(card.lines))
	}
	return nil
}

func (d *dashboard) key(k tea.KeyPressMsg) tea.Cmd {
	key := k.String()
	if key == "ctrl+c" {
		return tea.Quit
	}
	d.notice = ""
	if d.ask != nil {
		return d.questionKey(k)
	}
	if d.removing {
		if key == "y" {
			d.editProject()
			return d.inspect(true)
		} else {
			d.removing = false
		}
		return nil
	}
	if d.adding || d.deleting != nil {
		switch key {
		case "esc":
			d.adding = false
			d.deleting = nil
		case "enter":
			if d.deleting != nil {
				target := *d.deleting
				d.deleting = nil
				if d.input != "yes" {
					return nil
				}
				d.closeProject(target, true)
				return d.inspect(true)
			}
			d.editProject()
			return d.inspect(true)
		case "backspace":
			d.input = back(d.input)
		case "ctrl+u":
			d.input = ""
		default:
			d.input += k.Text
		}
		return nil
	}
	if d.prefix {
		d.prefix = false
		if key == "n" || key == "p" {
			if d.list == historyList {
				d.project, d.list, d.reading = "", agentsList, false
				d.refreshAgentTrees()
				d.filter(d.current().key)
				return d.inspect(true)
			}
			return d.showHistory("")
		}
		return nil
	}
	if key == "ctrl+a" && !d.searching {
		d.prefix = true
		return nil
	}
	if d.list != historyList && (d.reading || d.detail != 0 || d.active().query == "") {
		switch key {
		case "1", "2", "3", "4", "5":
			return d.focusBox(int(key[0] - '0'))
		}
	}
	l := d.active()
	if d.typeToFilter() || d.searching {
		switch key {
		case "esc":
			if l.query == "" && !d.searching {
				return tea.Quit
			}
			d.searching = false
			return d.setQuery("")
		case "ctrl+u":
			if l.query != "" || d.searching {
				return d.setQuery("")
			}
		case "backspace":
			return d.setQuery(back(l.query))
		case "enter":
			if d.searching {
				d.searching = false
				return nil
			}
		default:
			if k.Text != "" && (d.searching || l.query != "" || key != "space") {
				return d.setQuery(l.query + k.Text)
			}
		}
		if d.searching {
			return nil
		}
	}
	if d.reading {
		switch key {
		case "esc", "space", "q", "ctrl+h":
			d.reading = false
			d.offset = 0
			return nil
		case "enter":
			// Open the same selection as in the list.
		default:
			d.scrollPreview(key)
			return nil
		}
	}
	if key == "ctrl+e" && d.list != historyList && d.detail != conversationBox {
		return d.editNotes()
	}
	if !d.reading && d.detail != 0 {
		return d.detailKey(key)
	}
	switch key {
	case "esc", "q":
		return tea.Quit
	case "ctrl+o":
		if d.list == projectsList && d.current().path != "" {
			return d.showHistory(d.current().path)
		}
		if d.list == historyList && d.project != "" {
			return d.showHistory("")
		}
		return nil
	case "space":
		if d.list == projectsList {
			d.foldProject("space")
			return d.inspect(true)
		}
		if d.current().key != "" {
			d.reading = true
		}
		return nil
	case "ctrl+n":
		switch d.list {
		case agentsList:
			d.chooseQuestionProject()
		case projectsList:
			d.input = ""
			d.adding = true
		}
		return nil
	case "ctrl+x":
		if d.list == agentsList && d.live.Panes[d.current().run.Pane].Question {
			return d.closeQuestion(d.current().run)
		}
		if d.list == projectsList {
			target := d.projectTarget()
			if target.sessionID != "" {
				d.closeProject(target, false)
				return d.inspect(true)
			}
		}
		return nil
	case "ctrl+p":
		d.removing = d.list == projectsList && slices.Contains(d.pins, d.current().path)
		return nil
	case "ctrl+h", "ctrl+l":
		if d.list == agentsList && key == "ctrl+l" {
			d.reading = d.current().key != ""
			return nil
		}
		if d.list == historyList {
			step := 1
			if key == "ctrl+h" {
				step = -1
			}
			d.providerIndex = (d.providerIndex + step + len(historyProviders)) % len(historyProviders)
			d.filter(d.current().key)
			return d.inspect(true)
		}
		if d.list == projectsList {
			if key == "ctrl+h" {
				d.foldProject("left")
			} else {
				d.foldProject("right")
			}
			return d.inspect(true)
		}
		return nil
	case "ctrl+r", "r":
		if d.list == historyList {
			return d.loadHistory()
		}
		d.agentTrees = nil
		d.refreshAgentTrees()
		d.filterList(agentsList, d.lists[agentsList].current().key)
		d.loadProjects(d.lists[projectsList].current().key)
		return tea.Batch(d.inspect(true), d.loadHistory())
	case "/":
		d.searching = d.list == historyList && !d.reading
		return nil
	case "ctrl+j":
		l.index = min(l.index+1, max(0, len(l.rows)-1))
	case "ctrl+k":
		l.index = max(0, l.index-1)
	case "pgup", "pgdown", "ctrl+u", "ctrl+d", "home", "end":
		if d.list == projectsList && key == "ctrl+d" {
			target := d.projectTarget()
			if target.linked() {
				d.input = ""
				d.deleting = &target
			} else {
				d.notice = "Select a linked worktree to delete"
			}
			return nil
		}
		if d.list != historyList {
			d.focusBox(conversationBox)
			return d.detailKey(key)
		}
		d.scrollPreview(key)
		return nil
	case "enter":
		if row := d.current(); row.key != "" {
			if row.bare() {
				d.foldProject("right")
				l.index++
				return d.inspect(true)
			}
			cmd, err := d.open(row)
			if err != nil {
				d.notice = err.Error()
				return nil
			}
			return cmd
		}
		return nil
	default:
		return nil
	}
	return d.inspect(true)
}

func (d *dashboard) open(row dashboardRow) (tea.Cmd, error) {
	s, err := attention.Peek(d.db)
	if err != nil {
		return nil, err
	}
	if d.list == projectsList {
		if session := projectSession(s, row.path); session != "" {
			return tea.Quit, tmux.Run("switch-client", "-c", d.client, "-t", session)
		}
		return tea.Quit, Open(row.path, "", d.client)
	}
	for _, r := range s.Runs {
		if r.Command != "" || r.Provider != row.app {
			continue
		}
		if r.ID == row.run.ID || (row.conversation.ID != "" && r.Conversation == row.conversation.ID) {
			if p := s.Panes[r.Pane]; p.Question {
				if p.Attached {
					return nil, errors.New("question already open in another client")
				}
				if r.State == "reply" {
					if err := s.Ack(d.db, r.Pane); err != nil {
						return nil, err
					}
				}
				return attachQuestion(p.Session, r.Pane)
			}
			return tea.Quit, tmux.Run("switch-client", "-c", d.client, "-t", r.Pane, ";", "select-pane", "-t", r.Pane)
		}
	}
	if row.run.ID != "" {
		return nil, errors.New("agent closed · select another agent")
	}
	return tea.Quit, d.resume(row.conversation, s)
}

func (d *dashboard) resume(c transcript.Conversation, s attention.Snapshot) error {
	if !provider.CanResume(c.Provider, c.ID) {
		return errors.New("invalid conversation ID")
	}
	if _, err := exec.LookPath(c.Provider); err != nil {
		return err
	}
	info, err := os.Stat(c.Directory)
	if !filepath.IsAbs(c.Directory) || err != nil || !info.IsDir() {
		return errors.New("original directory unavailable")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	path := canonical(c.Directory)
	// Reuse a matching workspace. Never replace a running pane.
	session := projectSession(s, path)
	args := []string{"new-window", "-d", "-t", session + ":"}
	if session == "" {
		name, err := sessionName(path, path)
		if err != nil {
			return err
		}
		args = []string{"new-session", "-d", "-s", name}
	}
	args = append(args, "-P", "-F", "#{pane_id}", "-c", path, "-n", providerName(c.Provider), "-e", "JMUX_STATE_DIR="+d.db.Root)
	for _, key := range []string{"JMUX_LEGACY_HOOKS", "CLAUDE_CONFIG_DIR", "CODEX_HOME"} {
		if v, ok := os.LookupEnv(key); ok {
			args = append(args, "-e", key+"="+v)
		}
	}
	pane, err := tmux.Output(append(args, exe, "run", "--resume-id", c.ID, c.Provider)...)
	if err != nil {
		return err
	}
	return tmux.Run("switch-client", "-c", d.client, "-t", pane, ";", "select-pane", "-t", pane)
}

func projectSession(s attention.Snapshot, path string) string {
	return projectPane(s, path).Session
}

func projectPane(s attention.Snapshot, path string) attention.Pane {
	var pane attention.Pane
	for _, p := range s.Panes {
		if !p.Question && canonical(p.Path) == path && (pane.Session == "" || p.Session < pane.Session) {
			pane = p
		}
	}
	return pane
}

// The reader follows the end of the transcript as new messages arrive.
func (d *dashboard) scrollPreview(key string) {
	width, height := d.previewSize()
	count := len(d.previewLines(width))
	end := max(0, count-height)
	d.offset = end - scrollPosition(key, end-d.offset, height, count)
}

func scrollPosition(key string, start, height, count int) int {
	end := max(0, count-height)
	start = min(end, max(0, start))
	step := max(1, height-1)
	switch key {
	case "home":
		return 0
	case "end":
		return end
	case "ctrl+j", "ctrl+k":
		step = 1
	case "ctrl+u", "ctrl+d":
		step = max(1, height/2)
	case "pgup", "pgdown":
	default:
		return start
	}
	if key == "ctrl+k" || key == "pgup" || key == "ctrl+u" {
		return max(0, start-step)
	}
	return min(end, start+step)
}
