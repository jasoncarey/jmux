package provider

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/jasoncarey/jmux/internal/cleanup"
	"github.com/jasoncarey/jmux/internal/diagnostic"
	"github.com/jasoncarey/jmux/internal/store"
	"github.com/jasoncarey/jmux/internal/transcript"
)

type event struct {
	Name       string          `json:"hook_event_name"`
	Session    string          `json:"session_id"`
	Agent      string          `json:"agent_id"`
	Turn       string          `json:"turn_id"`
	Tool       string          `json:"tool_use_id"`
	Source     string          `json:"source"`
	Reason     string          `json:"reason"`
	Message    json.RawMessage `json:"last_assistant_message"`
	Transcript json.RawMessage `json:"transcript_path"`
}

func (e event) tracked() bool {
	switch e.Name {
	case "PermissionRequest", "PostToolUse", "PostToolUseFailure":
		return true
	case "SubagentStop":
		return e.Agent != ""
	default:
		return e.Agent == ""
	}
}

func (e event) capturesTranscript() bool {
	return e.Name == "Stop" || e.Name == "SessionEnd" || e.Name == "SessionStart" && e.Source == "clear"
}

func (e event) updatePermissions(previous string) (string, bool) {
	pending := map[string]string{}
	if previous != "" {
		if err := json.Unmarshal([]byte(previous), &pending); err != nil || pending == nil {
			pending = map[string]string{"": previous}
		}
	}
	if e.Name == "PermissionRequest" {
		pending[e.Agent] = e.Tool
	} else {
		requested, ok := pending[e.Agent]
		if !ok || requested != "" && e.Tool != "" && requested != e.Tool {
			return previous, false
		}
		delete(pending, e.Agent)
	}
	if len(pending) == 0 {
		return "", true
	}
	data, _ := json.Marshal(pending)
	return string(data), true
}

func Hook(db *store.DB, id string, in io.Reader) error {
	var e event
	if err := json.NewDecoder(in).Decode(&e); err != nil {
		return err
	}
	if e.Session == "" || !e.tracked() {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer cleanup.Rollback(tx)
	var current turnState
	var session, provider string
	var archive transcript.Link
	err = tx.QueryRow(`SELECT state,ifnull(conversation,''),ifnull(turn,''),ifnull(tool,''),
 ifnull(provider,''),ifnull(a.path,''),ifnull(a.task,'')
 FROM runs LEFT JOIN transcript_runs a ON a.run_id=runs.id
 WHERE id=? AND command IS NULL`, id).Scan(&current.state, &session, &current.turn, &current.tool, &provider, &archive.Path, &archive.Task)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if session != "" && e.Session != session && !e.replacesSession() {
		return nil
	}

	if e.Name == "SessionEnd" && e.Reason != "clear" && e.Reason != "resume" {
		_, err = tx.Exec("DELETE FROM runs WHERE id=?", id)
	} else {
		next, ok := e.transition(current)
		if !ok {
			return nil
		}
		_, err = tx.Exec("UPDATE runs SET state=?,changed=?,seen=0,conversation=?,turn=?,tool=? WHERE id=?",
			next.state, store.Now(), e.Session, next.turn, next.tool, id)
	}
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	diagnostic.Record("hook.accepted", time.Time{}, nil, "event", e.Name)
	var path string
	if archive.Task != "" && e.capturesTranscript() && json.Unmarshal(e.Transcript, &path) == nil {
		if err := archive.Capture(db, provider, e.Session, path); err != nil {
			fmt.Fprintf(os.Stderr, "jmux: transcript: %q\n", err.Error())
		}
	}
	if os.Getenv("JMUX_PREVIEW_BIN") != "" {
		start := time.Now()
		if err := reviewReply(id, e); err != nil {
			diagnostic.Record("hook.review_reply", start, err, "event", e.Name)
		}
	}
	return nil
}

func (e event) replacesSession() bool {
	return e.Name == "SessionStart" && (e.Source == "clear" || e.Source == "resume")
}

type turnState struct {
	state, turn, tool string
}

func (e event) transition(current turnState) (turnState, bool) {
	next := turnState{turn: e.Turn, tool: e.Tool}
	switch e.Name {
	case "SessionStart":
		next.state = "idle"
		return next, current.state == "unconfirmed" || e.replacesSession()
	case "UserPromptSubmit":
		next.state = "working"
		return next, e.Turn == "" || e.Turn != current.turn
	case "SessionEnd":
		next.state = "unconfirmed"
		next.turn = ""
		return next, true
	}

	if current.state != "working" && current.state != "permission" {
		return current, false
	}
	if current.turn != "" && e.Turn != "" && current.turn != e.Turn {
		return current, false
	}
	if next.turn == "" {
		next.turn = current.turn
	}
	switch e.Name {
	case "PermissionRequest", "PostToolUse", "PostToolUseFailure", "SubagentStop":
		if current.state != "permission" {
			current.tool = ""
		}
		pending, changed := e.updatePermissions(current.tool)
		if !changed {
			return current, false
		}
		next.tool = pending
		next.state = "working"
		if pending != "" {
			next.state = "permission"
		}
	case "Stop":
		next.state = "reply"
	case "StopFailure":
		next.state = "failed"
	case "Interrupt":
		next.state = "interrupted"
	default:
		return current, false
	}
	return next, true
}

func HookConfig(provider string) string {
	events := []string{"SessionStart", "UserPromptSubmit", "PermissionRequest", "PostToolUse", "Stop", "Interrupt", "SessionEnd", "SubagentStop"}
	if provider == "claude" {
		events = append(events, "StopFailure", "PostToolUseFailure")
	}
	command := map[string]any{
		"type": "command", "timeout": 2,
		"command": `test -z "$JMUX_RUN" || "$JMUX_BIN" hook`,
	}
	group := map[string]any{"hooks": []any{command}}
	hooks := map[string]any{}
	for _, name := range events {
		hooks[name] = []any{group}
	}
	b, _ := json.MarshalIndent(map[string]any{"hooks": hooks}, "", "  ")
	return string(b)
}
