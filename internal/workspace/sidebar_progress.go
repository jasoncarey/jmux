package workspace

import (
	"cmp"

	"github.com/jasoncarey/jmux/internal/task"
)

func (n sideNode) agentState(id string) string {
	for _, run := range n.runs {
		if run.ID == id && id != "" {
			return run.State
		}
	}
	return ""
}

func (n *sideNode) setProgress(d task.Delegation) {
	n.job = d
	n.detail = ""
	worker, reviewer := n.agentState(d.Worker), n.agentState(d.Reviewer)
	for _, state := range []string{worker, reviewer} {
		switch state {
		case "failed", "permission", "interrupted":
			n.detail, n.color = state, stateColor(state)
			return
		}
	}
	blocked := false
	for _, c := range d.Checks {
		if d.Checks.Earlier(c) {
			continue
		}
		switch c.Status {
		case "exit 0":
		case "running":
			n.detail, n.color = "checking", cyan
			return
		default:
			blocked = true
		}
	}
	switch {
	case d.ReviewState == "starting":
		n.detail, n.color = "starting", blue
	case d.ReviewState == "launch failed":
		n.detail, n.color = "retry", gold
	case reviewer == "working":
		n.detail, n.color = "reviewing", cyan
	case worker == "working" && (blocked || d.AutoReview || d.ReviewState == ""):
		n.detail, n.color = "working", cyan
	case blocked || d.AutoReview && d.ReviewState != "":
		n.detail, n.color = "blocked", gold
	case reviewer == "reply" || d.ReviewState == "replied":
		n.detail, n.color = "feedback", purple
	case d.ReviewState != "":
		n.detail, n.color = "requested", blue
	case worker == "reply":
		n.detail, n.color = worker, stateColor(worker)
	case n.note.Handoff != "":
		n.detail, n.color = "handoff", gold
	case len(d.Checks) != 0:
		n.detail, n.color = "exit 0", blue
	}
}

func (n sideNode) taskPanel() []string {
	t, d := n.note, n.job
	rows := []string{t.ID, "", t.Title, ""}
	if d.Worker != "" {
		rows = append(rows, providerName(d.Provider)+" · "+cmp.Or(n.agentState(d.Worker), "offline"))
		review := "Manual review"
		if d.AutoReview {
			review = "Awaiting checked handoff"
		}
		if d.ReviewState != "" {
			review = "Review · " + d.ReviewState
			if d.ReviewState == "launch failed" {
				review = "Review launch failed · retry handoff with --review"
			} else if d.AutoReview && d.ReviewState != "starting" {
				review = "Blocked · " + d.ReviewState
			}
		}
		if d.Reviewer != "" {
			name := providerName(otherAgent(d.Provider))
			state := cmp.Or(n.agentState(d.Reviewer), "offline")
			review = name + " · " + state
			if d.ReviewState == "replied" && (state == "offline" || state == "idle") {
				review = name + " replied · " + state
			} else if state == "reply" {
				review = name + " replied · inspect feedback"
			}
		}
		rows = append(rows, review, "")
		if len(d.Checks) == 0 {
			rows = append(rows, "No recorded checks")
		} else {
			rows = append(rows, "Recorded checks")
			for _, c := range d.Checks {
				status := c.Status
				if d.Checks.Earlier(c) {
					status = "Earlier · " + status
				}
				rows = append(rows, status+" · "+c.Command, "  jmux log "+c.ID[:min(8, len(c.ID))])
			}
		}
		rows = append(rows, "")
	}
	return append(rows, "Latest handoff", "", t.Handoff)
}
