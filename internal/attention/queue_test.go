package attention

import "testing"

func TestQueue(t *testing.T) {
	s := Snapshot{Runs: []Run{{State: "working"}, {State: "reply"}, {State: "failed"}, {State: "permission", Seen: 1}, {State: "exit 0"}}}
	if s.Summary() != "2 need me · 1 reply" {
		t.Fatal(s.Summary())
	}
	if s.Runs[3].Compare(s.Runs[1]) <= 0 {
		t.Fatal("visited permission blocks fresh replies")
	}
}
func TestConfirmedAgentBeforeUnusedPane(t *testing.T) {
	idle := Run{Provider: "claude", State: "idle", Changed: 2}
	waiting := Run{Provider: "codex", State: "unconfirmed", Changed: 1}
	if idle.Compare(waiting) >= 0 {
		t.Fatal("a pane without hooks masks the confirmed agent in the workspace picker")
	}
}
