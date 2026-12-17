package provider

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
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

func TestTranscriptCaptureBoundaries(t *testing.T) {
	t.Setenv("JMUX_STATE_DIR", filepath.Join(t.TempDir(), "state"))
	t.Setenv("CODEX_HOME", t.TempDir())
	db, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("INSERT INTO runs(id,provider,state) VALUES('abc','codex','unconfirmed')"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO transcript_runs(run_id,path,task) VALUES('abc',?,'ticket')", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(os.Getenv("CODEX_HOME"), "sessions")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "rollout.jsonl")
	var data, want string
	for _, step := range []struct {
		name, source, reason string
		capture              bool
	}{
		{"SessionStart", "startup", "", false},
		{"UserPromptSubmit", "", "", false},
		{"PermissionRequest", "", "", false},
		{"PostToolUse", "", "", false},
		{"Stop", "", "", true},
		{"UserPromptSubmit", "", "", false},
		{"SessionEnd", "", "clear", true},
		{"SessionStart", "clear", "", true},
		{"SessionEnd", "", "other", true},
	} {
		data += "{}\n"
		if step.capture {
			want = data
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		input, err := json.Marshal(map[string]string{
			"session_id": "test", "hook_event_name": step.name, "transcript_path": path,
			"source": step.source, "reason": step.reason,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := Hook(db, "abc", bytes.NewReader(input)); err != nil {
			t.Fatal(err)
		}
		var got string
		if err := db.QueryRow("SELECT coalesce((SELECT body FROM transcripts),'')").Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s saved %q, want %q", step.name, got, want)
		}
	}
}

func TestMalformedTranscriptPathDoesNotLoseReply(t *testing.T) {
	t.Setenv("JMUX_STATE_DIR", t.TempDir())
	db, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("INSERT INTO runs(id,state) VALUES('abc','working')"); err != nil {
		t.Fatal(err)
	}
	input := `{"session_id":"test","hook_event_name":"Stop","transcript_path":{}}`
	if err := Hook(db, "abc", strings.NewReader(input)); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := db.QueryRow("SELECT state FROM runs WHERE id='abc'").Scan(&state); err != nil || state != "reply" {
		t.Fatalf("state %q, err %v", state, err)
	}
}
