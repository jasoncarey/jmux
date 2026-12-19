package workspace

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jasoncarey/jmux/internal/command"
	"github.com/jasoncarey/jmux/internal/store"
	"github.com/jasoncarey/jmux/internal/task"
	"github.com/jasoncarey/jmux/internal/tmux"
)

type preset struct {
	Name    string
	Windows []presetWindow
}

type presetWindow struct {
	Name, Layout string
	Apps         []string
}

var layouts = []string{"tiled", "even-horizontal", "even-vertical", "main-vertical", "pair-bottom", "wide-left"}
var apps = []string{"shell", "nvim", "claude", "codex"}

func (p preset) validate() error {
	if p.Name == "" || clean(p.Name) != p.Name || len(p.Name) > 48 || len(p.Windows) < 1 || len(p.Windows) > 6 {
		return errors.New("use a short name and 1 to 6 windows")
	}
	for _, w := range p.Windows {
		if clean(w.Name) != w.Name || !slices.Contains(layouts, w.Layout) || len(w.Apps) < 1 || len(w.Apps) > 6 {
			return errors.New("choose a valid layout and 1 to 6 panes per window")
		}
		if w.Layout == "pair-bottom" && len(w.Apps) != 3 {
			return errors.New("pair-bottom needs two panes above a third pane")
		}
		if w.Layout == "wide-left" && len(w.Apps) != 2 {
			return errors.New("wide-left needs two panes")
		}
		for _, app := range w.Apps {
			if !slices.Contains(apps, app) {
				return errors.New("unknown pane type")
			}
		}
	}
	return nil
}

func simplePreset(name, layout string, apps ...string) preset {
	p := preset{Name: name}
	if layout == "windows" {
		for _, app := range apps {
			p.Windows = append(p.Windows, presetWindow{app, "tiled", []string{app}})
		}
	} else {
		p.Windows = []presetWindow{{"", layout, apps}}
	}
	return p
}

const builtins = 6

func standardPresets(agent string) []preset {
	return []preset{
		{"Classic", []presetWindow{
			{"Editor", "tiled", []string{"nvim"}},
			{"Agents", "even-horizontal", []string{agent, otherAgent(agent)}},
			{"Shell", "tiled", []string{"shell"}},
		}},
		simplePreset("Shell", "tiled", "shell"),
		simplePreset("Code", "even-vertical", "nvim", "shell"),
		simplePreset("Agent", "main-vertical", agent, "shell"),
		simplePreset("Pair", "even-horizontal", agent, otherAgent(agent)),
		{"Studio", []presetWindow{
			{"Editor", "tiled", []string{"nvim"}},
			{"Agents", "pair-bottom", []string{"codex", "claude", "shell"}},
		}},
	}
}

func readPresets(root, agent string) ([]preset, error) {
	presets := standardPresets(agent)
	data, err := os.ReadFile(filepath.Join(root, "presets.json"))
	if errors.Is(err, os.ErrNotExist) {
		return presets, nil
	}
	if err != nil {
		return nil, err
	}
	var custom []struct {
		preset
		Layout string
		Apps   []string
	}
	if err = json.Unmarshal(data, &custom); err != nil {
		return nil, err
	}
	for _, saved := range custom {
		p := saved.preset
		if p.Windows == nil {
			p = simplePreset(p.Name, saved.Layout, saved.Apps...)
		}
		if err = p.validate(); err != nil {
			return nil, err
		}
		presets = append(presets, p)
	}
	return presets, nil
}

func savePreset(root string, presets []preset, p preset) ([]preset, int, error) {
	if err := p.validate(); err != nil {
		return presets, 0, err
	}
	next := slices.Clone(presets)
	idx := slices.IndexFunc(next, func(old preset) bool { return strings.EqualFold(old.Name, p.Name) })
	if idx < 0 {
		idx = len(next)
		next = append(next, p)
	} else if idx < builtins {
		return presets, 0, errors.New("choose a new name for a built-in setup")
	} else {
		next[idx] = p
	}
	data, err := json.MarshalIndent(next[builtins:], "", "  ")
	if err != nil {
		return presets, 0, err
	}
	path := filepath.Join(root, "presets.json")
	if err = os.WriteFile(path+".tmp", data, 0600); err != nil {
		return presets, 0, err
	}
	if err = os.Rename(path+".tmp", path); err != nil {
		return presets, 0, err
	}
	return next, idx, nil
}

func (n sideNode) validateTaskBranch(branch string) error {
	if branch == "" {
		return errors.New("enter a branch name")
	}
	if _, err := newTreePath(n.root, branch); err != nil {
		return err
	}
	existing, err := command.Output("git", "-C", n.path, "branch", "--list", branch)
	if err != nil {
		return err
	}
	if existing != "" {
		return errors.New("branch already exists, choose a new name")
	}
	return nil
}

type launch struct {
	node                sideNode
	preset              preset
	branch, instruction string
	review, autoReview  bool
}

func setupWorktree(root, path string) (string, error) {
	config := cmp.Or(os.Getenv("XDG_CONFIG_HOME"), filepath.Join(os.Getenv("HOME"), ".config"))
	helper := filepath.Join(config, "fish", "functions", "__wt_setup.fish")
	if _, err := os.Stat(helper); errors.Is(err, os.ErrNotExist) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	return command.Output("fish", "--no-config", "-c", `source "$argv[1]"; or exit 1; __wt_setup "$argv[2]" "$argv[3]"`, helper, root, path)
}

func (l launch) start(db *store.DB, client, side string) error {
	if err := l.preset.validate(); err != nil {
		return err
	}
	existing := l.node.session != "" && l.branch == ""
	if !existing && os.Getenv("JMUX_WORKTREE") != "" {
		if l.instruction != "" {
			return errors.New("task launch needs built-in worktrees")
		}
		return sidebarCommand(os.Getenv("JMUX_WORKTREE"), l.node.path, l.branch, client)
	}
	if !existing && l.branch == "" {
		if err := l.node.checkSession(true); err != nil {
			return err
		}
	}
	for _, w := range l.preset.Windows {
		for _, app := range w.Apps {
			if app != "shell" {
				if _, err := exec.LookPath(app); err != nil {
					return err
				}
			}
		}
	}
	if l.autoReview {
		if _, err := exec.LookPath(otherAgent(l.preset.Windows[0].Apps[0])); err != nil {
			return err
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	path := l.node.path
	size, err := tmux.Output("display-message", "-p", "-c", client, "#{client_width} #{client_height}")
	if err != nil {
		return err
	}
	width, height, _ := strings.Cut(size, " ")
	args := []string{"new-window", "-d", "-t", l.node.sessionID + ":"}
	var install string
	if !existing {
		var name string
		path, name, err = prepareWith(path, l.branch, sidebarCommand)
		if err != nil {
			return err
		}
		if isController(side) && l.branch != "" {
			install, err = setupWorktree(l.node.root, path)
			if err != nil {
				return fmt.Errorf("created %s but setup failed: %w", path, err)
			}
		}
		args = []string{"new-session", "-d", "-s", name, "-x", width, "-y", height}
	}
	prompt, assignment := "", ""
	if l.instruction != "" {
		id := "task-" + store.NewID()[:8]
		path = canonical(path)
		if err := task.Create(db, path, id, l.instruction); err != nil {
			return err
		}
		role := "work"
		if l.autoReview {
			role = "auto"
		}
		assignment = role + ":" + id
		prompt = "Task " + id + ". " + l.instruction + "\n"
		prompt += "Run checks from the worktree root through jmux check -- CMD. " +
			"Save a concise handoff with changes, commands and outcomes via jmux task handoff " + id + " --stdin. "
		if l.autoReview {
			prompt += "Once all checks on the final changes pass, append --review to that handoff command to launch independent review. Omit --review if blocked. "
		}
		prompt += "Draft a PR title and description for my review. Stop before committing, pushing or publishing."
	}
	if l.review {
		prompt = task.ReviewPrompt
		if l.node.job.Worker != "" {
			assignment = "review:" + l.node.note.ID
		}
	}
	first, err := l.preset.openPanes(args, exe, path, prompt, assignment, install)
	if err != nil || prompt != "" {
		return err
	}
	return visitPane(client, side, first)
}

func (p preset) openPanes(args []string, exe, path, prompt, assignment, install string) (string, error) {
	var first, session string
	if install != "" && !slices.ContainsFunc(p.Windows, func(w presetWindow) bool { return slices.Contains(w.Apps, "shell") }) {
		p.Windows = append(slices.Clone(p.Windows), presetWindow{"Setup", "tiled", []string{"shell"}})
	}
	for index, window := range p.Windows {
		if index > 0 {
			args = []string{"new-window", "-d", "-t", session + ":"}
		}
		if window.Name != "" {
			args = append(args, "-n", window.Name)
		}
		var last string
		for i, app := range window.Apps {
			if i > 0 {
				args = []string{"split-window", "-dh", "-t", last}
				if window.Layout == "wide-left" {
					args = append(args, "-l", "33%")
				}
				if window.Layout == "pair-bottom" && i == 2 {
					args = []string{"split-window", "-dfv", "-l", "32%", "-t", last}
				}
			}
			args = append(args, "-P", "-F", "#{session_id} #{pane_id}", "-c", path)
			if v := os.Getenv("JMUX_STATE_DIR"); v != "" {
				args = append(args, "-e", "JMUX_STATE_DIR="+v)
			}
			switch app {
			case "shell":
				if install != "" {
					args = append(args, "-e", "JMUX_INSTALL="+install, "fish", "-C",
						`set -l cmd "$JMUX_INSTALL"; set -e JMUX_INSTALL; "$JMUX_SIDEBAR_BIN" check --timeout 600 -- fish -c "$cmd"`)
					install = ""
				}
			case "nvim":
				args = append(args, "exec nvim")
			case "claude", "codex":
				args = append(args, exe, "run")
				if assignment != "" {
					args = append(args, "--assignment", assignment)
				}
				args = append(args, app)
				if prompt != "" {
					args = append(args, prompt)
				}
			}
			result, err := tmux.Output(args...)
			if err != nil {
				return "", err
			}
			var ok bool
			session, last, ok = strings.Cut(result, " ")
			if !ok || session == "" || last == "" {
				return "", errors.New("missing tmux session or pane")
			}
			if first == "" {
				first = last
			}
			if i > 0 && window.Layout != "pair-bottom" && window.Layout != "wide-left" {
				if err := tmux.Run("select-layout", "-t", last, window.Layout); err != nil {
					return "", err
				}
			}
		}
	}
	return first, nil
}
