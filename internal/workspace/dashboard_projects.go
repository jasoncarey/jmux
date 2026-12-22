package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/jasoncarey/jmux/internal/command"
)

func (d *dashboard) loadProjects(keep string) {
	paths, err := pinnedPaths()
	if err != nil {
		d.notice = err.Error()
	}
	d.pins = paths
	d.filter(keep)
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
