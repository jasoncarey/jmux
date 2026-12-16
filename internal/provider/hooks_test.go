package provider

import (
	"strings"
	"testing"

	"github.com/jasoncarey/jmux/internal/store"
)

func TestLifecycle(t *testing.T) {
	t.Setenv("JMUX_STATE_DIR", t.TempDir())
	db, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec("INSERT INTO runs(id,state) VALUES('abc','unconfirmed')")
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct{ input, want string }{
		{`"hook_event_name":"SessionStart"`, "idle"},
		{`"hook_event_name":"UserPromptSubmit","turn_id":"a"`, "working"},
		{`"hook_event_name":"PermissionRequest","tool_use_id":"install"`, "permission"},
		{`"hook_event_name":"PostToolUse","tool_use_id":"different"`, "permission"},
		{`"hook_event_name":"PostToolUse","tool_use_id":"install"`, "working"},
		{`"hook_event_name":"PermissionRequest","agent_id":"child"`, "permission"},
		{`"hook_event_name":"PostToolUse"`, "permission"},
		{`"hook_event_name":"PostToolUse","agent_id":"other"`, "permission"},
		{`"hook_event_name":"PermissionRequest","agent_id":"second"`, "permission"},
		{`"hook_event_name":"PostToolUse","agent_id":"child","tool_use_id":"task"`, "permission"},
		{`"hook_event_name":"SubagentStop","agent_id":"second"`, "working"},
		{`"hook_event_name":"Stop","agent_id":"child"`, "working"},
		{`"hook_event_name":"Stop","turn_id":"old"`, "working"},
		{`"hook_event_name":"Stop","turn_id":"a"`, "reply"},
		{`"hook_event_name":"UserPromptSubmit","turn_id":"a"`, "reply"},
		{`"hook_event_name":"UserPromptSubmit","turn_id":"b"`, "working"},
		{`"hook_event_name":"Interrupt"`, "interrupted"},
		{`"hook_event_name":"UserPromptSubmit","turn_id":"c"`, "working"},
		{`"hook_event_name":"StopFailure"`, "failed"},
		{`"hook_event_name":"SessionEnd","reason":"clear"`, "unconfirmed"},
	} {
		if err := Hook(db, "abc", strings.NewReader(`{"session_id":"main",`+step.input+"}")); err != nil {
			t.Fatal(err)
		}
		var state string
		if err := db.QueryRow("SELECT state FROM runs WHERE id='abc'").Scan(&state); err != nil {
			t.Fatal(err)
		}
		if state != step.want {
			t.Fatalf("%s: got %s, want %s", step.input, state, step.want)
		}
	}
}
