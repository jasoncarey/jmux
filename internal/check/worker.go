package check

import (
	"errors"

	"github.com/jasoncarey/jmux/internal/cleanup"
	"github.com/jasoncarey/jmux/internal/store"
)

type WorkerResult struct {
	ID, Command, Status string
	fingerprint         string
}

type WorkerResults []WorkerResult

// WorkerChecks reads recorded results only. Polling the sidebar must not hash every checkout.
func WorkerChecks(db *store.DB, path, worker string) (WorkerResults, error) {
	rows, err := db.Query(recordsQuery+`path=? AND runs.id IN (
 SELECT run_id FROM check_workers WHERE worker=?
) ORDER BY started DESC, runs.rowid DESC`, path, worker)
	if err != nil {
		return nil, err
	}
	defer cleanup.Close(rows)
	var records []record
	seen := map[string]bool{}
	for rows.Next() {
		var r record
		if err := r.scan(rows); err != nil {
			return nil, err
		}
		if !seen[r.command] || r.state == "running" {
			records = append(records, r)
			seen[r.command] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out WorkerResults
	for _, r := range records {
		if err := r.refresh(db); err != nil {
			return nil, err
		}
		v := WorkerResult{ID: r.id, Command: r.command, Status: r.state}
		if r.initial == r.final {
			v.fingerprint = r.final
		}
		if r.state == "exit 0" {
			switch {
			case r.code != "0" || r.initial == "" || r.final == "":
				v.Status = "unknown"
			case r.initial != r.final:
				v.Status = "stale"
			}
		}
		out = append(out, v)
	}
	return out, nil
}

// Earlier reports whether a check ran on different stable inputs from the newest check.
func (results WorkerResults) Earlier(v WorkerResult) bool {
	return len(results) > 0 && results[0].fingerprint != "" && v.fingerprint != "" && v.fingerprint != results[0].fingerprint
}

func (results WorkerResults) verify(current string) error {
	if len(results) == 0 {
		return errors.New("missing checks")
	}
	if current == "" {
		return errors.New("unknown inputs")
	}
	for _, v := range results {
		if results.Earlier(v) {
			continue
		}
		if v.fingerprint != "" && v.fingerprint != current {
			return errors.New("stale checks")
		}
		if v.Status != "exit 0" {
			return errors.New("check " + v.Status)
		}
		if v.fingerprint == "" {
			return errors.New("unknown inputs")
		}
	}
	return nil
}

func VerifyWorker(db *store.DB, path, worker string) error {
	dir, err := workingDirectory()
	if err != nil || dir != path {
		return errors.New("use worktree root")
	}
	current := captureInputs()
	results, err := WorkerChecks(db, path, worker)
	if err != nil {
		return err
	}
	if err := results.verify(current.fingerprint); err != nil {
		return err
	}
	if current.fingerprint == current.revision {
		return errors.New("no local changes")
	}
	for _, v := range results {
		if results.Earlier(v) && (v.Status == "failed" || v.Status == "timeout") {
			if _, err := db.Exec("UPDATE runs SET dismissed=1 WHERE id=?", v.ID); err != nil {
				return err
			}
		}
	}
	return nil
}
