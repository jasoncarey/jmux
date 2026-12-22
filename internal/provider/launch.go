// Package provider launches coding agents and translates hook events into pane state.
package provider

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jasoncarey/jmux/internal/cleanup"
	"github.com/jasoncarey/jmux/internal/diagnostic"
	"github.com/jasoncarey/jmux/internal/store"
	"github.com/jasoncarey/jmux/internal/task"
	"github.com/jasoncarey/jmux/internal/tmux"
	"github.com/jasoncarey/jmux/internal/transcript"
)

func Supported(name string) bool {
	return name == "claude" || name == "codex"
}

var conversationID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,127}$`)

func CanResume(name, id string) bool {
	return Supported(name) && conversationID.MatchString(id)
}

func Launch(db *store.DB, args []string) (err error) {
	pane, server := os.Getenv("TMUX_PANE"), tmux.ServerID()
	var archive transcript.Link
	var assignment string
	var resume string
	if len(args) > 0 && args[0] == "--resume-id" {
		if len(args) != 3 || !CanResume(args[2], args[1]) {
			return errors.New("expected a saved conversation ID and provider")
		}
		resume = args[1]
		option := "resume"
		if args[2] == "claude" {
			option = "--resume"
		}
		args = []string{args[2], option, resume}
	} else if len(args) > 0 && args[0] == "--assignment" {
		if len(args) < 3 || args[1] == "" || pane == "" || server == "" {
			return fmt.Errorf("expected a sidebar task and provider in tmux")
		}
		assignment, args = args[1], args[2:]
	} else if len(args) > 0 && args[0] == "--task" {
		if len(args) < 3 || !Supported(args[2]) {
			return fmt.Errorf("usage: jmux run --task ID claude|codex [args...]")
		}
		if pane == "" || server == "" {
			return fmt.Errorf("run --task requires tmux")
		}
		var err error
		archive, err = transcript.ForTask(db, args[1])
		if err != nil {
			return err
		}
		args = args[2:]
	}
	if len(args) == 0 || !Supported(args[0]) {
		return fmt.Errorf("run expects claude or codex")
	}
	provider := args[0]
	path, err := exec.LookPath(provider)
	if err != nil {
		return err
	}
	if pane != "" && server != "" {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		id := store.NewID()
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		defer cleanup.Rollback(tx)
		if _, err = tx.Exec("DELETE FROM runs WHERE server=? AND pane=? AND command IS NULL", server, pane); err != nil {
			return err
		}
		if _, err = tx.Exec(`INSERT INTO runs(id,server,pane,pid,provider,path,state,changed,conversation)
 VALUES(?,?,?,?,?,?,'unconfirmed',?,nullif(?,''))`, id, server, pane, os.Getpid(), provider, cwd, store.Now(), resume); err != nil {
			return err
		}
		if err = archive.Register(tx, id); err != nil {
			return err
		}
		if assignment != "" {
			if err = task.RegisterAgent(tx, cwd, id, provider, assignment); err != nil {
				return err
			}
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		if strings.HasPrefix(assignment, "auto-review:") {
			// A successful exec replaces this process without running defers.
			defer func() { err = errors.Join(err, task.ReviewerExecFailed(db, id)) }()
		}
		if err := os.Setenv("JMUX_RUN", id); err != nil {
			return err
		}
		if err := os.Setenv("JMUX_BIN", exe); err != nil {
			return err
		}
		experiment := os.Getenv("JMUX_PREVIEW_BIN") != "" || os.Getenv("JMUX_SIDEBAR_BIN") != ""
		if os.Getenv("JMUX_LEGACY_HOOKS") == "1" || provider == "codex" && experiment {
			if err := os.Setenv("FLEET_RUN", id); err != nil {
				return err
			}
		}
		if provider == "claude" {
			args = append([]string{provider, "--settings", HookConfig(provider)}, args[1:]...)
		} else if !slices.Contains(args, "--no-daemon") {
			// A shared Codex server can run hooks with another pane's environment.
			args = append([]string{provider, "--no-daemon"}, args[1:]...)
		}
	}
	diagnostic.Record("provider.launch", time.Time{}, nil, "provider", provider)
	return syscall.Exec(path, args, os.Environ())
}
