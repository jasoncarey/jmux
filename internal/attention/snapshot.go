package attention

import (
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/jasoncarey/jmux/internal/check"
	"github.com/jasoncarey/jmux/internal/cleanup"
	"github.com/jasoncarey/jmux/internal/store"
	"github.com/jasoncarey/jmux/internal/tmux"
)

func Read(db *store.DB) (Snapshot, error) {
	return snapshot(db, true)
}

func Peek(db *store.DB) (Snapshot, error) {
	return snapshot(db, false)
}

func snapshot(db *store.DB, update bool) (Snapshot, error) {
	s := Snapshot{Panes: map[string]Pane{}}
	data, err := tmux.Output("list-panes", "-a", "-F", "#{pid}\t#{pane_id}\t#{pane_dead}\t#{session_attached}\t#{window_active}\t#{pane_active}\t#{session_name}\t#{session_id}\t#{session_created}\t#{@jmux_role}\t#{session_path}")
	if err != nil {
		return s, err
	}
	server := ""
	for line := range strings.SplitSeq(data, "\n") {
		f := strings.SplitN(line, "\t", 11)
		if len(f) != 11 || f[2] != "0" {
			continue
		}
		server = f[0]
		created, _ := strconv.ParseInt(f[8], 10, 64)
		s.Panes[f[1]] = Pane{
			Name: f[6], Path: f[10], Session: f[7], Created: created, Reviewer: f[9] == "reviewer", Question: f[9] == "question",
			Attached: f[3] != "0", focused: f[3] != "0" && f[4] == "1" && f[5] == "1",
		}
	}
	runs, err := serverRuns(db, server)
	if err != nil {
		return s, err
	}
	for _, r := range runs {
		p, ok := s.Panes[r.Pane]
		if r.Command == "" && (!ok || syscall.Kill(r.pid, 0) == syscall.ESRCH) {
			if !update {
				continue
			}
			if _, err = db.Exec("DELETE FROM runs WHERE id=? AND changed=?", r.ID, r.Changed); err != nil {
				return s, err
			}
			continue
		}
		if !ok {
			continue
		}
		if update && r.State == "running" {
			r.State, err = check.RefreshRunning(db, r.ID, r.pid)
			if err != nil {
				return s, err
			}
		}
		if update && r.State == "reply" && p.focused {
			if err = mark(db, r, true); err != nil {
				return s, err
			}
			r.State = "idle"
		}
		if update && r.State == "permission" && store.Now()-r.Changed < 1 {
			r.State = "working"
		}
		r.Reviewer = p.Reviewer
		s.Runs = append(s.Runs, r)
	}
	slices.SortStableFunc(s.Runs, Run.Compare)
	return s, nil
}

func serverRuns(db *store.DB, server string) ([]Run, error) {
	rows, err := db.Query(`SELECT id,pane,provider,pid,state,changed,seen,ifnull(command,''),ifnull(conversation,'') FROM runs WHERE server=? AND dismissed=0`, server)
	if err != nil {
		return nil, err
	}
	defer cleanup.Close(rows)
	var runs []Run
	for rows.Next() {
		var r Run
		if err = rows.Scan(&r.ID, &r.Pane, &r.Provider, &r.pid, &r.State, &r.Changed, &r.Seen, &r.Command, &r.Conversation); err != nil {
			return nil, err
		}
		runs = append(runs, r)
	}
	return runs, rows.Err()
}
