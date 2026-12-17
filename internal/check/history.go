package check

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jasoncarey/jmux/internal/cleanup"
	"github.com/jasoncarey/jmux/internal/store"
)

type record struct {
	pid, timeout                             int
	id, state, command, path, revision, code string
	start, end                               float64
	initial, final                           string
}

const recordsQuery = `SELECT id, ifnull(pid,0), started, changed, state, command, path, ifnull(revision,''),
       ifnull(exit_code,'-'), ifnull(initial,''), ifnull(final,''), ifnull(seconds,0)
FROM runs LEFT JOIN check_inputs ON check_inputs.run_id=runs.id
LEFT JOIN check_limits ON check_limits.run_id=runs.id
WHERE command IS NOT NULL AND `

func (r *record) scan(row interface{ Scan(...any) error }) error {
	return row.Scan(&r.id, &r.pid, &r.start, &r.end, &r.state, &r.command, &r.path, &r.revision, &r.code, &r.initial, &r.final, &r.timeout)
}

func (r *record) refresh(db *store.DB) error {
	if r.state != "running" {
		return nil
	}
	state, err := RefreshRunning(db, r.id, r.pid)
	if err != nil {
		return err
	}
	r.end = store.Now()
	r.state = state
	if state == "running" && r.timeout > 0 && r.end-r.start >= float64(r.timeout) {
		r.state = "overdue"
	}
	return nil
}

func (r record) inputs(current func() inputs) string {
	fingerprint := ""
	if r.initial != "" && r.initial == r.final {
		fingerprint = current().fingerprint
	}
	return inputStatus(r.initial, r.final, fingerprint)
}

func History(db *store.DB, args []string) error {
	dir, err := workingDirectory()
	if err != nil {
		return err
	}
	filter := "path=?"
	arg := dir
	if len(args) > 0 {
		arg = args[0]
		filter = "substr(id,1,length(?1))=?1"
		if len(arg) < 4 {
			return errors.New("use at least four characters of a check ID")
		}
	}
	rows, err := db.Query(recordsQuery+filter+" ORDER BY started DESC, runs.rowid DESC LIMIT 10", arg)
	if err != nil {
		return err
	}
	defer cleanup.Close(rows)
	var records []record
	for rows.Next() {
		var r record
		if err := r.scan(rows); err != nil {
			return err
		}
		records = append(records, r)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if len(args) > 0 && len(records) != 1 {
		return errors.New("expected one matching check ID")
	}
	current := sync.OnceValue(captureInputs)
	for _, r := range records {
		if err := r.refresh(db); err != nil {
			return err
		}
		status := inputStatus(r.initial, r.final, "")
		if r.path == dir {
			status = r.inputs(current)
		}
		started := time.Unix(int64(r.start), 0).Format(time.DateTime)
		fmt.Printf("%s  %s  %s  %.1fs  %s\n", r.id[:8], started, r.state, r.end-r.start, r.command)
		fmt.Printf("  %s  %s  exit=%s  %s\n", r.path, r.revision, r.code, status)
	}
	if len(args) == 0 {
		return nil
	}
	f, err := os.Open(filepath.Join(db.Root, records[0].id+".log"))
	if err != nil {
		return err
	}
	defer cleanup.Close(f)
	_, err = io.Copy(os.Stdout, f)
	return err
}
