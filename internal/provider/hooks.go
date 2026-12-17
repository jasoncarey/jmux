package provider

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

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
	defer tx.Rollback()
	var state, session, turn, tool, provider string
	var archive transcript.Link
	err = tx.QueryRow(`SELECT state,ifnull(conversation,''),ifnull(turn,''),ifnull(tool,''),
 ifnull(provider,''),ifnull(a.path,''),ifnull(a.task,'')
 FROM runs LEFT JOIN transcript_runs a ON a.run_id=runs.id
 WHERE id=? AND command IS NULL`, id).Scan(&state, &session, &turn, &tool, &provider, &archive.Path, &archive.Task)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	replacement := e.Name == "SessionStart" && (e.Source == "clear" || e.Source == "resume")
	if session != "" && e.Session != session && !replacement {
		return nil
	}
	commit := func() error {
		if err := tx.Commit(); err != nil {
			return err
		}
		var path string
		if archive.Task == "" || !e.capturesTranscript() || json.Unmarshal(e.Transcript, &path) != nil {
			return nil
		}
		if err := archive.Capture(db, provider, e.Session, path); err != nil {
			fmt.Fprintf(os.Stderr, "jmux: transcript: %q\n", err.Error())
		}
		return nil
	}
	switch e.Name {
	case "SessionStart":
		if state != "unconfirmed" && !replacement {
			return nil
		}
		state = "idle"
	case "UserPromptSubmit":
		if e.Turn != "" && e.Turn == turn {
			return nil
		}
		state = "working"
	case "SessionEnd":
		if e.Reason != "clear" && e.Reason != "resume" {
			if _, err = tx.Exec("DELETE FROM runs WHERE id=?", id); err != nil {
				return err
			}
			return commit()
		}
		state = "unconfirmed"
		e.Turn = ""
	default:
		if state != "working" && state != "permission" {
			return nil
		}
		if turn != "" && e.Turn != "" && turn != e.Turn {
			return nil
		}
		if e.Turn == "" {
			e.Turn = turn
		}
		switch e.Name {
		case "PermissionRequest", "PostToolUse", "PostToolUseFailure", "SubagentStop":
			if state != "permission" {
				tool = ""
			}
			next, changed := e.updatePermissions(tool)
			if !changed {
				return nil
			}
			e.Tool = next
			state = "working"
			if next != "" {
				state = "permission"
			}
		case "Stop":
			state = "reply"
		case "StopFailure":
			state = "failed"
		case "Interrupt":
			state = "interrupted"
		default:
			return nil
		}
	}
	_, err = tx.Exec("UPDATE runs SET state=?,changed=?,seen=0,conversation=?,turn=?,tool=? WHERE id=?", state, store.Now(), e.Session, e.Turn, e.Tool, id)
	if err != nil {
		return err
	}
	return commit()
}

func HookConfig(provider string) string {
	events := []string{"SessionStart", "UserPromptSubmit", "PermissionRequest", "PostToolUse", "Stop", "Interrupt", "SessionEnd", "SubagentStop"}
	if provider == "claude" {
		events = append(events, "StopFailure", "PostToolUseFailure")
	}
	hooks := map[string]any{}
	for _, name := range events {
		hooks[name] = []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "timeout": 2, "command": `test -z "$JMUX_RUN" || "$JMUX_BIN" hook`}}}}
	}
	b, _ := json.MarshalIndent(map[string]any{"hooks": hooks}, "", "  ")
	return string(b)
}
