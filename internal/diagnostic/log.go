// Package diagnostic records private, bounded JSON events for monitoring jmux.
package diagnostic

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/jasoncarey/jmux/internal/cleanup"
	"github.com/jasoncarey/jmux/internal/store"
)

var logger = slog.New(slog.DiscardHandler)

func Start(args []string) {
	root, err := store.StateDir()
	if err != nil || os.MkdirAll(root, 0700) != nil {
		return
	}
	cmd := "picker"
	if len(args) > 0 {
		switch args[0] {
		case "picker", "list", "status", "next", "ack", "new", "run", "hooks", "hook", "check", "log",
			"view", "overview", "__overview", "dashboard", "__dashboard", "sidebar", "__sidebar", "__sidebar_popup", "__controller", "__sessions", "__restore", "__processes", "__supervise", "open", "preview",
			"inspect", "prepare", "review", "task", "transcript", "help", "--help", "-h":
			cmd = args[0]
		default:
			cmd = "unknown"
		}
	}
	file := journal{filepath.Join(root, "events.jsonl"), 5 << 20}
	logger = slog.New(slog.NewJSONHandler(file, nil)).With("cmd", cmd, "pid", os.Getpid(), "invocation", store.NewID()[:16])
	logger.Info("command.start")
}

// Record accepts only application-defined metadata. Errors and argv may contain user data.
func Record(event string, start time.Time, err error, fields ...any) {
	level := slog.LevelInfo
	if !start.IsZero() {
		ms := time.Since(start).Milliseconds()
		fields = append(fields, "duration_ms", ms)
		if ms >= 1000 && event == "subprocess" {
			level = slog.LevelWarn
		}
	}
	if err != nil {
		level = slog.LevelError
		kind := "failed"
		var exit *exec.ExitError
		switch {
		case errors.Is(err, context.Canceled):
			level, kind = slog.LevelInfo, "cancelled"
		case errors.Is(err, context.DeadlineExceeded):
			kind = "timeout"
		case errors.Is(err, os.ErrNotExist), errors.Is(err, exec.ErrNotFound):
			kind = "not_found"
		case errors.Is(err, os.ErrPermission):
			kind = "permission_denied"
		case errors.As(err, &exit):
			kind = "exit"
			fields = append(fields, "exit_code", exit.ExitCode())
		}
		fields = append(fields, "error", kind)
	}
	logger.Log(context.Background(), level, event, fields...)
}

type journal struct {
	path  string
	limit int64
}

// Multiple short-lived jmux clients and the persistent overview share this file.
// Lock the current inode and recheck it after waiting for a possible rotation.
func (j journal) Write(data []byte) (int, error) {
	for {
		f, err := os.OpenFile(j.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
		if err != nil {
			return 0, err
		}
		n, err := j.append(f, data)
		cleanup.Close(f)
		if err != errRotated {
			return n, err
		}
	}
}

var errRotated = errors.New("journal rotated")

func (j journal) append(f *os.File, data []byte) (int, error) {
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return 0, err
	}
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return 0, os.ErrPermission
	}
	current, err := os.Lstat(j.path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	if !os.SameFile(info, current) {
		return 0, errRotated
	}
	if info.Size() > 0 && info.Size()+int64(len(data)) > j.limit {
		if err := os.Rename(j.path, j.path+".1"); err != nil {
			return 0, err
		}
		return 0, errRotated
	}
	return f.Write(data)
}
