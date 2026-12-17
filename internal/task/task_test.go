package task

import (
	"strings"
	"testing"

	"github.com/jasoncarey/jmux/internal/cleanup"
	"github.com/jasoncarey/jmux/internal/store"
)

func TestRead(t *testing.T) {
	for _, body := range []string{" \t\n", "broken\xff", "bad\x1b[1m", strings.Repeat("x", 1<<20+1)} {
		if _, err := read(strings.NewReader(body)); err == nil {
			t.Error("invalid note accepted")
		}
	}
	body, err := read(strings.NewReader("first\r\n    code\r\n"))
	if err != nil || body != "first\n    code" {
		t.Fatalf("%q: %v", body, err)
	}
}

func TestSummaries(t *testing.T) {
	t.Setenv("JMUX_STATE_DIR", t.TempDir())
	db, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup.Close(db)
	for _, id := range []string{"API-1", "API-2"} {
		if err := Create(db, "/one", id, "first"); err != nil {
			t.Fatal(err)
		}
	}
	if err := Create(db, "/one", "API-1", "duplicate"); err == nil {
		t.Fatal("replaced a ticket")
	}
	if err := save(db, "/one", "API-1", 2, "ticket", "# Updated\nnotes"); err != nil {
		t.Fatal(err)
	}
	if err := save(db, "/one", "API-1", 3, "handoff", "ready"); err != nil {
		t.Fatal(err)
	}
	if err := Create(db, "/two", "API-1", "elsewhere"); err != nil {
		t.Fatal(err)
	}
	got, err := Summaries(db, "/one")
	if err != nil || len(got) != 2 || got[0] != (Summary{"API-1", "Updated", "ready"}) || got[1].ID != "API-2" {
		t.Fatal(got, err)
	}
}

func TestDelegationReviewClaim(t *testing.T) {
	t.Setenv("JMUX_STATE_DIR", t.TempDir())
	db, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup.Close(db)
	if err := Create(db, "/api", "task-1", "Refunds"); err != nil {
		t.Fatal(err)
	}
	register := func(assignment, run, provider string) error {
		t.Helper()
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup.Rollback(tx)
		if err := RegisterAgent(tx, "/api", run, provider, assignment); err != nil {
			return err
		}
		return tx.Commit()
	}
	if err := register("auto:task-1", "worker", "claude"); err != nil {
		t.Fatal(err)
	}
	if err := claimReview(db, "wrong", "first"); err == nil {
		t.Fatal("unrelated worker claimed review")
	}
	if err := claimReview(db, "worker", "first"); err != nil {
		t.Fatal(err)
	}
	if err := claimReview(db, "worker", "second"); err == nil {
		t.Fatal("duplicate launch")
	}
	if _, err := db.Exec("UPDATE review_launches SET started=0"); err != nil {
		t.Fatal(err)
	}
	stale, err := Delegations(db, "/api")
	if err != nil || stale["task-1"].ReviewState != "launch failed" {
		t.Fatal(stale, err)
	}
	if err := claimReview(db, "worker", "second"); err != nil {
		t.Fatal(err)
	}
	if err := releaseReview(db, "worker", "first"); err != nil {
		t.Fatal(err)
	}
	if register("auto-review:task-1:first", "late", "codex") == nil {
		t.Fatal("expired launch stole the new claim")
	}
	if err := register("auto-review:task-1:second", "other", "codex"); err != nil {
		t.Fatal(err)
	}
	if err := claimReview(db, "worker", "third"); err == nil {
		t.Fatal("registered reviewer allowed a duplicate launch")
	}
	d, err := Delegations(db, "/api")
	if err != nil || d["task-1"].Reviewer != "other" || d["task-1"].Worker != "worker" || d["task-1"].AutoReview {
		t.Fatal(d, err)
	}
}

func TestRetryLegacyReview(t *testing.T) {
	t.Setenv("JMUX_STATE_DIR", t.TempDir())
	db, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup.Close(db)
	for _, state := range []string{"starting", "launch failed", ""} {
		worker := store.NewID()
		_, err := db.Exec(`INSERT INTO delegations(path,task,worker,provider,auto_review,review_state)
 VALUES('/api',?,?,'claude',0,?)`, worker, worker, state)
		if err != nil {
			t.Fatal(err)
		}
		err = claimReview(db, worker, store.NewID())
		if (err == nil) != (state != "") {
			t.Fatalf("claim for state %q returned %v", state, err)
		}
	}
}
