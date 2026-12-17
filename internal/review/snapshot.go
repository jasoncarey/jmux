package review

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jasoncarey/jmux/internal/cleanup"
	"github.com/jasoncarey/jmux/internal/command"
	"github.com/jasoncarey/jmux/internal/repo"
)

type target struct {
	root, base, head string
}

type snapshot struct {
	repo.Revisions
	Patch string `json:"patch,omitempty"`
	*localChanges
}

type localChanges struct {
	Staged          string   `json:"staged"`
	Unstaged        string   `json:"unstaged"`
	Untracked       []file   `json:"untracked"`
	DirtySubmodules []string `json:"dirty_submodules,omitempty"`
}

type file struct {
	Path     string `json:"path"`
	Mode     string `json:"mode"`
	Content  string `json:"content"`
	Encoding string `json:"encoding,omitempty"`
}

const maxSnapshot = 32 << 20

var errSize = errors.New("review snapshot exceeds 32 MiB")

func (s snapshot) empty() bool {
	if s.localChanges == nil {
		return s.Patch == ""
	}
	return s.Staged == "" && s.Unstaged == "" && len(s.Untracked) == 0
}

func (t target) capture() (snapshot, []byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	budget := maxSnapshot
	git := func(limit int, args ...string) (string, error) {
		out, err := command.LimitedOutput(ctx, limit, "git", append([]string{"--no-optional-locks", "-C", t.root}, args...)...)
		if errors.Is(err, command.ErrOutputLimit) {
			return "", errSize
		}
		return out, err
	}
	diff := func(revs ...string) (string, error) {
		args := []string{"diff", "--no-ext-diff", "--no-textconv", "--no-color", "--no-renames", "--binary", "--ignore-submodules=none"}
		patch, err := git(budget, append(append(args, revs...), "--")...)
		if err != nil {
			return "", err
		}
		if !utf8.ValidString(patch) {
			return "", errors.New("non-UTF-8 diff")
		}
		budget -= len(patch)
		return patch, nil
	}
	revs, err := repo.Resolve(ctx, t.root, t.base, t.head)
	s := snapshot{Revisions: revs}
	if err != nil {
		return s, nil, err
	}
	if t.base != "" {
		s.Patch, err = diff(s.MergeBase, s.Head)
		if err != nil {
			return s, nil, err
		}
	} else {
		s.localChanges = &localChanges{}
		s.Staged, err = diff("--cached", s.Head)
		if err != nil {
			return s, nil, err
		}
		s.Unstaged, err = diff()
		if err != nil {
			return s, nil, err
		}
		status, err := git(maxSnapshot, "status", "--porcelain=v2", "-z", "--no-show-stash", "--untracked-files=all", "--no-renames", "--ignore-submodules=none")
		if err != nil {
			return s, nil, err
		}
		paths, dirty, err := localPaths(status)
		if err != nil {
			return s, nil, err
		}
		s.DirtySubmodules = dirty
		s.Untracked, err = readFiles(ctx, t.root, paths, budget)
		if err != nil {
			return s, nil, err
		}
	}
	data, err := json.Marshal(s)
	if len(data) > maxSnapshot {
		return s, nil, errSize
	}
	return s, data, err
}

func localPaths(status string) (untracked, dirty []string, err error) {
	for entry := range strings.SplitSeq(status, "\x00") {
		if entry == "" || strings.HasPrefix(entry, "# ") {
			continue
		}
		if path, ok := strings.CutPrefix(entry, "? "); ok {
			if !strings.HasSuffix(path, "/") {
				untracked = append(untracked, path)
			}
			continue
		}
		count := 9
		if strings.HasPrefix(entry, "u ") {
			count = 11
		}
		fields := strings.SplitN(entry, " ", count)
		if len(fields) != count || len(fields[2]) != 4 {
			return nil, nil, errors.New("unexpected Git status record")
		}
		sub := fields[2]
		if sub[0] == 'S' && sub[2:] != ".." {
			path := fields[count-1]
			if !utf8.ValidString(path) {
				return nil, nil, errors.New("non-UTF-8 submodule path")
			}
			dirty = append(dirty, path)
		}
	}
	return untracked, dirty, nil
}

func readFiles(ctx context.Context, dir string, paths []string, budget int) ([]file, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer cleanup.Close(root)
	files := []file{}
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !utf8.ValidString(path) {
			return nil, errors.New("non-UTF-8 untracked path")
		}
		f, err := readFile(root, path, budget)
		if err != nil {
			return nil, fmt.Errorf("untracked %q: %w", path, err)
		}
		files = append(files, f)
		budget -= len(f.Path) + len(f.Content)
	}
	return files, nil
}

func readFile(root *os.Root, path string, budget int) (file, error) {
	info, err := root.Lstat(path)
	if err != nil {
		return file{}, err
	}
	f := file{Path: path, Mode: "100644"}
	var data []byte
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		f.Mode = "120000"
		target, err := root.Readlink(path)
		if err != nil {
			return f, err
		}
		data = []byte(target)
	case info.Mode().IsRegular():
		if info.Size() > int64(budget) {
			return f, errSize
		}
		if info.Mode()&0111 != 0 {
			f.Mode = "100755"
		}
		fd, err := root.Open(path)
		if err != nil {
			return f, err
		}
		defer cleanup.Close(fd)
		data, err = io.ReadAll(io.LimitReader(fd, int64(budget)+1))
		if err != nil {
			return f, err
		}
	default:
		return f, errors.New("unsupported file type")
	}
	if len(data) > budget {
		return f, errSize
	}
	if utf8.Valid(data) {
		f.Content = string(data)
	} else {
		f.Encoding = "base64"
		f.Content = base64.StdEncoding.EncodeToString(data)
	}
	return f, nil
}
