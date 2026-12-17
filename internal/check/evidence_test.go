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

func TestWorkerChecks(t *testing.T) {
	t.Setenv("JMUX_STATE_DIR", t.TempDir())
	db, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	_, err = db.Exec(`INSERT INTO runs(id,path,command,started,changed,state,exit_code) VALUES
('first','/root','test',1,2,'failed',1),
('retry','/root','test',3,4,'exit 0',0),
('last','/root','lint',5,6,'exit 0',0),
('other','/root','test',7,8,'failed',1),
('elsewhere','/different','test',9,10,'failed',1);
INSERT INTO check_workers VALUES ('first','worker'), ('retry','worker'), ('last','worker'),
('other','unrelated'), ('elsewhere','worker');
INSERT INTO check_inputs VALUES ('retry','a','a'), ('last','a','b')`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := WorkerChecks(db, "/root", "worker")
	if err != nil || len(got) != 2 || got[0].ID != "last" || got[0].Status != "stale" || got[1].ID != "retry" {
		t.Fatal(got, err)
	}
	if got.verify("a") == nil || got.verify("") == nil || (WorkerResults{}).verify("a") == nil {
		t.Fatal("incomplete or changing inputs authorized review")
	}
	if got[1:].verify("a") != nil || got[1:].verify("b") == nil {
		t.Fatal("must compare the current checkout")
	}
}

func TestReviewAfterReproduction(t *testing.T) {
	results := WorkerResults{
		{Command: "go test ./...", Status: "exit 0", fingerprint: "fixed"},
		{Command: "go test -run TestRefund ./api", Status: "failed", fingerprint: "before"},
		{Command: "go vet ./...", Status: "exit 0", fingerprint: "before"},
	}
	if err := results.verify("fixed"); err != nil {
		t.Fatal(err)
	}
	for _, current := range []string{"before", "changed", ""} {
		if results.verify(current) == nil {
			t.Fatalf("no fresh passing checks on %q", current)
		}
	}
	for _, status := range []string{"failed", "timeout", "running", "overdue", "unknown", "interrupted", "stale"} {
		for _, fingerprint := range []string{"fixed", ""} {
			results[1].Status, results[1].fingerprint = status, fingerprint
			if results.verify("fixed") == nil {
				t.Fatalf("%s on %q authorized review", status, fingerprint)
			}
		}
	}
}
