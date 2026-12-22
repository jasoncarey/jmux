package workspace

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jasoncarey/jmux/internal/attention"
	"github.com/jasoncarey/jmux/internal/command"
)

type item struct {
	name, session, sessionID, path, root, branch string
	runs                                         []attention.Run
}

func (i item) pending() bool {
	return len(i.runs) > 0 && i.runs[0].Pending()
}

func compareItems(a, b item) int {
	switch {
	case a.pending() && b.pending():
		if order := a.runs[0].Compare(b.runs[0]); order != 0 {
			return order
		}
	case a.pending():
		return -1
	case b.pending():
		return 1
	case a.session != "" && b.session == "":
		return -1
	case b.session != "" && a.session == "":
		return 1
	}
	return cmp.Or(strings.Compare(a.name, b.name), strings.Compare(a.path, b.path))
}

func (i item) badge() string {
	if len(i.runs) == 0 {
		return ""
	}
	return i.runs[0].Detail()
}

func canonical(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}

func pinsLocation(home string) string {
	config := cmp.Or(os.Getenv("XDG_CONFIG_HOME"), filepath.Join(home, ".config"))
	return cmp.Or(os.Getenv("JMUX_PINS"), filepath.Join(config, "jmux/pins"))
}

func pinPath(home, line string) string {
	path, _, _ := strings.Cut(line, "#")
	path = strings.TrimSpace(path)
	if strings.HasPrefix(path, "~/") {
		path = filepath.Join(home, path[2:])
	}
	if path == "" {
		return ""
	}
	return canonical(path)
}

func pinnedPaths() ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(pinsLocation(home))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var paths []string
	for line := range strings.SplitSeq(string(data), "\n") {
		if path := pinPath(home, line); path != "" {
			paths = append(paths, path)
		}
	}
	return paths, nil
}

func inventory(s attention.Snapshot, origin string) ([]item, error) {
	paths, err := pinnedPaths()
	if err != nil {
		return nil, err
	}
	sessions := map[string]attention.Pane{}
	for _, p := range s.Panes {
		p.Path = canonical(p.Path)
		sessions[p.Name] = p
	}
	for _, pane := range sessions {
		paths = append(paths, pane.Path)
	}
	paths = append(paths, canonical(origin))
	trees := worktrees(paths)
	runs := sessionRuns(s)
	var items []item
	for name, pane := range sessions {
		path := pane.Path
		t := trees[path]
		t.sessionID = pane.Session
		t.name = name
		t.session = name
		t.path = path
		t.runs = runs[name]
		items = append(items, t)
	}
	for _, pane := range sessions {
		delete(trees, pane.Path)
	}
	for _, t := range trees {
		items = append(items, t)
	}
	slices.SortFunc(items, compareItems)
	return items, nil
}

func worktrees(paths []string) map[string]item {
	trees := map[string]item{}
	seen := map[string]bool{}
	for _, path := range paths {
		if seen[path] {
			continue
		}
		seen[path] = true
		data, err := command.Output("git", "-C", path, "worktree", "list", "--porcelain", "-z")
		if err != nil {
			continue
		}
		var root string
		for record := range strings.SplitSeq(strings.TrimRight(data, "\x00"), "\x00\x00") {
			fields := map[string]string{}
			for line := range strings.SplitSeq(record, "\x00") {
				k, v, _ := strings.Cut(line, " ")
				fields[k] = v
			}
			wt := fields["worktree"]
			if wt == "" {
				continue
			}
			if root == "" {
				root = wt
			}
			seen[wt] = true
			if _, bare := fields["bare"]; bare {
				continue
			}
			if _, err := os.Stat(wt); err != nil {
				continue
			}
			branch := strings.TrimPrefix(fields["branch"], "refs/heads/")
			if branch == "" {
				sha := fields["HEAD"]
				branch = "detached@" + sha[:min(len(sha), 7)]
			}
			trees[wt] = item{name: treeName(root, wt), path: wt, root: root, branch: branch}
		}
	}
	return trees
}

func treeName(root, path string) string {
	name := filepath.Base(root)
	if path != root {
		name += "/" + filepath.Base(path)
	}
	return name
}

func sessionRuns(s attention.Snapshot) map[string][]attention.Run {
	runs := map[string][]attention.Run{}
	for _, r := range s.Runs {
		name := s.Panes[r.Pane].Name
		runs[name] = append(runs[name], r)
	}
	return runs
}
