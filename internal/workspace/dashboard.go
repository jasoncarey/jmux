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
	"github.com/jasoncarey/jmux/internal/provider"
	"github.com/jasoncarey/jmux/internal/store"
	"github.com/jasoncarey/jmux/internal/tmux"
	"github.com/jasoncarey/jmux/internal/transcript"
)

type dashboardRow struct {
	key, title, path, app string
	run                   attention.Run
	conversation          transcript.Conversation
}

type dashboard struct {
	db                           *store.DB
	client                       string
	live                         attention.Snapshot
	history, searching, loading  bool
	conversations                []transcript.Conversation
	query, notice                string
	rows                         []dashboardRow
	width, height, index, offset int
	preview                      dashboardPreview
	generation                   int
}

type dashboardPreview struct {
	generation int
	screen     string
	messages   []transcript.Message
	err        error
	width      int
	lines      []dashboardLine
}

type historyMsg struct {
	list []transcript.Conversation
	err  error
}

func Dashboard(db *store.DB, client string) error {
	s, err := attention.Peek(db)
	if err != nil {
		return err
	}
	d := &dashboard{db: db, client: client, live: s}
	d.filter("")
	_, err = tea.NewProgram(d, tea.WithColorProfile(colorprofile.TrueColor)).Run()
	return err
}

func (d *dashboard) current() dashboardRow {
	if len(d.rows) == 0 {
		return dashboardRow{}
	}
	return d.rows[d.index]
}

func (d *dashboard) addRow(r dashboardRow) {
	if d.query != "" {
		text := strings.ToLower(strings.Join([]string{r.title, r.app, r.path, r.run.StateLabel(), r.conversation.ID}, " "))
		for word := range strings.FieldsSeq(strings.ToLower(d.query)) {
			if !strings.Contains(text, word) {
				return
			}
		}
	}
	d.rows = append(d.rows, r)
}

func (d *dashboard) filter(keep string) {
	d.rows = nil
	d.index = 0
	if d.history {
		for _, c := range d.conversations {
			d.addRow(dashboardRow{key: c.Provider + "/" + c.ID, title: c.Title, path: c.Directory, app: c.Provider, conversation: c})
		}
	} else {
		d.addAgents()
	}
	for i, r := range d.rows {
		if r.key == keep {
			d.index = i
			break
		}
	}
}

func (d *dashboard) addAgents() {
	// Keep alerts visible even for reviewers. Otherwise put the working agents first.
	for _, r := range d.live.Runs {
		if r.Command != "" || !provider.Supported(r.Provider) {
			continue
		}
		p := d.live.Panes[r.Pane]
		d.addRow(dashboardRow{key: r.ID, title: p.Name, path: p.Path, app: r.Provider, run: r})
	}
	slices.SortStableFunc(d.rows, func(a, b dashboardRow) int {
		if a.run.Pending() || b.run.Pending() {
			return a.run.Compare(b.run)
		}
		if a.run.Reviewer != b.run.Reviewer {
			if a.run.Reviewer {
				return 1
			}
			return -1
		}
		return cmp.Or(a.run.Compare(b.run), strings.Compare(a.key, b.key))
	})
}

func (d *dashboard) Init() tea.Cmd { return tea.Batch(watchActivity(d.db), d.inspect(true)) }

func (d *dashboard) inspect(reset bool) tea.Cmd {
	if reset {
		d.offset = 0
		d.preview = dashboardPreview{}
	}
	d.generation++
	row, gen := d.current(), d.generation
	if row.key == "" {
		return nil
	}
	return func() tea.Msg {
		p := dashboardPreview{generation: gen}
		if row.run.Pane != "" {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			p.screen, p.err = command.LimitedOutput(ctx, 256<<10, "tmux", "capture-pane", "-p", "-J", "-S", "-200", "-t", row.run.Pane)
			p.screen = strings.TrimSpace(p.screen)
		} else {
			p.messages, p.err = row.conversation.Messages()
		}
		return p
	}
}

func (d *dashboard) loadHistory() tea.Cmd {
	if d.loading {
		return nil
	}
	d.loading = true
	return func() tea.Msg {
		list, err := transcript.History()
		return historyMsg{list, err}
	}
}

func (d *dashboard) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch k := msg.(type) {
	case tea.WindowSizeMsg:
		d.width, d.height = k.Width, k.Height
	case activityMsg:
		next := watchActivity(d.db)
		if k.err != nil {
			d.notice = k.err.Error()
			return d, next
		}
		d.live = k.snapshot
		if !d.history {
			key := d.current().key
			d.filter(key)
			if d.current().key != key || d.offset == 0 {
				return d, tea.Batch(next, d.inspect(d.current().key != key))
			}
		}
		return d, next
	case historyMsg:
		d.loading = false
		d.conversations = k.list
		if d.history {
			if k.err != nil {
				d.notice = "Some history unavailable · " + k.err.Error()
			}
			d.filter(d.current().key)
			return d, d.inspect(true)
		}
	case dashboardPreview:
		if k.generation == d.generation {
			d.preview = k
		}
	case tea.KeyPressMsg:
		return d, d.key(k)
	case tea.PasteMsg:
		if d.searching {
			d.query += clean(k.Content)
			d.filter("")
			return d, d.inspect(true)
		}
	}
	return d, nil
}

func (d *dashboard) key(k tea.KeyPressMsg) tea.Cmd {
	key := k.String()
	if key == "ctrl+c" {
		return tea.Quit
	}
	d.notice = ""
	if d.searching {
		switch key {
		case "esc":
			d.query = ""
			d.searching = false
		case "enter":
			d.searching = false
			return nil
		case "backspace":
			d.query = back(d.query)
		case "ctrl+u":
			d.query = ""
		default:
			d.query += k.Text
		}
		d.filter("")
		return d.inspect(true)
	}
	switch key {
	case "esc", "q":
		return tea.Quit
	case "1", "2", "tab", "shift+tab":
		d.history = key == "2" || (key != "1" && !d.history)
		d.query = ""
		d.filter("")
		if d.history {
			return tea.Batch(d.inspect(true), d.loadHistory())
		}
	case "r":
		if d.history {
			return d.loadHistory()
		}
	case "/":
		d.searching = true
		return nil
	case "j", "down":
		d.index = min(d.index+1, max(0, len(d.rows)-1))
	case "k", "up":
		d.index = max(0, d.index-1)
	case "pgup", "pgdown", "ctrl+u", "ctrl+d", "home", "end":
		width, height := d.previewSize()
		limit := max(0, len(d.previewLines(width))-height)
		d.offset = min(limit, max(0, d.offset-pageDelta(key, height)))
		if key == "home" {
			d.offset = limit
		}
		if key == "end" {
			d.offset = 0
		}
		return nil
	case "enter":
		if row := d.current(); row.key != "" {
			if err := d.open(row); err != nil {
				d.notice = err.Error()
				return nil
			}
			return tea.Quit
		}
		return nil
	default:
		return nil
	}
	return d.inspect(true)
}

func (d *dashboard) open(row dashboardRow) error {
	s, err := attention.Peek(d.db)
	if err != nil {
		return err
	}
	for _, r := range s.Runs {
		if r.Command != "" || r.Provider != row.app {
			continue
		}
		if r.ID == row.run.ID || (row.conversation.ID != "" && r.Conversation == row.conversation.ID) {
			return tmux.Run("switch-client", "-c", d.client, "-t", r.Pane, ";", "select-pane", "-t", r.Pane)
		}
	}
	if row.run.ID != "" {
		return errors.New("agent closed · select another agent")
	}
	return d.resume(row.conversation, s)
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
	session := ""
	for _, p := range s.Panes {
		if canonical(p.Path) == path && (session == "" || p.Session < session) {
			session = p.Session
		}
	}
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
