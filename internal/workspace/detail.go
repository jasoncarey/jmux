package workspace

import (
	"bytes"
	"cmp"
	"context"
	"io"
	"os"
	"strings"
	"syscall"

	"github.com/jasoncarey/jmux/internal/cleanup"
	"github.com/jasoncarey/jmux/internal/command"
	"github.com/jasoncarey/jmux/internal/repo"
)

type change struct{ code, file string }

type details struct {
	base              string
	revs              repo.Revisions
	reviewing         bool
	agentPane, screen string
	changes           []change
	patch             []string
	issue             string
}

func gitPreview(ctx context.Context, path string, args ...string) (string, error) {
	return command.LimitedOutput(ctx, 256<<10, "git", append([]string{"--no-optional-locks", "--literal-pathspecs", "-C", path}, args...)...)
}

func inspectTree(ctx context.Context, path string) details {
	var d details
	status, err := gitPreview(ctx, path, "status", "--porcelain=v1", "-z", "--no-renames")
	if err != nil {
		return details{issue: err.Error()}
	}
	for line := range strings.SplitSeq(status, "\x00") {
		if len(line) >= 4 {
			d.changes = append(d.changes, change{strings.TrimSpace(line[:2]), line[3:]})
		}
	}
	return d
}

func (d details) diffLines(ctx context.Context, path string, c change) []string {
	if c.code == "??" {
		return untrackedLines(path, c.file)
	}
	args := []string{"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--unified=2"}
	if d.base != "" {
		args = append(args, "--no-renames", d.revs.MergeBase, d.revs.Head)
	} else if _, err := gitPreview(ctx, path, "rev-parse", "--verify", "HEAD"); err == nil {
		args = append(args, "HEAD")
	} else {
		args = append(args, "--cached")
	}
	data, err := gitPreview(ctx, path, append(args, "--", c.file)...)
	if err != nil {
		return []string{err.Error()}
	}
	_, body, ok := strings.Cut(data, "\n@@")
	if !ok {
		return []string{"No text changes · binary, mode change or empty file"}
	}
	return strings.Split(strings.TrimSuffix("@@"+body, "\n"), "\n")
}

func inspectBranch(ctx context.Context, path string) details {
	refs, err := gitPreview(ctx, path, "for-each-ref", "--format=%(refname) %(symref)", "refs/remotes/origin/HEAD", "refs/remotes/origin/main", "refs/remotes/origin/master", "refs/heads/main", "refs/heads/master")
	if err != nil {
		return details{issue: err.Error()}
	}
	available := map[string]string{}
	for line := range strings.SplitSeq(refs, "\n") {
		ref, target, _ := strings.Cut(line, " ")
		available[ref] = cmp.Or(target, ref)
	}
	base := cmp.Or(available["refs/remotes/origin/HEAD"], available["refs/remotes/origin/main"], available["refs/remotes/origin/master"], available["refs/heads/main"], available["refs/heads/master"])
	if base == "" {
		return details{issue: "No local default branch found · b working tree"}
	}
	revs, err := repo.Resolve(ctx, path, base, "HEAD")
	if err != nil {
		return details{issue: err.Error()}
	}
	d := details{base: strings.TrimPrefix(strings.TrimPrefix(base, "refs/remotes/"), "refs/heads/"), revs: revs}
	status, err := gitPreview(ctx, path, "diff", "--name-status", "-z", "--no-renames", "--no-ext-diff", "--no-textconv", revs.MergeBase, revs.Head, "--")
	if err != nil {
		d.issue = err.Error()
		return d
	}
	parts := strings.Split(status, "\x00")
	for len(parts) >= 2 {
		d.changes = append(d.changes, change{parts[0], parts[1]})
		parts = parts[2:]
	}
	return d
}

func (d details) heading() string {
	if d.base != "" {
		return "Branch · " + d.base + "…HEAD"
	}
	return "Changes"
}

func (d details) cleanLabel() string {
	if d.base != "" {
		return "No committed changes since " + d.base
	}
	return "Working tree clean"
}

func untrackedLines(path, file string) []string {
	skip := []string{"Untracked · preview unavailable"}
	root, err := os.OpenRoot(path)
	if err != nil {
		return skip
	}
	defer cleanup.Close(root)
	info, err := root.Lstat(file)
	if err != nil || !info.Mode().IsRegular() {
		return skip
	}
	f, err := root.OpenFile(file, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return skip
	}
	defer cleanup.Close(f)
	data, err := io.ReadAll(io.LimitReader(f, 256<<10+1))
	if err != nil || len(data) > 256<<10 || bytes.IndexByte(data, 0) >= 0 {
		return []string{"Untracked · binary or too large to preview"}
	}
	out := []string{"Untracked · new file"}
	if len(data) > 0 {
		for line := range strings.SplitSeq(strings.TrimSuffix(string(data), "\n"), "\n") {
			out = append(out, "+"+line)
		}
	}
	return out
}
