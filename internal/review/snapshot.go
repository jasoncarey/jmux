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
	Staged    string `json:"staged"`
	Unstaged  string `json:"unstaged"`
	Untracked []file `json:"untracked"`
}

type file struct {
	Path     string `json:"path"`
	Mode     string `json:"mode"`
	Content  string `json:"content"`
	Encoding string `json:"encoding,omitempty"`
}

const maxSnapshot = 32 << 20

func (s snapshot) empty() bool {
	if s.localChanges == nil {
		return s.Patch == ""
	}
	return s.Staged == "" && s.Unstaged == "" && len(s.Untracked) == 0
}

func (t target) capture() (snapshot, []byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	diff := func(revs ...string) (string, error) {
		args := []string{"diff", "--no-ext-diff", "--no-textconv", "--no-color", "--no-renames", "--binary", "--ignore-submodules=none"}
		patch, err := repo.Git(ctx, t.root, append(append(args, revs...), "--")...)
		if !utf8.ValidString(patch) {
			return "", errors.New("non-UTF-8 diff")
		}
		if patch != "" {
			patch += "\n"
		}
		return patch, err
	}
	revs, err := repo.Resolve(ctx, t.root, t.base, t.head)
	s := snapshot{Revisions: revs}
	if err != nil {
		return s, nil, err
	}
	if t.base != "" {
		s.Patch, err = diff(s.MergeBase, s.Head)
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
		paths, err := repo.Git(ctx, t.root, "ls-files", "-z", "--others", "--exclude-standard")
		if err != nil {
			return s, nil, err
		}
		s.Untracked, err = readFiles(ctx, t.root, paths, maxSnapshot-len(s.Staged)-len(s.Unstaged))
		if err != nil {
			return s, nil, err
		}
	}
	if err != nil {
		return s, nil, err
	}
	data, err := json.Marshal(s)
	if len(data) > maxSnapshot {
		return s, nil, errors.New("review snapshot exceeds 32 MiB")
	}
	return s, data, err
}

func readFiles(ctx context.Context, dir, paths string, budget int) ([]file, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	files := []file{}
	for path := range strings.SplitSeq(paths, "\x00") {
		if path == "" || strings.HasSuffix(path, "/") {
			continue
		}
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
		if info.Mode()&0111 != 0 {
			f.Mode = "100755"
		}
		fd, err := root.Open(path)
		if err != nil {
			return f, err
		}
		defer fd.Close()
		data, err = io.ReadAll(io.LimitReader(fd, int64(budget)+1))
		if err != nil {
			return f, err
		}
	default:
		return f, errors.New("unsupported file type")
	}
	if len(data) > budget {
		return f, errors.New("review snapshot exceeds 32 MiB")
	}
	if utf8.Valid(data) {
		f.Content = string(data)
	} else {
		f.Encoding = "base64"
		f.Content = base64.StdEncoding.EncodeToString(data)
	}
	return f, nil
}
