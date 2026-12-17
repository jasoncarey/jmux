// Package check runs commands with deadlines and records their results and Git input fingerprints.
package check

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jasoncarey/jmux/internal/cleanup"
	"github.com/jasoncarey/jmux/internal/store"
	"github.com/jasoncarey/jmux/internal/tmux"
)

func workingDirectory() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(dir)
}

func Run(db *store.DB, args []string) (int, error) {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	timeout := fs.Int("timeout", 300, "timeout in seconds")
	if err := fs.Parse(args); err != nil {
		return 2, err
	}
	if fs.NArg() == 0 || *timeout <= 0 {
		return 2, errors.New("check [--timeout seconds] -- command [args...]")
	}
	path, err := workingDirectory()
	if err != nil {
		return 1, err
	}
	id := store.NewID()
	argv := fs.Args()
	label := commandLabel(argv)
	file := filepath.Join(db.Root, id+".log")
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return 1, err
	}
	defer cleanup.Close(f)
	before := captureInputs()
	start := store.Now()
	tx, err := db.Begin()
	if err != nil {
		return 1, err
	}
	defer cleanup.Rollback(tx)
	_, err = tx.Exec(`INSERT INTO runs(id,server,pane,pid,provider,path,state,changed,started,command,revision)
 VALUES(?,?,?,?,'check',?,'running',?,?,?,?)`, id, tmux.ServerID(), os.Getenv("TMUX_PANE"), os.Getpid(), path, start, start, label, before.revision)
	if err != nil {
		return 1, err
	}
	if _, err := tx.Exec("INSERT INTO check_limits(run_id,seconds) VALUES(?,?)", id, *timeout); err != nil {
		return 1, err
	}
	if worker := os.Getenv("JMUX_RUN"); worker != "" {
		if _, err := tx.Exec(`INSERT INTO check_workers(run_id,worker)
 SELECT ?,worker FROM delegations WHERE worker=? AND path=?`, id, worker, path); err != nil {
			return 1, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 1, err
	}
	fmt.Printf("jmux %s · %s · timeout %ds\n%s\n", id[:8], label, *timeout, file)
	state, code := execute(argv, time.Duration(*timeout)*time.Second, f)
	end := store.Now()
	after := captureInputs()
	completed := result{ID: id, State: state, End: end, Code: code, Initial: before.fingerprint, Final: after.fingerprint}
	completed.record(db)
	if info, err := f.Stat(); err == nil {
		tail := io.NewSectionReader(f, max(0, info.Size()-4096), 4096)
		if _, err := io.Copy(os.Stdout, tail); err != nil {
			fmt.Fprintln(os.Stderr, "jmux: displaying check log:", err)
		}
	}
	fmt.Printf("\njmux %s · %s · %.1fs · %s · jmux log %s\n", id[:8], state, end-start, inputStatus(before.fingerprint, after.fingerprint, after.fingerprint), id[:8])
	return code, nil
}

func commandLabel(argv []string) string {
	words := make([]string, len(argv))
	for i, v := range argv {
		words[i] = v
		if v == "" || strings.ContainsAny(v, " \t\n\"'\\") {
			words[i] = strconv.Quote(v)
		}
	}
	return strings.Join(words, " ")
}
