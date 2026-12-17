package workspace

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jasoncarey/jmux/internal/command"
	"github.com/jasoncarey/jmux/internal/provider"
	"github.com/jasoncarey/jmux/internal/tmux"
)

func Open(path, branch, client string) error {
	if adapter := os.Getenv("JMUX_WORKTREE"); adapter != "" {
		return command.Interactive(adapter, path, branch, client)
	}
	agent := cmp.Or(os.Getenv("JMUX_PROVIDER"), "claude")
	if !provider.Supported(agent) {
		return errors.New("JMUX_PROVIDER must be claude or codex")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	path, name, err := prepare(path, branch)
	if err != nil {
		return err
	}
	if err = tmux.Run("new-session", "-d", "-s", name, "-c", path, "-n", "nvim"); err != nil {
		return err
	}
	target := "=" + name + ":"
	if err = tmux.Run("send-keys", "-t", target, "nvim", "Enter"); err != nil {
		return err
	}
	if err = tmux.Run("new-window", "-d", "-t", target, "-c", path, "-n", agent, exe, "run", agent); err != nil {
		return err
	}
	if err = tmux.Run("new-window", "-d", "-t", target, "-c", path, "-n", "shell"); err != nil {
		return err
	}
	return tmux.Run("switch-client", "-c", client, "-t", target)
}

func prepare(path, branch string) (string, string, error) {
	return prepareWith(path, branch, command.Interactive)
}

func prepareWith(path, branch string, run func(string, ...string) error) (string, string, error) {
	root, err := mainTree(path)
	if err != nil {
		return "", "", err
	}
	path = canonical(path)
	if branch != "" {
		path, err = newTreePath(root, branch)
		if err != nil {
			return "", "", err
		}
	}
	name, err := sessionName(root, path)
	if err != nil {
		return "", "", err
	}
	if branch != "" {
		if err = os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return "", "", err
		}
		if err = run("git", "-C", root, "fetch", "--quiet", "origin", "HEAD"); err != nil {
			return "", "", err
		}
		if err = run("git", "-C", root, "worktree", "add", "--no-track", "-b", branch, path, "FETCH_HEAD"); err != nil {
			return "", "", err
		}
	}
	return path, name, nil
}

func mainTree(path string) (string, error) {
	data, err := command.Output("git", "-C", path, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return "", err
	}
	first, _, _ := strings.Cut(data, "\x00")
	root, ok := strings.CutPrefix(first, "worktree ")
	if !ok || root == "" {
		return "", errors.New("missing main worktree")
	}
	return root, nil
}

func distinctName(name, path string) string {
	sum := sha256.Sum256([]byte(path))
	return fmt.Sprintf("%s-%x", name, sum[:4])
}

func newTreePath(root, branch string) (string, error) {
	if _, err := command.Output("git", "check-ref-format", "--branch", branch); err != nil {
		return "", err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	repo := filepath.Base(root)
	label := strings.ReplaceAll(branch, "/", "-")
	path := filepath.Join(home, "dev/wt", repo, label)
	if _, err := os.Lstat(path); err == nil {
		if owner, err := mainTree(path); err == nil && owner != root {
			path = filepath.Join(home, "dev/wt", distinctName(repo, root), label)
		}
	}
	if _, err := os.Lstat(path); err == nil {
		return "", fmt.Errorf("%s already exists, choose it in the picker", path)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	return path, nil
}

func baseSessionName(root, path string) string {
	return strings.NewReplacer(".", "_", ":", "_").Replace(treeName(root, path))
}

func sessionName(root, path string) (string, error) {
	name := baseSessionName(root, path)
	data, err := tmux.Output("list-sessions", "-F", "#{session_name}")
	if err != nil {
		return "", err
	}
	taken := strings.Split(data, "\n")
	if slices.Contains(taken, name) {
		name = distinctName(name, path)
	}
	if slices.Contains(taken, name) {
		return "", fmt.Errorf("session %q already exists", name)
	}
	return name, nil
}
