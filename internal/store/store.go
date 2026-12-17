// Package store opens the local SQLite database and initializes its schema.
package store

import (
	"cmp"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "github.com/mattn/go-sqlite3"

	"github.com/jasoncarey/jmux/internal/cleanup"
)

type DB struct {
	*sql.DB
	Root string
}

func Now() float64 { return float64(time.Now().UnixMicro()) / 1e6 }

func NewID() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func StateDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	state := cmp.Or(os.Getenv("XDG_STATE_HOME"), filepath.Join(home, ".local/state"))
	return cmp.Or(os.Getenv("JMUX_STATE_DIR"), filepath.Join(state, "jmux")), nil
}

func Open() (*DB, error) {
	root, err := StateDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}

	u := url.URL{Scheme: "file", Path: filepath.Join(root, "fleet.db"), RawQuery: "_busy_timeout=1200&_txlock=immediate"}
	db, err := sql.Open("sqlite3", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS runs (
 id TEXT PRIMARY KEY, server TEXT, pane TEXT, pid INTEGER, provider TEXT,
 path TEXT, state TEXT, changed REAL, seen REAL DEFAULT 0,
 conversation TEXT, turn TEXT, tool TEXT, command TEXT, revision TEXT,
 started REAL, exit_code INTEGER, dismissed INTEGER DEFAULT 0);
CREATE TABLE IF NOT EXISTS check_inputs (
 run_id TEXT PRIMARY KEY, initial TEXT NOT NULL, final TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS check_workers (
 run_id TEXT PRIMARY KEY, worker TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS by_worker ON check_workers(worker);
CREATE TABLE IF NOT EXISTS delegations (
 path TEXT NOT NULL, task TEXT NOT NULL, worker TEXT UNIQUE NOT NULL,
 provider TEXT NOT NULL, auto_review INTEGER NOT NULL,
 reviewer TEXT NOT NULL DEFAULT '', review_state TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(path,task));
CREATE TABLE IF NOT EXISTS review_launches (
 worker TEXT PRIMARY KEY, token TEXT NOT NULL, started REAL NOT NULL);
CREATE TRIGGER IF NOT EXISTS remember_review_reply AFTER UPDATE OF state ON runs
 WHEN NEW.state='reply' AND NEW.command IS NULL
 BEGIN UPDATE delegations SET review_state='replied' WHERE reviewer=NEW.id; END;
CREATE TABLE IF NOT EXISTS task_notes (
 path TEXT NOT NULL, task TEXT NOT NULL, version INTEGER NOT NULL,
 kind TEXT NOT NULL, body TEXT NOT NULL, created TEXT DEFAULT CURRENT_TIMESTAMP,
 PRIMARY KEY(path,task,version));
CREATE TABLE IF NOT EXISTS transcript_runs (
 run_id TEXT PRIMARY KEY, path TEXT NOT NULL, task TEXT NOT NULL);
CREATE TRIGGER IF NOT EXISTS forget_transcript_run AFTER DELETE ON runs
 BEGIN DELETE FROM transcript_runs WHERE run_id=OLD.id; END;
CREATE TABLE IF NOT EXISTS transcripts (
 id INTEGER PRIMARY KEY, path TEXT NOT NULL, task TEXT NOT NULL,
 provider TEXT NOT NULL, session TEXT NOT NULL, body BLOB NOT NULL,
 updated TEXT DEFAULT CURRENT_TIMESTAMP, UNIQUE(path,task,provider,session));
CREATE TABLE IF NOT EXISTS check_limits (
 run_id TEXT PRIMARY KEY, seconds INTEGER NOT NULL)`)
	if err != nil {
		cleanup.Close(db)
		return nil, err
	}
	return &DB{db, root}, nil
}
