package check

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/jasoncarey/jmux/internal/store"
)

type record struct {
	pid                                      int
	id, state, command, path, revision, code string
	start, end                               float64
	initial, final                           string
}

func History(db *store.DB, args []string) error {
	dir, err := os.Getwd()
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
	rows, err := db.Query(`SELECT id, ifnull(pid,0), started, changed, state, command, path, revision,
       ifnull(exit_code,'-'), ifnull(initial,''), ifnull(final,'')
FROM runs LEFT JOIN check_inputs ON run_id=id
WHERE command IS NOT NULL AND `+filter+" ORDER BY started DESC LIMIT 10", arg)
	if err != nil {
		return err
	}
	defer rows.Close()
	var records []record
	for rows.Next() {
		var r record
		if err := rows.Scan(&r.id, &r.pid, &r.start, &r.end, &r.state, &r.command, &r.path, &r.revision, &r.code, &r.initial, &r.final); err != nil {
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
	current := ""
	for _, r := range records {
		if r.path == dir && r.initial != "" && r.initial == r.final {
			current = captureInputs().fingerprint
			break
		}
	}
	for _, r := range records {
		if r.state == "running" {
			r.state, err = RefreshRunning(db, r.id, r.pid)
			if err != nil {
				return err
			}
			r.end = store.Now()
		}
		started := time.Unix(int64(r.start), 0).Format(time.DateTime)
		fmt.Printf("%s  %s  %s  %.1fs  %s\n", r.id[:8], started, r.state, r.end-r.start, r.command)
		fmt.Printf("  %s  %s  exit=%s  %s\n", r.path, r.revision, r.code, inputStatus(r.initial, r.final, current))
	}
	if len(args) == 0 {
		return nil
	}
	f, err := os.Open(filepath.Join(db.Root, records[0].id+".log"))
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(os.Stdout, f)
	return err
}
