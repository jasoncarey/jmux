package check

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/jasoncarey/jmux/internal/cleanup"
	"github.com/jasoncarey/jmux/internal/store"
)

type result struct {
	ID, State      string
	End            float64
	Code           int
	Initial, Final string
}

func (r result) record(db *store.DB) {
	err := r.save(db)
	if err == nil {
		return
	}
	fmt.Fprintf(os.Stderr, "jmux: cannot record exit %d for %s: %v\n", r.Code, r.ID, err)
	if err := r.queue(db.Root); err != nil {
		fmt.Fprintln(os.Stderr, "jmux: unable to save pending result:", err)
		return
	}
	fmt.Fprintln(os.Stderr, "jmux: saved result locally for retry")
}

func (r result) save(db *store.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer cleanup.Rollback(tx)
	_, err = tx.Exec("UPDATE runs SET state=?,changed=?,exit_code=? WHERE id=? AND command IS NOT NULL", r.State, r.End, r.Code, r.ID)
	if err != nil {
		return err
	}
	if r.State != "interrupted" {
		_, err = tx.Exec(`UPDATE runs SET dismissed=1
WHERE state IN ('failed','timeout') AND (path,command)=(SELECT path,command FROM runs WHERE id=?1)
AND started < (SELECT max(started) FROM runs
    WHERE (path,command)=(SELECT path,command FROM runs WHERE id=?1)
    AND state IN ('exit 0','failed','timeout'))`, r.ID)
		if err != nil {
			return err
		}
	}
	_, err = tx.Exec("INSERT OR IGNORE INTO check_inputs(run_id,initial,final) VALUES(?,?,?)", r.ID, r.Initial, r.Final)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (r result) queue(root string) error {
	dir := filepath.Join(root, "pending")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, r.ID)
	if err := os.WriteFile(path+".tmp", data, 0600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path+".json")
}

func Recover(db *store.DB) error {
	dir := filepath.Join(db.Root, "pending")
	files, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, file := range files {
		if filepath.Ext(file.Name()) != ".json" {
			continue
		}
		path := filepath.Join(dir, file.Name())
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		var r result
		if err := json.Unmarshal(data, &r); err != nil {
			return fmt.Errorf("reading %s: %w", path, err)
		}
		if err := r.save(db); err != nil {
			return err
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func RefreshRunning(db *store.DB, id string, pid int) (string, error) {
	if pid <= 0 || syscall.Kill(pid, 0) != syscall.ESRCH {
		return "running", nil
	}
	_, err := db.Exec("UPDATE runs SET state='interrupted',changed=? WHERE id=? AND state='running'", store.Now(), id)
	return "interrupted", err
}
