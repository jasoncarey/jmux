package check

import (
	"database/sql"
	"errors"
	"sync"

	"github.com/jasoncarey/jmux/internal/cleanup"
	"github.com/jasoncarey/jmux/internal/store"
)

type Evidence struct {
	ID      string `json:"id,omitempty"`
	Status  string `json:"status"`
	Inputs  string `json:"inputs,omitempty"`
	Elapsed int    `json:"elapsed_seconds,omitempty"`
	Timeout int    `json:"timeout_seconds,omitempty"`
}

func Latest(db *store.DB, root string, commands []string) (map[string]Evidence, error) {
	latest := make(map[string]Evidence)
	stmt, err := db.Prepare(recordsQuery + "path=? AND command=? ORDER BY started DESC, runs.rowid DESC LIMIT 1")
	if err != nil {
		return nil, err
	}
	defer cleanup.Close(stmt)
	current := sync.OnceValue(captureInputs)
	for _, command := range commands {
		var r record
		err := r.scan(stmt.QueryRow(root, command))
		if errors.Is(err, sql.ErrNoRows) {
			latest[command] = Evidence{Status: "missing"}
			continue
		}
		if err != nil {
			return nil, err
		}
		if err := r.refresh(db); err != nil {
			return nil, err
		}
		e := Evidence{ID: r.id, Status: r.state, Timeout: r.timeout, Elapsed: int(r.end - r.start)}
		if r.state != "running" && r.state != "overdue" {
			e.Inputs = r.inputs(current)
		}
		if r.state == "exit 0" && e.Inputs != "inputs match" {
			e.Status = "stale"
			if e.Inputs == "inputs unknown" {
				e.Status = "unknown"
			}
		}
		latest[command] = e
	}
	return latest, nil
}
