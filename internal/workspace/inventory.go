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
	name, session, path, root, branch string
	runs                              []attention.Run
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

func inventory(s attention.Snapshot, origin string) ([]item, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	config := cmp.Or(os.Getenv("XDG_CONFIG_HOME"), filepath.Join(home, ".config"))
	pins := cmp.Or(os.Getenv("JMUX_PINS"), filepath.Join(config, "jmux/pins"))
	data, err := os.ReadFile(pins)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var paths []string
	for _, line := range strings.Split(string(data), "\n") {
		path, _, _ := strings.Cut(line, "#")
		path = strings.TrimSpace(path)
		if strings.HasPrefix(path, "~/") {
			path = filepath.Join(home, path[2:])
		}
		if path != "" {
			paths = append(paths, canonical(path))
		}
	}
	sessions := map[string]string{}
	for _, p := range s.Panes {
		sessions[p.Name] = canonical(p.Path)
	}
	for _, path := range sessions {
		paths = append(paths, path)
	}
	paths = append(paths, canonical(origin))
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
		for _, record := range strings.Split(strings.TrimRight(data, "\x00"), "\x00\x00") {
			fields := map[string]string{}
			for _, line := range strings.Split(record, "\x00") {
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
			name := filepath.Base(root)
			if wt != root {
				name += "/" + filepath.Base(wt)
			}
			branch := strings.TrimPrefix(fields["branch"], "refs/heads/")
			if branch == "" {
				sha := fields["HEAD"]
				branch = "detached@" + sha[:min(len(sha), 7)]
			}
			trees[wt] = item{name: name, path: wt, root: root, branch: branch}
		}
	}
	var items []item
	for name, path := range sessions {
		t := trees[path]
		t.name = name
		t.session = name
		t.path = path
		for _, r := range s.Runs {
			if s.Panes[r.Pane].Name == name {
				t.runs = append(t.runs, r)
			}
		}
		items = append(items, t)
	}
	for _, path := range sessions {
		delete(trees, path)
	}
	for _, t := range trees {
		items = append(items, t)
	}
	slices.SortFunc(items, compareItems)
	return items, nil
}
