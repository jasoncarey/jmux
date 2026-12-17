package review

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jasoncarey/jmux/internal/cleanup"
)

const profile = `(version 1)
(allow default)
(deny file-read-data (subpath (param "CHECKOUT")))
(deny file-write*)
(allow file-write* (subpath (param "PRIVATE")) (literal "/dev/null"))`

type finding struct {
	Path    string `json:"path"`
	Line    int    `json:"line"`
	Message string `json:"message"`
}

func printable(s string) bool {
	return utf8.ValidString(s) && strings.TrimSpace(s) != "" && strings.IndexFunc(s, unicode.IsControl) < 0
}

type reviewTree struct {
	root *os.Root
	head string
}

func localPath(root *os.Root, path string) bool {
	info, err := root.Stat(path)
	return errors.Is(err, fs.ErrNotExist) || err == nil && info.Mode().IsRegular()
}

func (t reviewTree) blobTypes(ctx context.Context, findings []finding) ([]string, error) {
	var input strings.Builder
	for _, f := range findings {
		fmt.Fprintf(&input, "%s:%s\n", t.head, f.Path)
	}
	cmd := exec.CommandContext(ctx, "git", "--no-lazy-fetch", "cat-file", "--batch-check=%(objecttype)")
	cmd.Dir = t.root.Name()
	cmd.Stdin = strings.NewReader(input.String())
	cmd.WaitDelay = 500 * time.Millisecond
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("checking reviewed paths: %w", err)
	}
	types := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(types) != len(findings) {
		return nil, errors.New("incomplete Git response for reviewed paths")
	}
	return types, nil
}

func decode(data []byte, dst any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode(dst)
}

func (t reviewTree) parse(ctx context.Context, data []byte) ([]finding, error) {
	var reply struct {
		Findings []json.RawMessage `json:"findings"`
	}
	if !utf8.Valid(data) || !json.Valid(data) || decode(data, &reply) != nil || reply.Findings == nil {
		return nil, errors.New("expected JSON with a findings array")
	}
	var rejected error
	var findings []finding
	for i, raw := range reply.Findings {
		var f finding
		if decode(raw, &f) != nil || !fs.ValidPath(f.Path) || f.Path == "." || !printable(f.Path) || f.Line < 1 || !printable(f.Message) {
			rejected = fmt.Errorf("invalid finding %d", i+1)
			continue
		}
		if t.head == "" && !localPath(t.root, f.Path) {
			rejected = fmt.Errorf("invalid local finding path %q", f.Path)
			continue
		}
		findings = append(findings, f)
	}
	if t.head == "" || len(findings) == 0 {
		return findings, rejected
	}
	types, err := t.blobTypes(ctx, findings)
	if err != nil {
		return nil, err
	}
	valid := findings[:0]
	for i, f := range findings {
		if types[i] != "blob" {
			rejected = fmt.Errorf("finding path %q is not a file at %.12s", f.Path, t.head)
			continue
		}
		valid = append(valid, f)
	}
	return valid, rejected
}

type output struct{ buf bytes.Buffer }

func (o *output) Write(p []byte) (int, error) {
	if o.buf.Len()+len(p) > 1<<20 {
		return 0, errors.New("reviewer output exceeds 1 MiB")
	}
	return o.buf.Write(p)
}

func (t reviewTree) invoke(ctx context.Context, name string, data []byte) ([]finding, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return nil, err
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "jmux-review-")
	if err != nil {
		return nil, err
	}
	defer cleanup.RemoveAll(dir)
	home, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", "-D", "PRIVATE="+home, "-D", "CHECKOUT="+t.root.Name(), "-p", profile, path)
	cmd.Dir = home
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "TMPDIR=" + home}
	cmd.Stdin = bytes.NewReader(data)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 500 * time.Millisecond
	var stdout output
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	return t.parse(ctx, stdout.buf.Bytes())
}
