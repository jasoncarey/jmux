package workspace

import (
	"cmp"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jasoncarey/jmux/internal/attention"
	"github.com/jasoncarey/jmux/internal/command"
)

func (d *dashboard) loadProjects(keep string) {
	paths, err := pinnedPaths()
	if err != nil {
		d.notice = err.Error()
	}
	d.pins = paths
	d.trees = worktrees(paths)
	if tree := d.trees[keep]; tree.root != keep {
		delete(d.folded, tree.root)
	}
	d.filter(keep)
}

func (d *dashboard) addProjects() {
	// A linked checkout can be pinned separately. Keep the first pin's
	// position, but only show the repository and each branch once.
	children := make(map[string][]dashboardRow)
	for _, tree := range d.trees {
		if tree.root != tree.path {
			children[tree.root] = append(children[tree.root], dashboardRow{
				key: tree.path, path: tree.path, title: tree.branch, parent: tree.root,
			})
		}
	}
	seen := make(map[string]bool)
	for _, pin := range d.pins {
		root := cmp.Or(d.trees[pin].root, pin)
		if seen[root] {
			continue
		}
		seen[root] = true
		trees := children[root]
		parent := dashboardRow{
			key: root, path: root, title: filepath.Base(root),
			branch: d.trees[root].branch, hasChildren: len(trees) > 0,
		}
		if !d.matches(parent) {
			trees = slices.DeleteFunc(trees, func(row dashboardRow) bool { return !d.matches(row) })
			if len(trees) == 0 {
				continue
			}
			// Show the parent for context, but select the matching branch.
			if len(d.rows) == 0 {
				d.index = 1
			}
		}
		d.rows = append(d.rows, parent)
		if d.folded[root] && d.query == "" {
			continue
		}
		slices.SortFunc(trees, func(a, b dashboardRow) int {
			return cmp.Or(strings.Compare(a.title, b.title), strings.Compare(a.path, b.path))
		})
		d.rows = append(d.rows, trees...)
	}
}

func (d *dashboard) foldProject(key string) {
	row := d.current()
	if row.parent != "" && key != "space" {
		if key == "left" {
			d.filter(row.parent)
		}
		return
	}
	if (!row.hasChildren && row.parent == "") || d.query != "" {
		return
	}
	root := cmp.Or(row.parent, row.path)
	if d.folded == nil {
		d.folded = make(map[string]bool)
	}
	d.folded[root] = key == "left" || key == "space" && !d.folded[root]
	d.filter(root)
}

func (d *dashboard) projectAgent(path string) attention.Run {
	session := projectSession(d.live, path)
	if session == "" {
		return attention.Run{}
	}
	var reviewer attention.Run
	for _, run := range d.live.Runs {
		if run.Command != "" || run.Conversation == "" || d.live.Panes[run.Pane].Session != session {
			continue
		}
		if !run.Reviewer {
			return run
		}
		reviewer = run
	}
	return reviewer
}

func (d *dashboard) inProject(dir string) bool {
	path := canonical(dir)
	return path == d.project || d.trees[path].root == d.project
}

// Bind the action to the displayed session even if the live list changes
// while the user is confirming a deletion.
func (d *dashboard) projectTarget() sideNode {
	row := d.current()
	pane := projectPane(d.live, row.path)
	target := item{path: row.path, session: pane.Name, root: row.parent, branch: row.title}
	return sideNode{item: target, sessionID: pane.Session}
}

func (d *dashboard) closeProject(target sideNode, remove bool) {
	if remove {
		tree := worktrees([]string{target.root})[target.path]
		if !tree.linked() || tree.root != target.root || tree.branch != target.branch {
			d.notice = "Worktree changed · refresh and retry"
			return
		}
	}
	if err := target.closeChecked(d.client, remove); err != nil {
		d.notice = err.Error()
		return
	}
	if remove {
		if slices.Contains(d.pins, target.path) {
			if err := updatePin(target.path, true); err != nil {
				d.notice = err.Error()
			}
		}
		d.query = ""
		d.loadProjects(target.root)
	}
	live, err := attention.Peek(d.db)
	if err != nil {
		d.notice = err.Error()
		return
	}
	d.live = live
}

func (d *dashboard) editProject() {
	path := d.current().path
	if !d.removing {
		input := strings.TrimSpace(d.input)
		if input == "" || strings.ContainsAny(input, "#\r\n") {
			d.notice = "Enter a Git worktree path without #"
			return
		}
		if strings.HasPrefix(input, "~/") {
			input = filepath.Join(os.Getenv("HOME"), input[2:])
		}
		root, err := command.Output("git", "-C", input, "rev-parse", "--show-toplevel")
		if err != nil || root == "" {
			d.notice = "Enter a Git worktree path"
			return
		}
		path = canonical(root)
	}
	if err := updatePin(path, d.removing); err != nil {
		d.notice = err.Error()
		return
	}
	d.adding, d.removing = false, false
	d.query, d.input = "", ""
	d.loadProjects(path)
}

func updatePin(path string, remove bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if path == "" || (!remove && (!filepath.IsAbs(path) || pinPath(home, path) != path || strings.ContainsAny(path, "\r\n"))) {
		return errors.New("path cannot be stored in the pins file")
	}
	name := pinsLocation(home)
	if info, err := os.Lstat(name); err == nil && info.Mode()&os.ModeSymlink != 0 {
		name, err = filepath.EvalSymlinks(name)
		if err != nil {
			return err
		}
	}
	mode := os.FileMode(0600)
	if info, err := os.Stat(name); err == nil {
		if !info.Mode().IsRegular() {
			return errors.New("pins path must be a regular file")
		}
		mode = info.Mode().Perm()
	}
	data, err := os.ReadFile(name)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	var out strings.Builder
	for line := range strings.SplitAfterSeq(string(data), "\n") {
		if pinPath(home, line) == path {
			if !remove {
				return nil
			}
			continue
		}
		out.WriteString(line)
	}
	if !remove {
		if len(data) > 0 && data[len(data)-1] != '\n' {
			out.WriteByte('\n')
		}
		out.WriteString(path + "\n")
	}
	if out.String() == string(data) {
		return nil
	}
	dir := filepath.Dir(name)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".pins-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	if err = f.Chmod(mode); err == nil {
		_, err = f.WriteString(out.String())
	}
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), name)
}
