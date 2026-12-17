package task

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/jasoncarey/jmux/internal/check"
	"github.com/jasoncarey/jmux/internal/cleanup"
	"github.com/jasoncarey/jmux/internal/store"
	"github.com/jasoncarey/jmux/internal/tmux"
)

type Delegation struct {
	Worker, Provider, Reviewer, ReviewState string
	AutoReview                              bool
	Checks                                  check.WorkerResults
}

func RegisterAgent(tx *sql.Tx, path, run, provider, assignment string) error {
	role, id, _ := strings.Cut(assignment, ":")
	var token string
	if role == "auto-review" {
		id, token, _ = strings.Cut(id, ":")
		if token == "" {
			return errors.New("missing automatic review claim")
		}
	}
	var found bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM task_notes WHERE path=? AND task=?)`, path, id).Scan(&found); err != nil {
		return err
	}
	if !found {
		return errors.New("unknown sidebar task in this worktree")
	}
	switch role {
	case "work", "auto":
		_, err := tx.Exec(`INSERT INTO delegations(path,task,worker,provider,auto_review)
 VALUES(?,?,?,?,?)`, path, id, run, provider, role == "auto")
		return err
	case "review", "auto-review":
		result, err := tx.Exec(`UPDATE delegations SET reviewer=?, review_state='requested', auto_review=0
 WHERE path=? AND task=? AND provider<>? AND (?='' OR (reviewer='' AND worker IN
 (SELECT worker FROM review_launches WHERE token=? AND started>?)))`,
			run, path, id, provider, token, token, store.Now()-launchLease.Seconds())
		if err != nil {
			return err
		}
		if count, err := result.RowsAffected(); err != nil || count != 1 {
			return errors.New("expected a separate reviewer for this delegated task")
		}
		_, err = tx.Exec(`DELETE FROM review_launches WHERE worker IN
 (SELECT worker FROM delegations WHERE path=? AND task=?)`, path, id)
		return err
	}
	return errors.New("invalid sidebar assignment")
}

func ReviewerExecFailed(db *store.DB, run string) error {
	_, err := db.Exec(`UPDATE delegations SET reviewer='', auto_review=1, review_state='launch failed'
 WHERE reviewer=? AND review_state='requested'`, run)
	return err
}

func Delegations(db *store.DB, path string) (map[string]Delegation, error) {
	rows, err := db.Query(`SELECT task,worker,provider,reviewer,
 CASE WHEN review_state='starting' AND coalesce(started,0)<=? THEN 'launch failed' ELSE review_state END,
 auto_review FROM delegations LEFT JOIN review_launches USING(worker) WHERE path=?`, store.Now()-launchLease.Seconds(), path)
	if err != nil {
		return nil, err
	}
	defer cleanup.Close(rows)
	out := map[string]Delegation{}
	for rows.Next() {
		var id string
		var d Delegation
		if err := rows.Scan(&id, &d.Worker, &d.Provider, &d.Reviewer, &d.ReviewState, &d.AutoReview); err != nil {
			return nil, err
		}
		out[id] = d
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for id, d := range out {
		d.Checks, err = check.WorkerChecks(db, path, d.Worker)
		if err != nil {
			return nil, err
		}
		out[id] = d
	}
	return out, nil
}

const ReviewPrompt = "Review the changes in this worktree against the default branch, including uncommitted changes. Report concrete findings and verification gaps. Do not modify files, commit, push or publish."

// Older sidebar builds consumed the opt-in before starting the window.
const reviewAvailable = `reviewer='' AND (auto_review=1 OR review_state IN ('starting','launch failed'))`
const launchLease = 15 * time.Second

func claimReview(db *store.DB, worker, token string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer cleanup.Rollback(tx)
	now := store.Now()
	result, err := tx.Exec(`UPDATE delegations SET auto_review=1, review_state='starting'
 WHERE worker=? AND `+reviewAvailable+` AND NOT EXISTS (
 SELECT 1 FROM review_launches WHERE worker=? AND started>?)`, worker, worker, now-launchLease.Seconds())
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("automatic review unavailable or already requested")
	}
	if _, err := tx.Exec("INSERT OR REPLACE INTO review_launches VALUES (?,?,?)", worker, token, now); err != nil {
		return err
	}
	return tx.Commit()
}

func releaseReview(db *store.DB, worker, token string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer cleanup.Rollback(tx)
	if _, err := tx.Exec(`UPDATE delegations SET review_state='launch failed'
 WHERE worker=? AND reviewer='' AND worker IN (SELECT worker FROM review_launches WHERE token=?)`, worker, token); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM review_launches WHERE worker=? AND token=?", worker, token); err != nil {
		return err
	}
	return tx.Commit()
}

func waitForReviewer(db *store.DB, worker string) error {
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		var state string
		if err := db.QueryRow("SELECT review_state FROM delegations WHERE worker=?", worker).Scan(&state); err != nil {
			return err
		}
		switch state {
		case "requested", "replied":
			return nil
		case "launch failed":
			return errors.New("could not execute the reviewer")
		}
	}
	return errors.New("reviewer did not register. Check the provider on tmux's PATH and retry the handoff")
}

func requestReview(db *store.DB, path, id string) error {
	worker, pane := os.Getenv("JMUX_RUN"), os.Getenv("TMUX_PANE")
	var provider string
	err := db.QueryRow(`SELECT d.provider FROM delegations d JOIN runs r ON r.id=d.worker
 WHERE d.worker=? AND d.path=? AND d.task=? AND r.server=? AND r.pane=? AND `+reviewAvailable,
		worker, path, id, tmux.ServerID(), pane).Scan(&provider)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("automatic review unavailable or already requested")
	}
	if err != nil {
		return err
	}
	reviewer := "codex"
	if provider == "codex" {
		reviewer = "claude"
	}
	if _, err := exec.LookPath(reviewer); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	session, err := tmux.Output("display-message", "-pt", pane, "#{session_id}")
	if err != nil || session == "" {
		return errors.New("cannot locate task session")
	}
	if err := check.VerifyWorker(db, path, worker); err != nil {
		_, saveErr := db.Exec(`UPDATE delegations SET review_state=?, auto_review=1 WHERE worker=? AND `+reviewAvailable+`
 AND NOT EXISTS (SELECT 1 FROM review_launches WHERE worker=?)`, err.Error(), worker, worker)
		return errors.Join(fmt.Errorf("%w. Rerun task checks with jmux check from the root and retry the handoff", err), saveErr)
	}
	token := store.NewID()
	if err := claimReview(db, worker, token); err != nil {
		return err
	}
	err = tmux.Run("new-window", "-d", "-t", session+":", "-c", path,
		"-e", "JMUX_STATE_DIR="+db.Root,
		exe, "run", "--assignment", "auto-review:"+id+":"+token, reviewer, fmt.Sprintf("Task %s. %s", id, ReviewPrompt))
	if err == nil {
		err = waitForReviewer(db, worker)
	}
	if err != nil {
		return errors.Join(err, releaseReview(db, worker, token))
	}
	return nil
}
