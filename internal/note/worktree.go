package note

import (
	"errors"
	"fmt"
	"os"

	"github.com/jasoncarey/jmux/internal/repo"
	"github.com/jasoncarey/jmux/internal/store"
)

func Worktree(db *store.DB, path string) (string, error) {
	var body string
	err := db.QueryRow("SELECT COALESCE((SELECT body FROM worktree_notes WHERE path=?),'')", path).Scan(&body)
	return body, err
}

func Run(db *store.DB, args []string) (int, error) {
	if len(args) > 1 || len(args) == 1 && args[0] != "show" && args[0] != "--stdin" {
		return 2, errors.New("usage: jmux notes [show | --stdin]")
	}
	path, err := repo.Root()
	if err != nil {
		return 1, err
	}
	initial, err := Worktree(db, path)
	if err != nil {
		return 1, err
	}
	var body string
	switch {
	case len(args) == 0:
		body, err = Edit(db.Root, initial, true)
	case args[0] == "show":
		if initial != "" {
			fmt.Println(initial)
		}
		return 0, nil
	default:
		body, err = Read(os.Stdin, true)
	}
	if err != nil {
		return 1, err
	}
	if body == initial {
		return 0, nil
	}
	if err := save(db, path, initial, body); err != nil {
		return 1, Preserve(db.Root, body, err)
	}
	return 0, nil
}

func save(db *store.DB, path, initial, body string) error {
	result, err := db.Exec(`INSERT INTO worktree_notes(path,body) VALUES(?,?)
 ON CONFLICT(path) DO UPDATE SET body=excluded.body WHERE worktree_notes.body=?`, path, body, initial)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return errors.New("worktree notes changed during edit")
	}
	return nil
}
