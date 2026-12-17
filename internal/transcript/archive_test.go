package transcript

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jasoncarey/jmux/internal/store"
)

func openArchive(t *testing.T, dir string) *store.DB {
	t.Helper()
	t.Setenv("JMUX_STATE_DIR", dir)
	db, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db
}

func TestArchivePreservesHistory(t *testing.T) {
	db := openArchive(t, filepath.Join(t.TempDir(), "private"))
	link := Link{Path: t.TempDir(), Task: "API-42"}
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	dir := filepath.Join(home, "sessions")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "rollout.jsonl")
	original := "{\"prompt\":\"hello\"}\n"
	full := original + "{\"answer\":\"hi\"}\n"
	for _, body := range []string{original, full, full, original, "", "{\"unrelated\":\"a longer replacement that must be ignored\"}\n"} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if err := link.Capture(db, "codex", "session", path); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(path, []byte(full+"{"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := link.Capture(db, "codex", "session", path); err == nil {
		t.Fatal("accepted incomplete record")
	}
	if err := os.Truncate(path, (32<<20)+1); err != nil {
		t.Fatal(err)
	}
	if err := link.Capture(db, "codex", "session", path); err == nil {
		t.Fatal("accepted oversized transcript")
	}
	var count int
	var got string
	if err := db.QueryRow("SELECT count(*),body FROM transcripts").Scan(&count, &got); err != nil {
		t.Fatal(err)
	}
	if count != 1 || got != full {
		t.Fatalf("got %d transcripts with body %q", count, got)
	}
}

func TestPrivateStorage(t *testing.T) {
	work := t.TempDir()
	link := Link{Path: work, Task: "API-42"}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(work, alias); err != nil {
		t.Fatal(err)
	}
	db := openArchive(t, filepath.Join(alias, "state"))
	if err := link.checkStorage(db); err == nil {
		t.Fatal("accepted storage in checkout")
	}
	shared := t.TempDir()
	if err := os.Chmod(shared, 0755); err != nil {
		t.Fatal(err)
	}
	if err := link.checkStorage(openArchive(t, shared)); err == nil {
		t.Fatal("accepted shared directory")
	}
}

func TestRejectUnsafeSources(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", home)
	dir := filepath.Join(home, "projects")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(home, "secret.jsonl")
	if err := os.WriteFile(outside, []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "escape.jsonl")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{outside, link, "relative.jsonl", filepath.Join(dir, "settings.json")} {
		if _, err := read("claude", path); err == nil {
			t.Errorf("accepted %q", path)
		}
	}
}
