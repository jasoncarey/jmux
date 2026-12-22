// Package attention orders pending runs across live tmux panes and handles jumps and dismissals.
package attention

import (
	"cmp"
	"fmt"
	"strings"
)

type Pane struct {
	Name, Path                   string
	Session, WindowName, Command string
	Index, WindowIndex           int
	Created                      int64
	Attached                     bool
	Active                       bool
	focused                      bool
	HasReview                    bool
	Reviewer                     bool
}

type Run struct {
	ID, Pane, Provider, State, Command string
	Conversation                       string
	Reviewer                           bool
	worker                             string
	pid                                int
	Changed, Seen                      float64
}

func (r Run) rank() int {
	switch r.State {
	case "permission", "failed", "timeout":
		if r.Seen != 0 {
			return 2
		}
		return 0
	case "reply":
		return 1
	case "working", "running":
		return 3
	case "idle", "interrupted":
		return 4
	}
	return 5
}

func (r Run) stamp() float64 {
	if r.Seen != 0 {
		return r.Seen
	}
	return r.Changed
}

func (r Run) Pending() bool {
	return r.rank() < 3
}

func (r Run) ComparePriority(other Run) int {
	return cmp.Compare(r.rank(), other.rank())
}

func (r Run) Compare(other Run) int {
	return cmp.Or(r.ComparePriority(other), cmp.Compare(r.stamp(), other.stamp()))
}

// WaitingForFirstHook includes restored Codex runs with a prefilled conversation ID.
func (r Run) WaitingForFirstHook() bool {
	return r.Provider == "codex" && r.State == "unconfirmed"
}

func (r Run) StateLabel() string {
	if r.WaitingForFirstHook() {
		return "no hook yet"
	}
	return r.State
}

func (r Run) Detail() string {
	name := r.Provider
	switch name {
	case "claude":
		name = "Claude"
	case "codex":
		name = "Codex"
	}
	return name + " " + r.StateLabel()
}

type Snapshot struct {
	Panes map[string]Pane
	Runs  []Run
}

func (s Snapshot) Summary() string {
	working := map[string]bool{}
	for _, r := range s.Runs {
		if r.State == "working" && r.ID != "" {
			working[r.ID] = true
		}
	}
	actions, replies, checks := 0, 0, 0
	for _, r := range s.Runs {
		if r.State == "reply" {
			replies++
		} else if r.Pending() && working[r.worker] {
			checks++
		} else if r.Pending() {
			actions++
		}
	}
	var parts []string
	if actions > 0 {
		parts = append(parts, fmt.Sprintf("%d need me", actions))
	}
	if replies > 0 {
		suffix := "replies"
		if replies == 1 {
			suffix = "reply"
		}
		parts = append(parts, fmt.Sprintf("%d %s", replies, suffix))
	}
	if checks == 1 {
		parts = append(parts, "1 check alert")
	} else if checks > 1 {
		parts = append(parts, fmt.Sprintf("%d check alerts", checks))
	}
	return strings.Join(parts, " · ")
}
