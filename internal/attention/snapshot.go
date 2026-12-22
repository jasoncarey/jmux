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
	const format = "#{pid}\t#{pane_id}\t#{pane_dead}\t#{session_attached}\t#{window_active}\t#{pane_active}\t" +
		"#{session_name}\t#{?@jmux_findings,1,0}\t#{session_id}\t#{window_index}\t#{pane_index}\t" +
		"#{pane_current_command}\t#{?automatic-rename,,#{window_name}}\t#{@jmux_role}\t#{session_created}\t#{session_path}"
	data, err := tmux.Output("list-panes", "-a", "-F", format)
	if err != nil {
		return s, err
	}
	server := ""
	for line := range strings.SplitSeq(data, "\n") {
		f := strings.SplitN(line, "\t", 16)
		if len(f) != 16 || f[2] != "0" {
			continue
		}
		server = f[0]
		windowIndex, _ := strconv.Atoi(f[9])
		index, _ := strconv.Atoi(f[10])
		active := f[4] == "1" && f[5] == "1"
		created, _ := strconv.ParseInt(f[14], 10, 64)
		s.Panes[f[1]] = Pane{
			Name: f[6], Path: f[15], Active: active, focused: f[3] != "0" && active, HasReview: f[7] == "1", Reviewer: f[13] == "reviewer",
			Created: created, Attached: f[3] != "0",
			Session: f[8], WindowIndex: windowIndex, Index: index, Command: f[11], WindowName: f[12],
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
		r.Reviewer = r.Reviewer || p.Reviewer
		s.Runs = append(s.Runs, r)
	}
	slices.SortStableFunc(s.Runs, Run.Compare)
	return s, nil
}

func serverRuns(db *store.DB, server string) ([]Run, error) {
	rows, err := db.Query(`SELECT id,pane,provider,pid,state,changed,seen,ifnull(command,''),ifnull(worker,''),ifnull(conversation,''),
 id IN (SELECT reviewer FROM delegations WHERE reviewer<>'')
 FROM runs LEFT JOIN check_workers ON run_id=id WHERE server=? AND dismissed=0`, server)
	if err != nil {
		return nil, err
	}
	defer cleanup.Close(rows)
	var runs []Run
	for rows.Next() {
		var r Run
		if err = rows.Scan(&r.ID, &r.Pane, &r.Provider, &r.pid, &r.State, &r.Changed, &r.Seen, &r.Command, &r.worker, &r.Conversation, &r.Reviewer); err != nil {
			return nil, err
		}
		runs = append(runs, r)
	}
	return runs, rows.Err()
}
