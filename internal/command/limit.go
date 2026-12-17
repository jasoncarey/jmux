package command

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

var ErrOutputLimit = errors.New("command output limit exceeded")

type limitedBuffer struct {
	text     strings.Builder
	limit    int
	cancel   context.CancelFunc
	exceeded bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	left := b.limit - b.text.Len()
	if len(p) > left {
		b.exceeded = true
		if b.cancel != nil {
			b.cancel()
			return 0, ErrOutputLimit
		}
	}
	b.text.Write(p[:min(left, len(p))])
	return len(p), nil
}

func LimitedOutput(ctx context.Context, limit int, name string, args ...string) (string, error) {
	return LimitedOutputIn(ctx, "", limit, name, args...)
}

func LimitedOutputIn(ctx context.Context, dir string, limit int, name string, args ...string) (string, error) {
	done := trace(ctx, name, args)
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(child, name, args...)
	cmd.Dir = dir
	cmd.WaitDelay = 500 * time.Millisecond
	stdout := limitedBuffer{limit: limit, cancel: cancel}
	stderr := limitedBuffer{limit: 4096}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if stdout.exceeded {
		done(ErrOutputLimit)
		return "", ErrOutputLimit
	}
	if ctx.Err() != nil {
		done(ctx.Err())
		return "", ctx.Err()
	}
	done(err)
	if err != nil && stderr.text.Len() > 0 {
		return "", fmt.Errorf("%s: %s", name, strings.TrimSpace(stderr.text.String()))
	}
	return stdout.text.String(), err
}
