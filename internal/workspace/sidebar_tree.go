package workspace

import (
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jasoncarey/jmux/internal/attention"
	"github.com/jasoncarey/jmux/internal/store"
	"github.com/jasoncarey/jmux/internal/task"
)

type sideNode struct {
	item
	windowPane                                        string
	key, parent, sessionID, pane, label, detail, mark string
	color                                             shade
	note                                              task.Summary
	job                                               task.Delegation
	current                                           bool
}

func (n sideNode) folder() bool     { return n.parent == "" }
func (n sideNode) leaf() bool       { return n.pane != "" || n.note.ID != "" }
func (n sideNode) sessionRow() bool { return !n.folder() && !n.leaf() && n.windowPane == "" }

type sideData struct {
	active     string
	trees      map[string]item
	sessions   map[string]string
	discovered time.Time
	nodes      []sideNode
	summary    string
	err        error
}

func loadSide(db *store.DB, origin, side string, old sideData) sideData {
	s, err := attention.Peek(db)
	if err != nil {
		return sideData{err: err}
	}
	d := sideData{summary: s.Summary(), trees: old.trees, discovered: old.discovered, sessions: map[string]string{}}
	for _, p := range s.Panes {
		d.sessions[p.Session] = p.Path
	}
	if time.Since(d.discovered) > time.Minute || !maps.Equal(d.sessions, old.sessions) {
		d.trees, err = discover(s, origin)
		if err != nil {
			return sideData{err: err}
		}
		d.discovered = time.Now()
	}
	items := combine(s, d.trees)
	notes := map[string][]task.Summary{}
	jobs := map[string]map[string]task.Delegation{}
	for _, i := range items {
		if _, ok := notes[i.path]; ok || i.root == "" || i.session == "" {
			continue
		}
		notes[i.path], err = task.Summaries(db, i.path)
		if err != nil {
			return sideData{err: err}
		}
		if len(notes[i.path]) > 0 {
			jobs[i.path], err = task.Delegations(db, i.path)
			if err != nil {
				return sideData{err: err}
			}
		}
	}
	d.nodes = sideTree(items, s, notes, side)
	if isController(side) {
		_, d.active, err = sidebarTarget(side)
		if err != nil {
			return sideData{err: err}
		}
	}
	for i, n := range d.nodes {
		if d.active != "" && n.sessionRow() {
			d.nodes[i].current = n.sessionID == s.Panes[d.active].Session
		}
		if job, ok := jobs[n.path][n.note.ID]; ok {
			d.nodes[i].setProgress(job)
		}
	}
	return d
}

func sideTree(items []item, s attention.Snapshot, notes map[string][]task.Summary, side string) []sideNode {
	slices.SortFunc(items, func(a, b item) int {
		return cmp.Or(strings.Compare(a.root, b.root), strings.Compare(a.path, b.path), strings.Compare(a.name, b.name))
	})
	var nodes []sideNode
	var previous string
	for _, i := range items {
		if i.session == "" {
			continue
		}
		folder := "repo:" + i.root
		if len(nodes) == 0 || i.root != previous {
			previous = i.root
			label := "Sessions"
			if i.root != "" {
				label = filepath.Base(i.root)
			}
			nodes = append(nodes, sideNode{item: i, key: folder, label: label, color: blue})
		}
		ids := []string{}
		sessionID := ""
		for id, p := range s.Panes {
			if p.Name == i.session {
				sessionID = p.Session
				if id != side {
					ids = append(ids, id)
				}
			}
		}
		slices.SortFunc(ids, func(a, b string) int {
			x, y := s.Panes[a], s.Panes[b]
			return cmp.Or(cmp.Compare(x.WindowIndex, y.WindowIndex), cmp.Compare(x.Index, y.Index))
		})
		key := "session:" + sessionID
		label, detail := i.session, i.branch
		if i.root != "" && label == baseSessionName(i.root, i.path) {
			label, detail = i.branch, ""
		}
		mark, color, detail := sessionBadge(i, detail)
		n := sideNode{item: i, key: key, parent: folder, label: label, detail: detail, sessionID: sessionID, mark: mark, color: color, current: i.session == s.Panes[side].Name && sessionID != ""}
		nodes = append(nodes, n)
		nodes = n.appendWindows(nodes, ids, s.Panes, isController(side))
		for _, note := range notes[i.path] {
			child := n
			child.key, child.parent, child.note = key+"\t"+note.ID, key, note
			child.mark, child.color, child.current = "◇", purple, false
			child.label, child.detail = note.ID, note.Title
			nodes = append(nodes, child)
		}
	}
	return nodes
}

func (n sideNode) appendWindows(nodes []sideNode, ids []string, panes map[string]attention.Pane, group bool) []sideNode {
	for len(ids) > 0 {
		p := panes[ids[0]]
		end := 1
		for end < len(ids) && panes[ids[end]].WindowIndex == p.WindowIndex {
			end++
		}
		parent := n
		if group && end > 1 {
			parent.key = fmt.Sprintf("window:%s:%d", n.sessionID, p.WindowIndex)
			parent.parent, parent.windowPane = n.key, ids[0]
			parent.label, parent.detail = cmp.Or(p.WindowName, "Window"), fmt.Sprint(p.WindowIndex)
			parent.mark, parent.color, parent.current = "▥", blue, false
			for _, id := range ids[:end] {
				if panes[id].Active {
					parent.windowPane, parent.current = id, true
				}
			}
			nodes = append(nodes, parent)
		}
		for _, id := range ids[:end] {
			first := len(nodes)
			pane := panes[id]
			if group {
				pane.WindowName = ""
			}
			nodes = parent.appendPane(nodes, id, pane)
			if group && end == 1 && p.WindowName != "" && nodes[first].mark != "✳" {
				nodes[first].label, nodes[first].detail = p.WindowName, p.Command
			}
		}
		ids = ids[end:]
	}
	return nodes
}

func agentLabel(state string) string {
	switch state {
	case "permission":
		return "approval"
	case "reply":
		return "unread"
	}
	return state
}

func sessionBadge(i item, branch string) (string, shade, string) {
	for _, r := range i.runs {
		if r.Command == "" && (r.Pending() || r.State == "working") {
			mark, color := stateDot(r.State)
			switch r.State {
			case "working":
				mark = "◌"
			case "reply":
				mark = "◆"
			}
			return mark, color, agentLabel(r.State)
		}
	}
	for _, r := range i.runs {
		if r.Command != "" && r.Pending() {
			return "×", red, "check fail"
		}
		if r.State == "running" {
			return "◌", cyan, "checking"
		}
	}
	return "●", muted, branch
}

func (n sideNode) paneRuns(id string) (agent attention.Run, checkState string) {
	for _, r := range n.runs {
		if r.Pane != id {
			continue
		}
		if r.Command == "" {
			if agent.Provider == "" {
				agent = r
			}
		} else if checkState == "" && (r.Pending() || r.State == "running") {
			checkState = r.State
		}
	}
	return agent, checkState
}

func (n sideNode) appendPane(nodes []sideNode, id string, p attention.Pane) []sideNode {
	child := n
	child.windowPane = ""
	child.key, child.parent, child.pane = "pane:"+id, n.key, id
	child.mark, child.color = "›", muted
	child.label, child.detail = cmp.Or(p.Command, "shell"), fmt.Sprintf("%d.%d", p.WindowIndex, p.Index)
	if p.WindowName != "" {
		child.detail = p.WindowName + " " + child.detail
	}
	if p.Command == "nvim" {
		child.mark, child.color = "◆", blue
	}
	agent, checkState := n.paneRuns(id)
	if agent.Provider != "" {
		child.mark, child.color = "✳", stateColor(agent.State)
		child.label, child.detail = providerName(agent.Provider), agentLabel(agent.StateLabel())
		if agent.State == "idle" || agent.State == "unconfirmed" {
			child.color = map[string]shade{"claude": gold, "codex": cyan}[agent.Provider]
		}
	}
	child.current = p.Active
	nodes = append(nodes, child)
	if checkState != "" {
		child.key, child.label, child.detail = "check:"+id, "Check", checkState
		child.mark, child.color = "×", stateColor(checkState)
		if checkState == "running" {
			child.mark = "◌"
		}
		nodes = append(nodes, child)
	}
	return nodes
}

func (n sideNode) searchRank(q string) int {
	if strings.EqualFold(n.label, q) {
		return 0
	}
	if strings.Contains(strings.ToLower(n.label), q) {
		return 1
	}
	for _, field := range []string{n.label, n.detail, n.note.Title, n.name, n.branch, n.root} {
		if matches(q, field) {
			return 2
		}
	}
	return -1
}

func (m *sideModel) filter(key string) {
	m.rows = nil
	m.index = 0
	if m.query != "" {
		var byRank [3][]sideNode
		q := strings.ToLower(m.query)
		for _, n := range m.data.nodes {
			if n.folder() {
				continue
			}
			if rank := n.searchRank(q); rank >= 0 {
				byRank[rank] = append(byRank[rank], n)
			}
		}
		m.rows = slices.Concat(byRank[:]...)
	} else {
		hidden := map[string]bool{}
		for _, n := range m.data.nodes {
			hidden[n.key] = hidden[n.parent] || m.fold[n.key]
			if !hidden[n.parent] {
				m.rows = append(m.rows, n)
			}
		}
	}
	for idx, n := range m.rows {
		if key == n.key || key == "" && n.current && n.sessionRow() {
			m.index = idx
			break
		}
	}
}

func (m *sideModel) current() sideNode {
	if len(m.rows) == 0 {
		return sideNode{}
	}
	return m.rows[m.index]
}

func (m *sideModel) foldNode(left bool) {
	n := m.current()
	if n.key == "" {
		return
	}
	if left && (n.leaf() || m.fold[n.key]) {
		m.filter(n.parent)
		return
	}
	if !left && !m.fold[n.key] && m.index+1 < len(m.rows) && m.rows[m.index+1].parent == n.key {
		m.index++
		return
	}
	m.fold[n.key] = left
	m.filter(n.key)
}
