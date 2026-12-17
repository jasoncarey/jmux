package transcript

import (
	"database/sql"
	"errors"
	"fmt"
	"os"

	"github.com/jasoncarey/jmux/internal/cleanup"
	"github.com/jasoncarey/jmux/internal/repo"
	"github.com/jasoncarey/jmux/internal/store"
)

func Run(db *store.DB, args []string) (int, error) {
	path, err := repo.Root()
	if err != nil {
		return 1, err
	}
	var query, task string
	switch {
	case len(args) == 2 && args[0] == "show":
		return 0, show(db, path, args[1])
	case len(args) >= 1 && len(args) <= 2 && args[0] == "list":
		if len(args) == 2 {
			task = args[1]
		}
	case len(args) >= 2 && len(args) <= 3 && args[0] == "search" && args[1] != "":
		query = args[1]
		if len(args) == 3 {
			task = args[2]
		}
	default:
		return 2, errors.New("usage: jmux transcript list [TASK] | search TEXT [TASK] | show ID")
	}
	return 0, list(db, path, task, query)
}

func show(db *store.DB, path, id string) error {
	var data []byte
	err := db.QueryRow("SELECT body FROM transcripts WHERE path=? AND id=?", path, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("unknown transcript in this worktree")
	}
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(data)
	return err
}

func list(db *store.DB, path, task, query string) error {
	rows, err := db.Query(`SELECT id,task,provider,updated,session FROM transcripts
 WHERE path=? AND (?='' OR task=?) AND (?='' OR instr(body,?)>0)
 ORDER BY updated DESC,id DESC`, path, task, task, query, []byte(query))
	if err != nil {
		return err
	}
	defer cleanup.Close(rows)
	for rows.Next() {
		var id int64
		var task, provider, updated, session string
		if err := rows.Scan(&id, &task, &provider, &updated, &session); err != nil {
			return err
		}
		fmt.Printf("%d  %s  %s  %s UTC  %q\n", id, task, provider, updated, session)
	}
	return rows.Err()
}
