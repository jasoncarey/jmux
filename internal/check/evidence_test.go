package check

import (
	"os"
	"testing"

	"github.com/jasoncarey/jmux/internal/store"
)

func TestLatestEvidence(t *testing.T) {
	t.Setenv("JMUX_STATE_DIR", t.TempDir())
	db, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	path := t.TempDir()
	now := store.Now()
	if _, err := db.Exec(`INSERT INTO runs(id, command, path, state, started, changed, pid) VALUES
('old', 'make verify', ?1, 'exit 0', ?2-20, ?2-18, 0),
('new', 'make verify', ?1, 'running', ?2-10, ?2-10, ?3),
('legacy', 'make test', ?1, 'exit 0', ?2-10, ?2-8, 0),
('edited', 'make lint', ?1, 'exit 0', ?2-5, ?2-4, 0)`, path, now, os.Getpid()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO check_limits VALUES('new',2);
INSERT INTO check_inputs VALUES('edited','before','after')`); err != nil {
		t.Fatal(err)
	}
	got, err := Latest(db, path, []string{"make verify", "make test", "make lint", "make check"})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"make verify": "overdue", "make test": "unknown", "make lint": "stale", "make check": "missing"} {
		if got[name].Status != want {
			t.Errorf("%s got %+v, want %s", name, got[name], want)
		}
	}
}
