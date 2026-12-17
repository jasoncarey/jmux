// Package task keeps private ticket revisions and handoffs for each worktree.
package task

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jasoncarey/jmux/internal/cleanup"
	"github.com/jasoncarey/jmux/internal/command"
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
	usage := errors.New("usage: jmux task list | show ID | new|edit ID [--stdin] | handoff ID [--stdin] [--review]")
	if len(args) < 2 || !identifier.MatchString(args[1]) {
		return 2, usage
	}
	action, id := args[0], args[1]
	review := action == "handoff" && len(args) > 2 && args[len(args)-1] == "--review"
	if review {
		args = args[:len(args)-1]
	}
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
	code, err := writeNote(db, path, id, action, len(args) == 3)
	if err == nil && review {
		if err := requestReview(db, path, id); err != nil {
			return 1, fmt.Errorf("handoff saved, review not launched: %w", err)
		}
	}
	return code, err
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
		body, err = read(os.Stdin)
	} else {
		body, err = edit(db.Root, initial)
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
		return 1, fmt.Errorf("saving %s version %d: %w", id, version, preserve(db.Root, body, err))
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

func preserve(state, body string, cause error) error {
	f, err := os.CreateTemp(state, "unsaved-*.md")
	if err == nil {
		_, writeErr := fmt.Fprintln(f, body)
		err = errors.Join(writeErr, f.Close())
	}
	if err != nil {
		return fmt.Errorf("%w (could not save draft: %v)", cause, err)
	}
	return fmt.Errorf("%w (draft saved to %s)", cause, f.Name())
}

func read(r io.Reader) (string, error) {
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return "", err
	}
	if len(data) > limit || !utf8.Valid(data) {
		return "", errors.New("expected up to 1 MiB of UTF-8 text")
	}
	body := strings.TrimSpace(strings.ReplaceAll(string(data), "\r\n", "\n"))
	if body == "" {
		return "", errors.New("empty note")
	}
	for _, r := range body {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return "", errors.New("invalid control character in note")
		}
	}
	return body, nil
}

func edit(state, initial string) (string, error) {
	dir, err := os.MkdirTemp(state, "draft-")
	if err != nil {
		return "", err
	}
	keep := false
	defer func() {
		if !keep {
			cleanup.RemoveAll(dir)
		}
	}()
	path := filepath.Join(dir, "note.md")
	if initial != "" {
		initial += "\n"
	}
	if err := os.WriteFile(path, []byte(initial), 0600); err != nil {
		return "", err
	}
	editor := cmp.Or(os.Getenv("VISUAL"), os.Getenv("EDITOR"), "nvim")
	if err := command.Interactive(editor, path); err != nil {
		return "", err
	}
	f, err := os.OpenInRoot(dir, "note.md")
	if err != nil {
		return "", err
	}
	defer cleanup.Close(f)
	body, err := read(f)
	if err != nil {
		keep = true
		return "", fmt.Errorf("%w (draft saved to %s)", err, path)
	}
	return body, nil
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
