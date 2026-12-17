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
