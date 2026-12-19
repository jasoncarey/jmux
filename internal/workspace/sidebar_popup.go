package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/jasoncarey/jmux/internal/command"
	"github.com/jasoncarey/jmux/internal/provider"
	"github.com/jasoncarey/jmux/internal/store"
	"github.com/jasoncarey/jmux/internal/tmux"
)

type popupResult struct {
	sideDone
	presets []preset
	choice  int
}

func (m *sideModel) inDialog() bool {
	return m.popup || m.modal && m.mode != "" && m.mode != "search"
}

func (m *sideModel) beginDialog(mode string) {
	m.mode, m.input, m.query, m.caret, m.scroll = mode, "", "", 0, 0
	m.autoReview = false
	m.menu = sessionMenu{}
	switch mode {
	case "setup":
		m.edit = m.presets[m.choice]
		m.edit.Windows = slices.Clone(m.edit.Windows)
		for i, w := range m.edit.Windows {
			m.edit.Windows[i].Apps = slices.Clone(w.Apps)
		}
	case "pins":
		m.menuPage(mode, "")
	}
}

func (m *sideModel) dialog(mode string) tea.Cmd {
	if m.modal {
		m.beginDialog(mode)
		return nil
	}
	m.busy = true
	side, key, agent, choice := m.pane, m.current().key, m.agent, m.choice
	return func() tea.Msg {
		var result popupResult
		result.err = result.open(side, mode, key, agent, choice, m.db.Root)
		return result
	}
}

func (r *popupResult) open(side, mode, key, agent string, choice int, root string) error {
	client, target, err := sidebarTarget(side)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	size, err := tmux.Output("display-message", "-p", "-c", client, "#{client_width} #{client_height}")
	if err != nil {
		return err
	}
	var w, h int
	if _, err = fmt.Sscan(size, &w, &h); err != nil {
		return err
	}
	height := 26
	switch mode {
	case "close", "remove", "rename", "review":
		height = 17
	case "task branch":
		height = 20
	}
	w, h = min(72, w-4), min(height, h-3)
	if w < 20 || h < 12 {
		return errors.New("enlarge terminal to open popup")
	}
	if isController(side) {
		if err := focusWorkspace(); err != nil {
			return err
		}
	}
	args := []string{"display-popup", "-c", client, "-t", target, "-EE", "-b", "rounded",
		"-S", "fg=#7aa2f7,bg=#16161e", "-s", "fg=#c0caf5,bg=#16161e",
		"-w", strconv.Itoa(w), "-h", strconv.Itoa(h), "-d", "#{pane_current_path}",
		"-e", "JMUX_STATE_DIR=" + root, "-e", "JMUX_PROVIDER=" + agent}
	for _, name := range []string{"JMUX_PINS", "JMUX_WORKTREE", "JMUX_LEGACY_HOOKS"} {
		if v, ok := os.LookupEnv(name); ok {
			args = append(args, "-e", name+"="+v)
		}
	}
	args = append(args, exe, "__sidebar_popup", side, mode, key, strconv.Itoa(choice), target)
	// display-popup waits for the user. The ordinary tmux command timeout is four seconds.
	if _, err = command.OutputContext(context.Background(), "tmux", args...); err != nil {
		return err
	}
	result, err := tmux.Output("show-options", "-pqv", "-t", target, "@jmux_popup_result", ";",
		"set-option", "-pu", "-t", target, "@jmux_popup_result")
	if err != nil || result == "" {
		return err
	}
	if _, err = fmt.Sscan(result, &r.action, &r.choice); err != nil {
		return err
	}
	presets, err := readPresets(root, agent)
	if err != nil {
		return err
	}
	if r.choice >= 0 && r.choice < len(presets) {
		r.presets = presets
	}
	return nil
}

func SidebarPopup(db *store.DB, origin string, args []string) error {
	if len(args) != 5 {
		return errors.New("invalid sidebar popup")
	}
	side, mode, key := args[0], args[1], args[2]
	agent := os.Getenv("JMUX_PROVIDER")
	if !provider.Supported(agent) {
		return errors.New("unknown provider")
	}
	presets, err := readPresets(db.Root, agent)
	if err != nil {
		return err
	}
	choice, err := strconv.Atoi(args[3])
	if err != nil || choice < 0 || choice >= len(presets) {
		return errors.New("setup changed, reopen launcher")
	}
	m := &sideModel{popup: true, db: db, origin: origin, pane: side, agent: agent,
		presets: presets, choice: choice, fold: map[string]bool{}}
	switch mode {
	case "setup", "help":
	case "pins", "path", "task branch", "note", "review", "rename", "close", "remove":
		m.data = loadSide(db, origin, side, sideData{})
		if m.data.err != nil {
			return m.data.err
		}
		m.filter(key)
		if mode != "pins" && mode != "path" {
			if key == "" || m.current().key != key {
				return errors.New("selection no longer available")
			}
			m.target = m.current()
		}
	default:
		return errors.New("unknown sidebar dialog")
	}
	m.beginDialog(mode)
	if _, err = tea.NewProgram(m, tea.WithColorProfile(colorprofile.TrueColor)).Run(); err != nil {
		return err
	}
	if m.completed == "" {
		return nil
	}
	return tmux.Run("set-option", "-p", "-t", args[4], "@jmux_popup_result", fmt.Sprint(m.completed, " ", m.choice))
}
