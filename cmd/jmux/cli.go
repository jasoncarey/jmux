package main

import (
	"cmp"
	"errors"
	"fmt"
	"os"

	"github.com/jasoncarey/jmux/internal/attention"
	"github.com/jasoncarey/jmux/internal/check"
	"github.com/jasoncarey/jmux/internal/cleanup"
	"github.com/jasoncarey/jmux/internal/inspect"
	"github.com/jasoncarey/jmux/internal/note"
	"github.com/jasoncarey/jmux/internal/prepare"
	"github.com/jasoncarey/jmux/internal/provider"
	"github.com/jasoncarey/jmux/internal/review"
	"github.com/jasoncarey/jmux/internal/store"
	"github.com/jasoncarey/jmux/internal/task"
	"github.com/jasoncarey/jmux/internal/tmux"
	"github.com/jasoncarey/jmux/internal/transcript"
	"github.com/jasoncarey/jmux/internal/workspace"
)

const usage = `jmux · Git worktrees and coding agents in tmux

  jmux [picker]                     open workspace picker
  jmux dashboard                    monitor agents and resume local conversations
  jmux list | status                list workspaces or print pending counts
  jmux next | ack                   visit next action or dismiss current item
  jmux new BRANCH                   create a workspace from this repo
  jmux run claude|codex [args...]   track an interactive agent
  jmux run --task ID claude|codex   also archive transcripts for this task
  jmux hooks claude|codex           print hook configuration
  jmux check [--timeout SEC] -- CMD record a noninteractive check
  jmux inspect [--json]             show repository instructions and check evidence
  jmux review [--base REF] -- A B   review local or PR changes with two adapters
  jmux notes [show | --stdin]       edit, print or replace private worktree notes
  jmux task list | ACTION ID        new, edit, show or handoff a private task
  jmux transcript list|search|show  find archived conversations in this worktree
  jmux prepare commit | pr BASE     draft from staged files or committed PR changes
  jmux log [ID]                     show recent checks or a full log`

func run(args []string) (int, error) {
	if len(args) == 0 {
		args = []string{"picker"}
	}
	cmd, args := args[0], args[1:]
	switch cmd {
	case "help", "--help", "-h":
		fmt.Println(usage)
		return 0, nil
	case "dashboard":
		return 0, workspace.ShowDashboard()
	case "__supervise":
		return check.Supervise(args), nil
	case "review":
		return review.Run(args)
	case "hooks":
		if len(args) != 1 || !provider.Supported(args[0]) {
			return 2, errors.New("hooks expects claude or codex")
		}
		fmt.Println(provider.HookConfig(args[0]))
		return 0, nil
	case "hook":
		id := cmp.Or(os.Getenv("JMUX_RUN"), os.Getenv("FLEET_RUN"))
		if id == "" {
			return 0, nil
		}
		db, err := store.Open()
		if err != nil {
			return 0, nil
		}
		defer cleanup.Close(db)
		_ = provider.Hook(db, id, os.Stdin)
		return 0, nil
	}
	db, err := store.Open()
	if err != nil {
		return 1, err
	}
	defer cleanup.Close(db)
	if err := check.Recover(db); err != nil {
		fmt.Fprintln(os.Stderr, "jmux: pending check result:", err)
	}
	return dispatch(db, cmd, args)
}

func dispatch(db *store.DB, cmd string, args []string) (int, error) {
	origin, _ := os.Getwd()
	switch cmd {
	case "notes":
		return note.Run(db, args)
	case "task":
		return task.Run(db, args)
	case "transcript":
		return transcript.Run(db, args)
	case "prepare":
		return prepare.Run(db, args)
	case "inspect":
		return inspect.Run(db, args)
	case "check":
		return check.Run(db, args)
	case "log":
		return 0, check.History(db, args)
	case "run":
		return 0, provider.Launch(db, args)
	case "picker", "new", "__dashboard":
		client, err := tmux.ClientName()
		if err != nil {
			return 1, err
		}
		if cmd == "__dashboard" {
			return 0, workspace.Dashboard(db, client)
		}
		if cmd == "new" {
			if len(args) != 1 {
				return 2, errors.New("new expects a branch")
			}
			return 0, workspace.Open(origin, args[0], client)
		}
		if path, err := tmux.Output("display-message", "-p", "-c", client, "#{pane_current_path}"); err == nil && path != "" {
			origin = path
		}
		return 0, workspace.Pick(db, client, origin)
	case "list", "status", "next", "ack", "open", "preview":
		return runWithSnapshot(db, cmd, args, origin)
	default:
		return 2, errors.New(usage)
	}
}

func runWithSnapshot(db *store.DB, cmd string, args []string, origin string) (int, error) {
	s, err := attention.Read(db)
	if err != nil {
		return 1, err
	}
	switch cmd {
	case "status":
		if text := s.Summary(); text != "" {
			fmt.Println(text)
		}
	case "ack":
		pane := os.Getenv("TMUX_PANE")
		if len(args) > 0 {
			pane = args[0]
		}
		return 0, s.Ack(db, pane)
	case "next", "open":
		client, session := "", ""
		if len(args) > 0 {
			client = args[0]
		} else {
			client, err = tmux.ClientName()
			if err != nil {
				return 1, err
			}
		}
		if cmd == "open" && len(args) == 2 {
			session = args[1]
		}
		return 0, s.Jump(db, client, session)
	case "list":
		if len(args) > 0 {
			origin = args[0]
		}
		return 0, workspace.List(s, origin)
	case "preview":
		if len(args) == 1 {
			workspace.Preview(s, args[0])
		}
	}
	return 0, nil
}
