// Package transcript archives, searches and retrieves conversations linked to worktree tasks.
package transcript

import (
	"bytes"
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"unicode/utf8"

	"github.com/jasoncarey/jmux/internal/cleanup"
	"github.com/jasoncarey/jmux/internal/repo"
	"github.com/jasoncarey/jmux/internal/store"
	"github.com/jasoncarey/jmux/internal/task"
)

type Link struct {
	Path, Task string
}

func ForTask(db *store.DB, id string) (Link, error) {
	path, err := repo.Root()
	if err != nil {
		return Link{}, err
	}
	version, err := task.Version(db, path, id)
	if err != nil {
		return Link{}, err
	}
	if version == 0 {
		return Link{}, errors.New("unknown task in this worktree")
	}
	link := Link{Path: path, Task: id}
	return link, link.checkStorage(db)
}

func (l Link) checkStorage(db *store.DB) error {
	dir, err := filepath.EvalSymlinks(db.Root)
	if err != nil {
		return err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(dir) || info.Mode().Perm()&0077 != 0 {
		return errors.New("archiving requires an absolute path to a private state directory")
	}
	worktree, err := os.Stat(l.Path)
	if err != nil {
		return err
	}
	for parent := dir; ; {
		if os.SameFile(worktree, info) {
			return errors.New("archive storage must be outside the worktree")
		}
		next := filepath.Dir(parent)
		if next == parent {
			break
		}
		parent = next
		info, err = os.Stat(parent)
		if err != nil {
			return err
		}
	}
	file, err := os.Lstat(filepath.Join(dir, "fleet.db"))
	if err != nil {
		return err
	}
	if !file.Mode().IsRegular() {
		return errors.New("archiving requires a regular state database")
	}
	return nil
}

func (l Link) Register(tx *sql.Tx, run string) error {
	if l.Task == "" {
		return nil
	}
	_, err := tx.Exec("INSERT INTO transcript_runs(run_id,path,task) VALUES(?,?,?)", run, l.Path, l.Task)
	return err
}

func (l Link) Capture(db *store.DB, provider, session, path string) error {
	if l.Task == "" || path == "" {
		return nil
	}
	if err := l.checkStorage(db); err != nil {
		return err
	}
	data, err := read(provider, path)
	if err != nil || len(data) == 0 {
		return err
	}
	_, err = db.Exec(`INSERT INTO transcripts(path,task,provider,session,body) VALUES(?,?,?,?,?)
 ON CONFLICT(path,task,provider,session) DO UPDATE SET body=excluded.body,updated=CURRENT_TIMESTAMP
 WHERE length(excluded.body)>length(body) AND substr(excluded.body,1,length(body))=body`,
		l.Path, l.Task, provider, session, data)
	return err
}

func historyDir(provider string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch provider {
	case "claude":
		return filepath.Join(cmp.Or(os.Getenv("CLAUDE_CONFIG_DIR"), filepath.Join(home, ".claude")), "projects"), nil
	case "codex":
		return filepath.Join(cmp.Or(os.Getenv("CODEX_HOME"), filepath.Join(home, ".codex")), "sessions"), nil
	default:
		return "", errors.New("unsupported transcript provider")
	}
}

func read(provider, path string) ([]byte, error) {
	dir, err := historyDir(provider)
	if err != nil {
		return nil, err
	}
	name, err := filepath.Rel(dir, path)
	if err != nil || !filepath.IsAbs(path) || !filepath.IsLocal(name) || filepath.Ext(name) != ".jsonl" {
		return nil, errors.New("expected a JSONL file in the provider history directory")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer cleanup.Close(root)
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer cleanup.Close(f)
	return readJSONL(f)
}

func readJSONL(f *os.File) ([]byte, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("expected a regular transcript file")
	}
	const limit = 32 << 20
	if info.Size() > limit {
		return nil, errors.New("transcript exceeds 32 MiB")
	}
	data := make([]byte, info.Size())
	if _, err := io.ReadFull(f, data); err != nil {
		return nil, err
	}
	for line := range bytes.Lines(data) {
		if !utf8.Valid(line) || !json.Valid(line) {
			return nil, errors.New("expected complete UTF-8 JSONL records")
		}
	}
	return data, nil
}
