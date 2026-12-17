// Package repo resolves physical Git worktree roots, commits and merge bases.
package repo

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/jasoncarey/jmux/internal/command"
)

func Root() (string, error) {
	path, err := command.Output("git", "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(path)
}

type Revisions struct {
	Head      string `json:"head"`
	Base      string `json:"base,omitempty"`
	MergeBase string `json:"merge_base,omitempty"`
}

func Git(ctx context.Context, root string, args ...string) (string, error) {
	return command.OutputContext(ctx, "git", append([]string{"--no-optional-locks", "-C", root}, args...)...)
}

func Resolve(ctx context.Context, root, base, head string) (Revisions, error) {
	commit := func(ref string) (string, error) {
		return Git(ctx, root, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	}
	var r Revisions
	var err error
	r.Head, err = commit(head)
	if err != nil || base == "" {
		return r, err
	}
	r.Base, err = commit(base)
	if err != nil {
		return r, err
	}
	r.MergeBase, err = Git(ctx, root, "merge-base", r.Base, r.Head)
	if err != nil {
		return r, fmt.Errorf("cannot find merge base: %w", err)
	}
	return r, nil
}
