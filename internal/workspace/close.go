package workspace

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jasoncarey/jmux/internal/command"
	"github.com/jasoncarey/jmux/internal/tmux"
)

func (i item) close(remove bool) error {
	if remove {
		if err := i.checkRemoval(); err != nil {
			return err
		}
	}
	if err := i.checkSession(remove); err != nil {
		return err
	}
	if remove {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		if _, err := command.OutputContext(ctx, "git", "-C", i.root, "worktree", "remove", i.path); err != nil {
			return err
		}
	}
	if i.session != "" {
		return tmux.Run("kill-session", "-t", i.sessionID)
	}
	return nil
}

func (i item) checkSession(remove bool) error {
	sessions, err := tmux.Output("list-sessions", "-F", "#{session_id}\t#{session_name}\t#{session_attached}\t#{session_path}")
	if err != nil {
		return err
	}
	found := i.session == ""
	for line := range strings.SplitSeq(sessions, "\n") {
		f := strings.SplitN(line, "\t", 4)
		if len(f) != 4 {
			return errors.New("cannot check sessions")
		}
		if f[0] == i.sessionID && f[1] == i.session && canonical(f[3]) == i.path {
			if f[2] != "0" {
				return errors.New("switch away from that session first")
			}
			found = true
		} else if remove && canonical(f[3]) == i.path {
			return fmt.Errorf("close %s first", f[1])
		}
	}
	if !found {
		return errors.New("session changed, refresh first")
	}
	return nil
}

func (i item) checkRemoval() error {
	if !i.linked() {
		return fmt.Errorf("refusing to remove main checkout")
	}
	tree := worktrees([]string{i.root})[i.path]
	if !tree.linked() || tree.root != i.root || tree.branch != i.branch {
		return errors.New("worktree changed · refresh and retry")
	}
	branch, err := command.Output("git", "-C", i.path, "branch", "--show-current")
	if err != nil || branch != "" {
		return err
	}
	// Git allows removing a clean detached checkout even when its HEAD is
	// the only reference to a commit. Only count refs that survive removal.
	ref, err := command.Output("git", "-C", i.path, "for-each-ref", "--contains=HEAD", "--count=1",
		"--format=%(refname)", "refs/heads", "refs/remotes", "refs/tags")
	if err != nil {
		return err
	}
	if ref == "" {
		return fmt.Errorf("create a branch or tag for the detached commit before deleting this worktree")
	}
	return nil
}
