package workspace

import (
	"encoding/json"
	"errors"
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
	Name, Layout string
	Apps         []string
}

var layouts = []string{"tiled", "even-horizontal", "even-vertical", "main-vertical", "windows"}
var apps = []string{"shell", "nvim", "claude", "codex"}

func (p preset) validate() error {
	if p.Name == "" || clean(p.Name) != p.Name || len(p.Name) > 48 || !slices.Contains(layouts, p.Layout) || len(p.Apps) < 1 || len(p.Apps) > 6 {
		return errors.New("use a short name and 1 to 6 panes")
	}
	for _, app := range p.Apps {
		if !slices.Contains(apps, app) {
			return errors.New("unknown pane type")
		}
	}
	return nil
}

const builtins = 5

func standardPresets(agent string) []preset {
	return []preset{
		{"Classic", "windows", []string{"nvim", agent, "shell"}},
		{"Shell", "tiled", []string{"shell"}},
		{"Code", "even-vertical", []string{"nvim", "shell"}},
		{"Agent", "main-vertical", []string{agent, "shell"}},
		{"Pair", "even-horizontal", []string{agent, otherAgent(agent)}},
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
	var custom []preset
	if err = json.Unmarshal(data, &custom); err != nil {
		return nil, err
	}
	for _, p := range custom {
		if err = p.validate(); err != nil {
			return nil, err
		}
	}
	return append(presets, custom...), nil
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

func (n sideNode) validateFixBranch(branch string) error {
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
	node                       sideNode
	preset                     preset
	branch, instruction        string
	review, bugFix, autoReview bool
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
	for _, app := range l.preset.Apps {
		if app != "shell" {
			if _, err := exec.LookPath(app); err != nil {
				return err
			}
		}
	}
	if l.autoReview {
		if _, err := exec.LookPath(otherAgent(l.preset.Apps[0])); err != nil {
			return err
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	path := l.node.path
	size, err := tmux.Output("display-message", "-p", "-t", side, "#{window_width} #{window_height}")
	if err != nil {
		return err
	}
	width, height, _ := strings.Cut(size, " ")
	args := []string{"new-window", "-d", "-t", l.node.sessionID + ":"}
	if !existing {
		var name string
		path, name, err = prepareWith(path, l.branch, sidebarCommand)
		if err != nil {
			return err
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
		if l.bugFix {
			prompt += "Reproduce the bug and add a regression test that fails before the fix. Make the smallest appropriate fix. " +
				"Use jmux inspect to find checks. Run the regression test and relevant project checks after the fix. " +
				"Resolve failures within scope. If blocked, report the blocker and what remains unverified. "
		}
		prompt += "Run checks from the worktree root through jmux check -- CMD. " +
			"Save a concise handoff with the cause, changes, commands and outcomes via jmux task handoff " + id + " --stdin. "
		if l.autoReview {
			prompt += "Verify the final changes with jmux check, including the regression test directly or in a broader suite. " +
				"Once all checks on the final changes pass, append --review to that handoff command to launch independent review. Omit --review if blocked. "
		}
		prompt += "Draft a PR title and description for my review. Stop before committing, pushing or publishing."
	}
	if l.review {
		prompt = task.ReviewPrompt
		if l.node.job.Worker != "" {
			assignment = "review:" + l.node.note.ID
		}
	}
	first, err := l.preset.openPanes(args, exe, path, prompt, assignment)
	if err != nil || prompt != "" {
		return err
	}
	return visitPane(client, side, first)
}

func (p preset) openPanes(args []string, exe, path, prompt, assignment string) (string, error) {
	var first, last, session string
	for i, app := range p.Apps {
		if p.Layout == "windows" {
			if i > 0 {
				args = []string{"new-window", "-d", "-t", session + ":"}
			}
			args = append(args, "-n", app)
		} else if i > 0 {
			args = []string{"split-window", "-dh", "-t", last}
		}
		args = append(args, "-P", "-F", "#{session_id} #{pane_id}", "-c", path)
		if v := os.Getenv("JMUX_STATE_DIR"); v != "" {
			args = append(args, "-e", "JMUX_STATE_DIR="+v)
		}
		switch app {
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
		if i == 0 {
			first = last
		} else if p.Layout != "windows" {
			if err := tmux.Run("select-layout", "-t", first, p.Layout); err != nil {
				return "", err
			}
		}
	}
	return first, nil
}
