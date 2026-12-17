package task

import (
	"errors"
	"strings"

	"github.com/jasoncarey/jmux/internal/cleanup"
	"github.com/jasoncarey/jmux/internal/store"
)

type Summary struct {
	ID, Title, Handoff string
}

func Summaries(db *store.DB, path string) ([]Summary, error) {
	rows, err := db.Query(`SELECT task,substr(body,1,240),
    coalesce((SELECT substr(body,1,480) FROM task_notes h
    WHERE h.path=t.path AND h.task=t.task AND kind='handoff' ORDER BY version DESC LIMIT 1),'')
    FROM task_notes t WHERE path=? AND kind='ticket' AND version=(
    SELECT max(version) FROM task_notes WHERE path=t.path AND task=t.task AND kind='ticket')
    ORDER BY (SELECT max(rowid) FROM task_notes WHERE path=t.path AND task=t.task) DESC`, path)
	if err != nil {
		return nil, err
	}
	defer cleanup.Close(rows)
	var out []Summary
	for rows.Next() {
		var s Summary
		if err := rows.Scan(&s.ID, &s.Title, &s.Handoff); err != nil {
			return nil, err
		}
		s.Title, _, _ = strings.Cut(s.Title, "\n")
		s.Title = strings.TrimLeft(s.Title, "# ")
		out = append(out, s)
	}
	return out, rows.Err()
}

func Create(db *store.DB, path, id, title string) error {
	if !identifier.MatchString(id) {
		return errors.New("use a short task ID with letters, digits, dots, underscores or dashes")
	}
	body, err := read(strings.NewReader(title))
	if err != nil {
		return err
	}
	return save(db, path, id, 1, "ticket", body)
}
