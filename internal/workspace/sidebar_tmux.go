package workspace

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jasoncarey/jmux/internal/command"
	"github.com/jasoncarey/jmux/internal/tmux"
)

const sideWidth = 36

func ShowSidebar(args []string) error {
	launch := len(args) > 0 && args[0] == "--new"
	if launch {
		args = args[1:]
	}
	target := os.Getenv("TMUX_PANE")
	if len(args) == 1 {
		target = args[0]
	} else if len(args) != 0 {
		return errors.New("usage: jmux sidebar [--new]")
	}
	if target == "" {
		return errors.New("run sidebar inside tmux")
	}
	data, err := tmux.Output("list-panes", "-a", "-F", "#{pane_id} #{window_id} #{@jmux_sidebar} #{pane_dead}")
	if err != nil {
		return err
	}
	var pane, window string
	for line := range strings.SplitSeq(data, "\n") {
		f := strings.Split(line, " ")
		if len(f) == 4 && f[2] == "1" && f[3] == "0" {
			pane, window = f[0], f[1]
			break
		}
	}
	if pane != "" {
		if pane != target {
			if err := bringSidebar(pane, window, target, strconv.Itoa(sideWidth)); err != nil {
				return err
			}
		}
		if launch {
			return tmux.Run("send-keys", "-t", pane, "C-n")
		}
		if pane != target {
			return tmux.Run("select-pane", "-t", pane)
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	split := []string{"split-window", "-bfh", "-l", strconv.Itoa(sideWidth), "-t", target, "-c", "#{pane_current_path}"}
	for _, key := range []string{"JMUX_PROVIDER", "JMUX_PINS", "JMUX_STATE_DIR", "JMUX_WORKTREE", "JMUX_LEGACY_HOOKS"} {
		if v, ok := os.LookupEnv(key); ok {
			split = append(split, "-e", key+"="+v)
		}
	}
	split = append(split, exe, "__sidebar")
	if launch {
		split = append(split, "--new")
	}
	return tmux.Run(split...)
}

func bringSidebar(pane, window, target, width string) error {
	dest, err := tmux.Output("display-message", "-p", "-t", target, "#{window_id}")
	if err != nil || dest == window {
		return err
	}
	return tmux.Run("move-pane", "-dbfh", "-s", pane, "-t", target, "-l", width)
}

func isController(side string) bool { return strings.HasPrefix(side, "client:") }

var errClientGone = errors.New("workspace client disconnected")

func focusWorkspace() error {
	if id := os.Getenv("JMUX_WORK_WINDOW"); id != "" {
		_, err := command.Output("aerospace", "focus", "--window-id", id)
		return err
	}
	return nil
}

func sidebarTarget(side string) (client, pane string, err error) {
	if isController(side) {
		clients, err := tmux.Output("list-clients", "-F", "client:#{client_pid}\t#{client_name}\t#{pane_id}")
		if err != nil {
			return "", "", err
		}
		for line := range strings.SplitSeq(clients, "\n") {
			fields := strings.Split(line, "\t")
			if len(fields) == 3 && fields[0] == side && fields[2] != "" {
				return fields[1], fields[2], nil
			}
		}
		return "", "", errClientGone
	}
	client, err = sidebarClient(side)
	return client, side, err
}

func sidebarClient(pane string) (string, error) {
	window, err := tmux.Output("display-message", "-pt", pane, "#{window_id}")
	if err != nil {
		return "", err
	}
	clients, err := tmux.Output("list-clients", "-F", "#{window_id}\t#{client_name}")
	if err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(clients, "\n") {
		if client, ok := strings.CutPrefix(line, window+"\t"); ok {
			return client, nil
		}
	}
	return "", errors.New("no client viewing the sidebar")
}

func visitPane(client, side, target string) error {
	if isController(side) {
		if err := tmux.Run("switch-client", "-c", client, "-t", target, ";", "select-pane", "-t", target); err != nil {
			return err
		}
		return focusWorkspace()
	}
	info, err := tmux.Output("display-message", "-p", "-t", side, "#{window_id} #{pane_width}")
	if err != nil {
		return err
	}
	window, width, _ := strings.Cut(info, " ")
	moveErr := bringSidebar(side, window, target, cmp.Or(width, strconv.Itoa(sideWidth)))
	return errors.Join(moveErr, tmux.Run("switch-client", "-c", client, "-t", target, ";", "select-pane", "-t", target))
}

func sidebarCommand(name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	_, err := command.OutputContext(ctx, name, args...)
	return err
}

func (n sideNode) closeChecked(client string, remove bool) error {
	if err := n.checkSession(remove); err != nil {
		return err
	}
	return n.close(client, n.sessionID, remove, sidebarCommand)
}

func (n sideNode) checkSession(remove bool) error {
	sessions, err := tmux.Output("list-sessions", "-F", "#{session_id}\t#{session_name}\t#{session_attached}\t#{session_path}")
	if err != nil {
		return err
	}
	found := n.session == ""
	for line := range strings.SplitSeq(sessions, "\n") {
		f := strings.SplitN(line, "\t", 4)
		if len(f) != 4 {
			return errors.New("cannot check sessions")
		}
		if f[0] == n.sessionID && f[1] == n.session && canonical(f[3]) == n.path {
			if f[2] != "0" {
				return errors.New("switch away from that session first")
			}
			found = true
		} else if remove && canonical(f[3]) == n.path {
			return fmt.Errorf("close %s first", f[1])
		}
	}
	if !found {
		return errors.New("session changed, refresh first")
	}
	return nil
}
