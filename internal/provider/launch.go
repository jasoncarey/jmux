package provider

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"github.com/jasoncarey/jmux/internal/store"
	"github.com/jasoncarey/jmux/internal/tmux"
)

func Supported(name string) bool {
	return name == "claude" || name == "codex"
}

func Launch(db *store.DB, args []string) error {
	if len(args) == 0 || !Supported(args[0]) {
		return fmt.Errorf("run expects claude or codex")
	}
	provider := args[0]
	path, err := exec.LookPath(provider)
	if err != nil {
		return err
	}
	pane := os.Getenv("TMUX_PANE")
	server := tmux.ServerID()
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
		defer tx.Rollback()
		if _, err = tx.Exec("DELETE FROM runs WHERE server=? AND pane=? AND command IS NULL", server, pane); err != nil {
			return err
		}
		if _, err = tx.Exec(`INSERT INTO runs(id,server,pane,pid,provider,path,state,changed) VALUES(?,?,?,?,?,?,'unconfirmed',?)`, id, server, pane, os.Getpid(), provider, cwd, store.Now()); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		os.Setenv("JMUX_RUN", id)
		os.Setenv("JMUX_BIN", exe)
		if os.Getenv("JMUX_LEGACY_HOOKS") == "1" {
			os.Setenv("FLEET_RUN", id)
		}
		if provider == "claude" {
			args = append([]string{provider, "--settings", HookConfig(provider)}, args[1:]...)
		}
	}
	return syscall.Exec(path, args, os.Environ())
}
