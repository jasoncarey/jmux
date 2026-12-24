// Package task keeps private ticket revisions and handoffs for each worktree.
package task

import (
	"errors"
	"fmt"
	"os"
	"regexp"

	"github.com/jasoncarey/jmux/internal/cleanup"
	"github.com/jasoncarey/jmux/internal/note"
	"github.com/jasoncarey/jmux/internal/repo"
	"github.com/jasoncarey/jmux/internal/store"
)

var identifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)

func Version(db *store.DB, path, id string) (int, error) {
	var version int
	err := db.QueryRow("SELECT COALESCE(MAX(version),0) FROM task_notes WHERE path=? AND task=?", path, id).Scan(&version)
	return version, err
}

func Run(db *store.DB, args []string) (int, error) {
	path, err := repo.Root()
	if err != nil {
		return 1, err
	}
	if len(args) == 1 && args[0] == "list" {
		return 0, list(db, path)
	}
	usage := errors.New("usage: jmux task list | show ID | new|edit|handoff ID [--stdin]")
	if len(args) < 2 || !identifier.MatchString(args[1]) {
		return 2, usage
	}
	action, id := args[0], args[1]
	switch action {
	case "show":
		if len(args) != 2 {
			return 2, usage
		}
		return 0, show(db, path, id)
	case "new", "edit", "handoff":
		if len(args) > 3 || len(args) == 3 && args[2] != "--stdin" {
			return 2, usage
		}
	default:
		return 2, usage
	}
	return writeNote(db, path, id, action, len(args) == 3)
}

func writeNote(db *store.DB, path, id, action string, fromStdin bool) (int, error) {
	version, err := Version(db, path, id)
	if err != nil {
		return 1, err
	}
	if action == "new" && version > 0 {
		return 1, errors.New("task already exists")
	}
	if action != "new" && version == 0 {
		return 1, errors.New("unknown task")
	}
	var initial string
	if action == "edit" {
		err = db.QueryRow("SELECT body FROM task_notes WHERE path=? AND task=? AND kind='ticket' ORDER BY version DESC LIMIT 1", path, id).Scan(&initial)
		if err != nil {
			return 1, err
		}
	}
	var body string
	if fromStdin {
		body, err = note.Read(os.Stdin, false)
	} else {
		body, err = note.Edit(db.Root, initial, false)
	}
	if err != nil {
		return 1, err
	}
	if body == initial {
		return 0, nil
	}
	kind := "ticket"
	if action == "handoff" {
		kind = "handoff"
	}
	version++
	if err := save(db, path, id, version, kind, body); err != nil {
		return 1, fmt.Errorf("saving %s version %d: %w", id, version, note.Preserve(db.Root, body, err))
	}
	fmt.Printf("%s · %s saved · version %d\n", id, kind, version)
	return 0, nil
}

func save(db *store.DB, path, id string, version int, kind, body string) error {
	result, err := db.Exec(`INSERT INTO task_notes(path,task,version,kind,body) VALUES(?,?,?,?,?)
 ON CONFLICT(path,task,version) DO NOTHING`, path, id, version, kind, body)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return errors.New("task changed during edit")
	}
	return nil
}

func list(db *store.DB, path string) error {
	rows, err := db.Query("SELECT task,MAX(created) FROM task_notes WHERE path=? GROUP BY task ORDER BY MAX(created) DESC,task", path)
	if err != nil {
		return err
	}
	defer cleanup.Close(rows)
	for rows.Next() {
		var id, created string
		if err := rows.Scan(&id, &created); err != nil {
			return err
		}
		fmt.Printf("%s  %s UTC\n", id, created)
	}
	return rows.Err()
}

func show(db *store.DB, path, id string) error {
	rows, err := db.Query(`SELECT kind,created,body FROM task_notes
 WHERE path=? AND task=? AND (kind='handoff' OR version=(
 SELECT MAX(version) FROM task_notes WHERE path=? AND task=? AND kind='ticket'))
 ORDER BY kind DESC,version`, path, id, path, id)
	if err != nil {
		return err
	}
	defer cleanup.Close(rows)
	found := false
	for rows.Next() {
		var kind, created, body string
		if err := rows.Scan(&kind, &created, &body); err != nil {
			return err
		}
		fmt.Printf("## %s · %s · %s UTC\n\n%s\n\n", id, kind, created, body)
		found = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !found {
		return errors.New("unknown task")
	}
	return nil
}
