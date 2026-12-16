package check

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jasoncarey/jmux/internal/command"
)

type inputs struct {
	revision    string
	fingerprint string
}

func captureInputs() inputs {
	limit := 30 * time.Second
	if raw := os.Getenv("JMUX_INPUT_TIMEOUT"); raw != "" {
		duration, err := time.ParseDuration(raw)
		if err != nil || duration <= 0 {
			fmt.Fprintln(os.Stderr, "jmux: invalid JMUX_INPUT_TIMEOUT, using 30s")
		} else {
			limit = duration
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	result := captureRepo(ctx, ".")
	if ctx.Err() != nil {
		fmt.Fprintf(os.Stderr, "jmux: input fingerprint timed out after %s (JMUX_INPUT_TIMEOUT)\n", limit)
		return inputs{revision: "fingerprint timed out"}
	}
	return result
}

func captureRepo(ctx context.Context, dir string) inputs {
	path, err := command.OutputContext(ctx, "git", "-C", dir, "rev-parse", "--show-toplevel")
	if err != nil || dir != "." && path != dir {
		return inputs{revision: "no HEAD"}
	}
	git := func(args ...string) (string, error) {
		return command.OutputContext(ctx, "git", append([]string{"--no-optional-locks", "-C", path}, args...)...)
	}
	head, err := git("rev-parse", "--verify", "HEAD")
	if err != nil {
		if dir == "." {
			return inputs{revision: "no HEAD"}
		}
		head = "unborn"
	}
	status, err := git("status", "--porcelain=v1", "-z", "--no-renames", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return inputs{revision: head}
	}
	if status == "" {
		return inputs{revision: head, fingerprint: head}
	}
	result := inputs{revision: head + " + local changes"}
	index, err := git("diff", "--cached", "--raw", "--no-ext-diff", "--no-renames", "--no-abbrev", "-z", "--")
	if err != nil {
		return result
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return result
	}
	defer root.Close()
	digest := sha256.New()
	fmt.Fprintf(digest, "%s %x %x", head, sha256.Sum256([]byte(index)), sha256.Sum256([]byte(status)))
	for entry := range strings.SplitSeq(strings.TrimSuffix(status, "\x00"), "\x00") {
		if ctx.Err() != nil || len(entry) < 4 || entry[2] != ' ' {
			return result
		}
		if entry[1] == ' ' || entry[1] == 'D' {
			continue
		}
		if err := hashFile(ctx, digest, root, entry[3:]); err != nil {
			return result
		}
	}
	result.fingerprint = fmt.Sprintf("%x", digest.Sum(nil))
	return result
}

func hashFile(ctx context.Context, digest io.Writer, root *os.Root, path string) error {
	info, err := root.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := root.Readlink(path)
		if err != nil {
			return err
		}
		fmt.Fprintf(digest, " link %q", target)
		return nil
	}
	if info.IsDir() {
		child := captureRepo(ctx, filepath.Join(root.Name(), path))
		if child.fingerprint == "" {
			return fmt.Errorf("unknown nested inputs for %q", path)
		}
		fmt.Fprintf(digest, " repo %s", child.fingerprint)
		return nil
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("unsupported file type for %q", path)
	}
	file, err := root.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	stop := context.AfterFunc(ctx, func() { file.Close() })
	defer stop()
	content := sha256.New()
	if _, err := io.Copy(content, file); err != nil {
		return err
	}
	fmt.Fprintf(digest, " %o %x", info.Mode().Perm(), content.Sum(nil))
	return nil
}

func inputStatus(before, after, current string) string {
	switch {
	case before == "" || after == "":
		return "inputs unknown"
	case before != after:
		return "inputs changed during check"
	case current == "":
		return "inputs unknown"
	case before != current:
		return "inputs changed"
	default:
		return "inputs match"
	}
}
