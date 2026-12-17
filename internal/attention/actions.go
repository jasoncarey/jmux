package attention

import (
	"github.com/jasoncarey/jmux/internal/store"
	"github.com/jasoncarey/jmux/internal/tmux"
)

func mark(db *store.DB, r Run, ack bool) error {
	state, seen, dismissed := r.State, store.Now(), false
	switch {
	case state == "reply":
		state, seen = "idle", 0
	case ack && r.Command != "":
		dismissed = true
	case ack && state == "failed":
		state, seen = "idle", 0
	case ack:
		state, seen = "working", 0
	}
	_, err := db.Exec("UPDATE runs SET state=?,seen=?,dismissed=? WHERE id=? AND changed=?", state, seen, dismissed, r.ID, r.Changed)
	return err
}

func (s Snapshot) Jump(db *store.DB, client, session string) error {
	for _, r := range s.Runs {
		if !r.Pending() || session != "" && s.Panes[r.Pane].Name != session {
			continue
		}
		if err := tmux.Run("switch-client", "-c", client, "-t", r.Pane, ";", "select-pane", "-t", r.Pane); err != nil {
			return err
		}
		if err := mark(db, r, false); err != nil {
			return err
		}
		if r.Command != "" {
			return tmux.Run("display-message", "-c", client, "Check "+r.State+" · jmux log "+r.ID[:8])
		}
		return nil
	}
	if session != "" {
		return tmux.Run("switch-client", "-c", client, "-t", "="+session+":")
	}
	return tmux.Run("display-message", "-c", client, "jmux · nothing pending")
}

func (s Snapshot) Ack(db *store.DB, target string) error {
	for _, r := range s.Runs {
		if r.Pane == target && r.Pending() {
			return mark(db, r, true)
		}
	}
	return nil
}
