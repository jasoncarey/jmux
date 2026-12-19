package workspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jasoncarey/jmux/internal/attention"
	"github.com/jasoncarey/jmux/internal/cleanup"
	"github.com/jasoncarey/jmux/internal/provider"
	"github.com/jasoncarey/jmux/internal/store"
	"github.com/jasoncarey/jmux/internal/tmux"
)

type savedSession struct {
	Name, Path string
	Current    bool
	Windows    []savedWindow
}

type savedWindow struct {
	Name, Index, Layout, Width, Height string
	Active                             bool
	Panes                              []savedPane
}

type savedPane struct {
	Path, App, Conversation string
	Active                  bool
}

func SaveController(root string, snapshot attention.Snapshot) error {
	const format = "#{session_name}\t#{session_path}\t#{session_attached}\t#{window_index}\t#{window_name}\t" +
		"#{window_layout}\t#{window_width}\t#{window_height}\t#{window_active}\t#{pane_id}\t#{pane_active}\t" +
		"#{?#{==:#{pane_start_command},\"exec nvim\"},nvim,#{pane_current_command}}\t#{pane_current_path}\t#{session_last_attached}"
	data, err := tmux.Output("list-panes", "-a", "-F", format)
	if err != nil {
		return err
	}
	agents := make(map[string]attention.Run)
	for _, r := range snapshot.Runs {
		if r.Command == "" && provider.Supported(r.Provider) {
			agents[r.Pane] = r
		}
	}
	var sessions []savedSession
	var session *savedSession
	var window *savedWindow
	var latest int64
	var recent int
	attached := false
	for row := range strings.SplitSeq(data, "\n") {
		f := strings.Split(row, "\t")
		if len(f) != 14 {
			return errors.New("incomplete tmux layout")
		}
		if session == nil || session.Name != f[0] {
			sessions = append(sessions, savedSession{Name: f[0], Path: f[1], Current: f[2] != "0"})
			session = &sessions[len(sessions)-1]
			attached = attached || session.Current
			if stamp, _ := strconv.ParseInt(f[13], 10, 64); stamp > latest {
				recent, latest = len(sessions)-1, stamp
			}
			window = nil
		}
		if window == nil || window.Index != f[3] {
			session.Windows = append(session.Windows, savedWindow{Index: f[3], Name: f[4], Layout: f[5], Width: f[6], Height: f[7], Active: f[8] == "1"})
			window = &session.Windows[len(session.Windows)-1]
		}
		pane := savedPane{Path: f[12], Active: f[10] == "1"}
		if agent, ok := agents[f[9]]; ok {
			pane.App, pane.Conversation = agent.Provider, agent.Conversation
		} else if f[11] == "nvim" {
			pane.App = "nvim"
		}
		window.Panes = append(window.Panes, pane)
	}
	if !attached && len(sessions) > 0 {
		sessions[recent].Current = true
	}
	body, err := json.Marshal(sessions)
	if err != nil {
		return err
	}
	path := filepath.Join(root, "layout.json")
	if old, _ := os.ReadFile(path); bytes.Equal(old, body) {
		return nil
	}
	temp := path + "." + store.NewID()
	defer cleanup.RemoveAll(temp)
	if err := os.WriteFile(temp, body, 0600); err != nil {
		return err
	}
	return os.Rename(temp, path)
}

// Only reopen known programs. Never replay the pane's original command or prompt.
func (p savedPane) command() []string {
	if p.App == "nvim" {
		if _, err := exec.LookPath("nvim"); err == nil {
			return []string{"exec nvim"}
		}
	}
	if !provider.Supported(p.App) || p.Conversation == "" {
		return nil
	}
	return []string{"/bin/sh", "-c", `"$JMUX_SIDEBAR_BIN" run --resume-id "$1" "$2"; exec "$SHELL"`, "jmux", p.Conversation, p.App}
}

func RestoreController(args []string) (string, error) {
	kind := "controller"
	if len(args) == 1 && args[0] == "modal" {
		kind = "modal"
	}
	root := os.Getenv("JMUX_STATE_DIR")
	if root == "" || os.Getenv("TMUX") != "" {
		return "", errors.New("restore requires a fresh controller server")
	}
	body, err := os.ReadFile(filepath.Join(root, "layout.json"))
	if err != nil {
		return "", err
	}
	var sessions []savedSession
	if err := json.Unmarshal(body, &sessions); err != nil {
		return "", err
	}
	flags := []string{"-S", filepath.Join(root, kind+".sock"), "-f", filepath.Join(os.Getenv("JMUX_INTEGRATIONS"), kind+".conf")}
	var target string
	for _, session := range sessions {
		if stat, err := os.Stat(session.Path); err != nil || !stat.IsDir() {
			fmt.Fprintln(os.Stderr, "jmux: skipping unavailable worktree", session.Path)
			continue
		}
		id, err := session.restore(flags)
		if err != nil {
			return "", fmt.Errorf("restore %s: %w", session.Name, err)
		}
		if target == "" || session.Current {
			target = id
		}
	}
	return target, nil
}

func (s savedSession) restore(flags []string) (string, error) {
	run := func(args ...string) (string, error) { return tmux.Output(append(flags, args...)...) }
	var id, active string
	for _, w := range s.Windows {
		var last, focus string
		for _, p := range w.Panes {
			path := p.Path
			if stat, err := os.Stat(path); err != nil || !stat.IsDir() {
				path = s.Path
			}
			var args []string
			switch {
			case id == "":
				args = []string{"new-session", "-d", "-s", s.Name, "-n", w.Name, "-x", w.Width, "-y", w.Height}
				path = s.Path
			case last == "":
				args = []string{"new-window", "-d", "-t", id + ":" + w.Index, "-n", w.Name}
			default:
				args = []string{"split-window", "-dh", "-t", last}
			}
			args = append(args, "-c", path, "-P", "-F", "#{session_id} #{pane_id}")
			result, err := run(append(args, p.command()...)...)
			if err != nil {
				return "", err
			}
			session, pane, ok := strings.Cut(result, " ")
			if !ok {
				return "", errors.New("missing restored pane")
			}
			if id == "" && w.Index != "1" {
				if _, err := run("move-window", "-s", pane, "-t", session+":"+w.Index); err != nil {
					return "", err
				}
			}
			id = session
			if last != "" && len(w.Panes) > 2 {
				if _, err := run("select-layout", "-t", pane, "tiled"); err != nil {
					return "", err
				}
			}
			last = pane
			if p.Active {
				focus = pane
			}
		}
		if len(w.Panes) > 1 {
			if _, err := run("select-layout", "-t", last, w.Layout); err != nil {
				return "", err
			}
		}
		if focus != "" {
			if _, err := run("select-pane", "-t", focus); err != nil {
				return "", err
			}
			if w.Active {
				active = focus
			}
		}
	}
	if active != "" {
		if _, err := run("select-window", "-t", active); err != nil {
			return "", err
		}
	}
	return id, nil
}
