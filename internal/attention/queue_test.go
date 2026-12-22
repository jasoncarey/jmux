package attention

import "testing"

func TestConfirmedAgentBeforeUnusedPane(t *testing.T) {
	idle := Run{Provider: "claude", State: "idle", Changed: 2}
	waiting := Run{Provider: "codex", State: "unconfirmed", Changed: 1}
	if idle.Compare(waiting) >= 0 {
		t.Fatal("a pane without hooks masks the confirmed agent in the workspace picker")
	}
}

func TestCheckAlertWhileAssignedAgentWorks(t *testing.T) {
	s := Snapshot{Runs: []Run{
		{Command: "make test", State: "failed", worker: "assigned"},
		{Command: "make lint", State: "timeout", worker: "assigned"},
		{Command: "make build", State: "failed"},
		{ID: "assigned", State: "working"},
		{ID: "another", State: "working"},
	}}
	if got := s.Summary(); got != "1 need me · 2 check alerts" {
		t.Fatal(got)
	}
	s.Runs[3].State = "idle"
	if got := s.Summary(); got != "3 need me" {
		t.Fatal(got)
	}
}

func TestQueue(t *testing.T) {
	s := Snapshot{Runs: []Run{{State: "working"}, {State: "reply"}, {State: "failed"}, {State: "permission", Seen: 1}, {State: "exit 0"}}}
	if s.Summary() != "2 need me · 1 reply" {
		t.Fatal(s.Summary())
	}
	if s.Runs[3].Compare(s.Runs[1]) <= 0 {
		t.Fatal("visited permission blocks fresh replies")
	}
}
