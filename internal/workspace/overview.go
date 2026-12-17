package workspace

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/jasoncarey/jmux/internal/attention"
	"github.com/jasoncarey/jmux/internal/command"
	"github.com/jasoncarey/jmux/internal/diagnostic"
	"github.com/jasoncarey/jmux/internal/provider"
	"github.com/jasoncarey/jmux/internal/store"
	"github.com/jasoncarey/jmux/internal/task"
	"github.com/jasoncarey/jmux/internal/tmux"
)

func ShowOverview() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	client, err := tmux.ClientName()
	if err != nil {
		return err
	}
	if client == "" {
		return errors.New("run overview inside an attached tmux client")
	}
	args := []string{"display-popup", "-c", client, "-B", "-EE", "-d", "#{pane_current_path}", "-w", "100%", "-h", "100%", "-e", "JMUX_CLIENT=" + client}
	for _, key := range []string{"JMUX_PROVIDER", "JMUX_PINS", "JMUX_WORKTREE", "JMUX_STATE_DIR", "JMUX_LEGACY_HOOKS"} {
		if value, ok := os.LookupEnv(key); ok {
			args = append(args, "-e", key+"="+value)
		}
	}
	return command.Interactive("tmux", append(args, exe, "__overview")...)
}

type entry struct {
	item
	note task.Summary
}

func (e entry) group() string {
	if e.root == "" {
		return "Sessions"
	}
	return filepath.Base(e.root)
}

type section int

const (
	activeSessions section = iota
	closedPins
	otherTrees
	launcher
)

func groupOf(i item) section {
	switch {
	case i.session == "home" && i.root == "":
		return launcher
	case i.session != "":
		return activeSessions
	case i.pin != 0:
		return closedPins
	default:
		return otherTrees
	}
}

func overviewOrder(a, b item) int {
	if diff := cmp.Compare(groupOf(a), groupOf(b)); diff != 0 {
		return diff
	}
	if groupOf(a) == closedPins {
		return cmp.Compare(a.pin, b.pin)
	}
	return cmp.Or(strings.Compare(a.root, b.root), strings.Compare(a.name, b.name))
}

func (e entry) label() string { return cmp.Or(e.note.ID, e.branch, e.name) }

type overviewFocus int

const (
	focusSidebar overviewFocus = iota
	focusOutput
	focusChanges
)

type overview struct {
	branchDiff                           bool
	client                               string
	direct                               *agentInput
	reviewer                             bool
	closing                              string
	handoff                              *handoff
	processes                            *processList
	processOnly                          bool
	draft                                *draft
	pulls                                *pullList
	db                                   *store.DB
	origin, agent                        string
	all, rows                            []entry
	panes                                map[string]attention.Pane
	pinsOnly                             bool
	focus                                overviewFocus
	outputScroll                         int
	outputSnapshot                       string
	priorQuery                           string
	priorIndex                           int
	searchSelection                      entry
	index, width, height, file, scroll   int
	query, mode, input, message, summary string
	help                                 bool
	helpScroll                           int
	detail                               details
	cancel                               context.CancelFunc
	generation                           int
	loading                              bool
	action                               string
}

func Overview(db *store.DB, client, origin string) error {
	o := &overview{db: db, origin: origin, client: client, width: 80, height: 24, agent: cmp.Or(os.Getenv("JMUX_PROVIDER"), "claude")}
	if !provider.Supported(o.agent) {
		return errors.New("JMUX_PROVIDER must be claude or codex")
	}
	if err := o.load(); err != nil {
		return err
	}
	origin = canonical(origin)
	longest := 0
	for j, e := range o.rows {
		if groupOf(o.rows[0].item) == activeSessions && e.session == "" {
			break
		}
		if e.root != "" && len(e.path) > longest && (e.path == origin || strings.HasPrefix(origin, e.path+"/")) {
			o.index, longest = j, len(e.path)
		}
	}
	defer o.stop()
	if _, err := tea.NewProgram(o, tea.WithColorProfile(colorprofile.TrueColor)).Run(); err != nil {
		return err
	}
	if o.action == "" {
		return nil
	}
	e := o.rows[o.index]
	switch o.action {
	case "draft":
		return o.draft.paste(db, client, e.session)
	case "open":
		if e.session != "" {
			if e.note.ID != "" {
				if err := updateTitle(e); err != nil {
					return err
				}
			}
			s, err := attention.Peek(db)
			if err != nil {
				return err
			}
			return s.Jump(db, client, e.session)
		}
		return newDesk(e, "", o.agent, client, false)
	case "branch":
		return newDesk(e, o.input, o.agent, client, false)
	default:
		return deskAction(e, o.action, client)
	}
}

func (o *overview) load() error {
	snap, err := attention.Peek(o.db)
	if err != nil {
		return err
	}
	items, err := inventory(snap, o.origin)
	if err != nil {
		return err
	}
	slices.SortStableFunc(items, overviewOrder)
	var all []entry
	for _, i := range items {
		notes, err := task.Summaries(o.db, i.path)
		if err != nil {
			return err
		}
		if len(notes) == 0 {
			notes = []task.Summary{{}}
		}
		for _, n := range notes {
			all = append(all, entry{i, n})
		}
	}
	o.summary = snap.Summary()
	o.panes = snap.Panes
	o.all = all
	o.filter()
	return nil
}

func (o *overview) filter() {
	query := o.query
	if o.mode == "search" {
		query = o.input
	}
	o.rows = nil
	o.index = 0
	seen := map[int]bool{}
	for _, e := range o.all {
		if o.pinsOnly {
			if e.pin == 0 || seen[e.pin] {
				continue
			}
			seen[e.pin] = true
		}
		if matches(query, strings.Join([]string{e.group(), e.name, e.branch, e.note.ID, e.note.Title, e.badge()}, " ")) {
			o.rows = append(o.rows, e)
		}
	}
	if o.pinsOnly {
		slices.SortFunc(o.rows, func(a, b entry) int { return cmp.Compare(a.pin, b.pin) })
	}
}

func (o *overview) togglePins() tea.Cmd {
	if o.pinsOnly {
		o.pinsOnly = false
		o.query = o.priorQuery
		o.filter()
		o.index = min(o.priorIndex, max(0, len(o.rows)-1))
	} else {
		o.priorQuery, o.priorIndex = o.query, o.index
		o.pinsOnly = true
		o.query = ""
		o.filter()
	}
	return o.inspect(true)
}

func (o *overview) selectedEntry() entry {
	if len(o.rows) > 0 {
		return o.rows[o.index]
	}
	return entry{}
}

func (o *overview) refresh() {
	old := o.selectedEntry()
	if err := o.load(); err != nil {
		o.message = err.Error()
		return
	}
	o.restoreSelection(old)
}

func (o *overview) restoreSelection(old entry) {
	for j, e := range o.rows {
		if e.path == old.path && e.name == old.name && e.session == old.session && e.note.ID == old.note.ID {
			o.index = j
			break
		}
	}
}

type treeMsg struct {
	generation int
	detail     details
}

func (o *overview) stop() {
	if o.cancel != nil {
		o.cancel()
	}
}

func (o *overview) inspect(reload bool) tea.Cmd {
	o.stop()
	o.generation++
	o.loading = false
	o.scroll = 0
	if reload {
		o.reviewer, o.branchDiff = false, false
		o.setFocus(focusSidebar)
		o.detail = details{}
		o.file = 0
	}
	if len(o.rows) == 0 || o.rows[o.index].root == "" {
		return nil
	}
	path, generation, file, d := o.rows[o.index].path, o.generation, o.file, o.detail
	session := o.rows[o.index].session
	refresh := reload || len(d.changes) == 0 || (session != "" && o.focus != focusChanges)
	direct := o.direct != nil
	reviewer, branch := o.reviewer, o.branchDiff
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	o.cancel = cancel
	o.loading = true
	return func() tea.Msg {
		defer cancel()
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(45 * time.Millisecond):
		}
		if refresh {
			if branch {
				d = inspectBranch(ctx, path)
			} else {
				d = inspectTree(ctx, path)
			}
			if !direct {
				d.captureAgent(ctx, session, reviewer)
			}
		}
		if len(d.changes) > 0 {
			file = min(file, len(d.changes)-1)
			d.patch = d.diffLines(ctx, path, d.changes[file])
		}
		return treeMsg{generation, d}
	}
}

type tickMsg struct{}

func tick() tea.Cmd { return tea.Tick(2*time.Second, func(time.Time) tea.Msg { return tickMsg{} }) }

func (o *overview) updateRuns(s attention.Snapshot) {
	o.panes = s.Panes
	bySession := map[string][]attention.Run{}
	for _, r := range s.Runs {
		name := s.Panes[r.Pane].Name
		bySession[name] = append(bySession[name], r)
	}
	for _, entries := range [][]entry{o.all, o.rows} {
		for j, e := range entries {
			entries[j].runs = bySession[e.session]
		}
	}
	o.summary = s.Summary()
}

func (o *overview) Init() tea.Cmd {
	if o.processOnly {
		return tick()
	}
	return tea.Batch(o.inspect(true), tick())
}

func (o *overview) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	// Input is echoed by the agent. Until the next frame, typing changes
	// neither the visible terminal nor the surrounding diff and sidebar.
	if a := o.direct; a != nil {
		switch m := msg.(type) {
		case tea.KeyPressMsg, tea.PasteMsg, flushAgent:
		case agentFrame:
			if m.screen != o.detail.screen {
				a.view = tea.View{}
			}
		default:
			a.view = tea.View{}
		}
	}
	switch k := msg.(type) {
	case flushAgent:
		if o.direct == k.owner {
			o.direct.flush()
		}
		return o, nil
	case agentFrame:
		if o.direct != k.owner || k.owner.blocked != nil {
			return o, nil
		}
		if k.err != nil {
			o.direct.blocked = k.err
			return o, nil
		}
		o.detail.screen = k.screen
		return o, o.direct.poll()
	case createPRMsg:
		diagnostic.Record("pull_request.create", time.Time{}, k.err)
		if k.err != nil {
			o.message = clean(k.err.Error())
		} else {
			o.message = "GitHub CLI finished · Ctrl+O pull requests"
		}
		return o, o.inspect(false)
	case pullMsg:
		return o, o.pulled(k)
	case tickMsg:
		if o.processes != nil {
			o.processes.refresh()
			return o, tick()
		}
		db := o.db
		return o, func() tea.Msg {
			s, err := attention.Peek(db)
			if err != nil {
				return err
			}
			return s
		}
	case attention.Snapshot:
		o.updateRuns(k)
		if o.detail.agentPane != "" && o.focus != focusChanges && o.closing == "" && !o.loading && !o.help && o.handoff == nil && o.pulls == nil && o.draft == nil && o.processes == nil {
			return o, tea.Batch(o.inspect(false), tick())
		}
		return o, tick()
	case error:
		o.message = k.Error()
		return o, tick()
	case tea.WindowSizeMsg:
		if o.width != k.Width || o.height != k.Height {
			o.helpScroll = 0
		}
		o.width, o.height = k.Width, k.Height
	case treeMsg:
		if k.generation == o.generation {
			if o.direct != nil {
				k.detail.screen, k.detail.agentPane, k.detail.reviewing = o.detail.screen, o.detail.agentPane, o.detail.reviewing
			}
			o.detail = k.detail
			o.file = min(o.file, max(0, len(k.detail.changes)-1))
			if o.focus == focusChanges && len(k.detail.changes) == 0 {
				o.moveLeft()
			} else if o.focus == focusOutput && o.detail.agentPane == "" {
				o.setFocus(focusSidebar)
			}
			o.loading = false
		}
	case tea.KeyPressMsg:
		return o, o.key(k)
	case tea.PasteMsg:
		if o.direct != nil {
			if o.width >= 38 && o.height >= 8 {
				o.direct.paste(k.Content)
			}
			return o, nil
		}
		if o.handoff != nil || o.processes != nil || o.pulls != nil || o.help || o.draft != nil {
			return o, nil
		}
		if o.mode != "" {
			o.input += clean(k.Content)
			if o.mode == "search" {
				o.filter()
				return o, o.inspect(true)
			}
		}
	}
	return o, nil
}

func (o *overview) key(k tea.KeyPressMsg) tea.Cmd {
	key := k.String()
	if o.direct != nil {
		if key == "esc" {
			o.direct.flush()
			o.direct = nil
			return o.inspect(false)
		}
		if o.width >= 38 && o.height >= 8 {
			return o.direct.key(k)
		}
		return nil
	}
	if key == "ctrl+c" {
		return tea.Quit
	}
	if o.width < 38 || o.height < 8 {
		if key == "esc" {
			return tea.Quit
		}
		return nil
	}
	if o.closing != "" {
		id := o.closing
		switch key {
		case "n", "q", "esc":
			o.closing = ""
		case "y":
			o.closing = ""
			start := time.Now()
			err := tmux.Run("kill-session", "-t", id)
			diagnostic.Record("session.close", start, err, "session", id)
			if err != nil {
				o.message = err.Error()
				return nil
			}
			o.refresh()
			return o.inspect(true)
		}
		return nil
	}
	if o.mode != "" {
		o.message = ""
		if o.mode == "search" {
			return o.searchKey(k)
		}
		return o.edit(k)
	}
	switch key {
	case "h":
		key = "left"
	case "j":
		key = "down"
	case "k":
		key = "up"
	case "l":
		key = "right"
	}
	if o.handoff != nil {
		return o.handoffKey(key)
	}
	if o.processes != nil {
		if !o.processes.key(key) {
			return nil
		}
		if o.processOnly {
			return tea.Quit
		}
		o.processes = nil
		o.refresh()
		return o.inspect(true)
	}
	if o.draft != nil {
		return o.draftKey(key)
	}
	if o.pulls != nil {
		if key == "esc" || key == "q" {
			o.pulls = nil
			return nil
		}
		return o.pulls.key(key)
	}
	if o.help {
		o.helpKey(key)
		return nil
	}
	o.message = ""
	switch key {
	case "/":
		o.mode, o.input, o.searchSelection = "search", o.query, o.selectedEntry()
		return nil
	case "c":
		e := o.selectedEntry()
		if e.root == "" {
			o.message = "Select a Git checkout first"
			return nil
		}
		return createPR(e)
	case "b":
		if o.selectedEntry().root == "" {
			return nil
		}
		o.branchDiff = !o.branchDiff
		o.file = 0
		o.detail.changes = nil
		o.detail.patch = nil
		o.detail.base, o.detail.issue = "", ""
		return o.inspect(false)
	case "[", "]":
		if o.focus != focusChanges || len(o.detail.patch) == 0 {
			return nil
		}
		step := 1
		if key == "[" {
			step = -1
		}
		for j := o.scroll + step; j >= 0 && j < len(o.detail.patch); j += step {
			if strings.HasPrefix(o.detail.patch[j], "@@") {
				o.scroll = min(j, max(0, len(o.detail.patch)-o.patchHeight()))
				break
			}
		}
		return nil
	case "i", "r":
		return o.focusAgent(key == "r")
	case "X":
		e := o.selectedEntry()
		if e.session == "" || groupOf(e.item) == launcher {
			o.message = "Select an active workspace to close"
			return nil
		}
		id, err := tmux.Output("display-message", "-p", "-t", "="+e.session+":", "#{session_id}")
		if err != nil || !strings.HasPrefix(id, "$") {
			o.message = "Session unavailable · Ctrl+G refresh"
			return nil
		}
		o.closing = id
		return nil
	case "H":
		h, err := readHandoff(o.db, o.selectedEntry().session)
		if err != nil {
			o.message = err.Error()
		} else {
			o.handoff = h
		}
		return nil
	case "P":
		e := o.selectedEntry()
		if e.session == "" {
			o.message = "Select an active session first"
			return nil
		}
		p, err := openProcesses("=" + e.session + ":")
		if err != nil {
			o.message = err.Error()
		} else {
			o.processes = p
		}
		return nil
	case "ctrl+b":
		return o.togglePins()
	case "esc", "q":
		if o.focus != focusSidebar {
			o.setFocus(focusSidebar)
			return nil
		}
		if o.query != "" {
			return o.clearSearch()
		}
		if o.pinsOnly {
			return o.togglePins()
		}
		return tea.Quit
	case "?", "f1":
		o.help = true
		o.helpScroll = 0
		return nil
	case "ctrl+y":
		if len(o.rows) > 0 {
			d, err := loadDraft(o.rows[o.index])
			if err != nil {
				o.message = err.Error()
			} else {
				o.draft = d
			}
		}
		return nil
	case "ctrl+o":
		if len(o.rows) == 0 || o.rows[o.index].root == "" {
			o.message = "Select a Git checkout first"
			return nil
		}
		o.pulls = &pullList{work: o.rows[o.index]}
		return o.pulls.list()
	case "ctrl+p":
		if os.Getenv("JMUX_WORKTREE") != "" {
			o.message = "The configured adapter chooses the workspace layout and provider"
			return nil
		}
		o.agent = otherAgent(o.agent)
		return nil
	case "ctrl+g":
		o.refresh()
	case "left", "ctrl+h", "shift+tab", "backspace":
		o.moveLeft()
		return nil
	case "right", "ctrl+l":
		if o.focus == focusSidebar && (o.detail.agentPane != "" || o.loading && o.selectedEntry().session != "") {
			o.setFocus(focusOutput)
		} else if len(o.detail.changes) > 0 {
			o.setFocus(focusChanges)
		}
		return nil
	case "tab":
		if o.focus == focusChanges {
			o.setFocus(focusSidebar)
		} else if len(o.detail.changes) > 0 {
			o.setFocus(focusChanges)
		}
		return nil
	case "up", "down", "ctrl+j", "ctrl+k":
		delta := 1
		if key == "up" || key == "ctrl+k" {
			delta = -1
		}
		if o.focus == focusOutput {
			o.scrollOutput(key, delta)
			return nil
		}
		if o.focus == focusChanges {
			next := max(0, min(o.file+delta, len(o.detail.changes)-1))
			if next == o.file {
				return nil
			}
			o.file = next
			o.detail.patch = nil
			return o.inspect(false)
		}
		next := max(0, min(o.index+delta, len(o.rows)-1))
		if next == o.index {
			return nil
		}
		o.index = next
	case "pgdown", "pgup", "ctrl+d", "ctrl+u":
		if o.focus == focusOutput {
			o.scrollOutput(key, 0)
			return nil
		}
		if len(o.detail.patch) > 0 {
			if o.selectedEntry().session != "" {
				o.setFocus(focusChanges)
			}
			height := o.patchHeight()
			last := max(0, len(o.detail.patch)-height)
			o.scroll = max(0, min(last, min(last, o.scroll)+pageDelta(key, height)))
		}
		return nil
	case "ctrl+w":
		return o.clearSearch()
	case "enter", "ctrl+n", "ctrl+t", "ctrl+r", "ctrl+e", "ctrl+x", "ctrl+v":
		if len(o.rows) == 0 {
			return nil
		}
		e := o.rows[o.index]
		if key == "enter" && o.focus == focusOutput && o.detail.agentPane != "" {
			return o.focusAgent(o.detail.reviewing)
		}
		if key == "ctrl+n" || key == "ctrl+t" {
			if e.root == "" {
				o.message = "Select a Git checkout first"
				return nil
			}
			o.mode = map[string]string{"ctrl+n": "branch", "ctrl+t": "task"}[key]
			return nil
		}
		o.action = map[string]string{"enter": "open", "ctrl+r": "reviewer", "ctrl+e": "editor", "ctrl+x": "lazygit", "ctrl+v": "diff"}[key]
		if o.action != "open" && e.session == "" {
			o.message = "Open a workspace first"
			o.action = ""
			return nil
		}
		return tea.Quit
	default:
		return nil
	}
	return o.inspect(true)
}

func (o *overview) setFocus(focus overviewFocus) {
	o.focus = focus
	o.outputScroll = 0
	o.outputSnapshot = ""
}

func (o *overview) moveLeft() {
	if o.focus == focusChanges && o.detail.agentPane != "" {
		o.setFocus(focusOutput)
		return
	}
	o.setFocus(focusSidebar)
}

func (o *overview) clearSearch() tea.Cmd {
	if o.query == "" {
		return nil
	}
	old := o.selectedEntry()
	o.query = ""
	o.filter()
	o.restoreSelection(old)
	return o.inspect(true)
}

func (o *overview) searchKey(k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "esc":
		o.mode, o.input = "", ""
		o.filter()
		o.restoreSelection(o.searchSelection)
		return o.inspect(true)
	case "enter":
		o.mode, o.query, o.input = "", o.input, ""
		return nil
	case "backspace", "ctrl+h":
		o.input = back(o.input)
	case "ctrl+w", "ctrl+u":
		o.input = ""
	default:
		if k.Text == "" {
			return nil
		}
		o.input += k.Text
	}
	o.filter()
	return o.inspect(true)
}

func (o *overview) edit(k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "esc":
		o.mode, o.input = "", ""
	case "backspace", "ctrl+h":
		o.input = back(o.input)
	case "enter":
		text := strings.TrimSpace(o.input)
		if text == "" {
			return nil
		}
		if o.mode == "branch" {
			o.action = "branch"
			o.input = text
			return tea.Quit
		}
		id, title, _ := strings.Cut(text, " ")
		path := o.rows[o.index].path
		if title == "" {
			o.message = "Enter an ID followed by a title or Notion link"
			return nil
		}
		if err := task.Create(o.db, path, id, title); err != nil {
			o.message = err.Error()
			return nil
		}
		o.pinsOnly = false
		o.query, o.input, o.mode = id, "", ""
		o.refresh()
		for j, e := range o.rows {
			if e.path == path && e.note.ID == id {
				o.index = j
				break
			}
		}
		return o.inspect(true)
	default:
		o.input += k.Text
	}
	return nil
}

func pageDelta(key string, height int) int {
	step := max(1, height-1)
	if key == "ctrl+u" || key == "ctrl+d" {
		step = max(1, height/2)
	}
	if key == "pgup" || key == "ctrl+u" {
		return -step
	}
	return step
}
