// Package command runs subprocesses interactively or captures output with time and size limits.
package command

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

func Output(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	return OutputContext(ctx, name, args...)
}

func OutputContext(ctx context.Context, name string, args ...string) (string, error) {
	done := trace(ctx, name, args)
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 500 * time.Millisecond
	data, err := cmd.Output()
	if ctx.Err() != nil {
		done(ctx.Err())
		return "", ctx.Err()
	}
	done(err)
	if exit, ok := err.(*exec.ExitError); ok {
		return "", fmt.Errorf("%s: %s", name, strings.TrimSpace(string(exit.Stderr)))
	}
	return strings.TrimSuffix(string(data), "\n"), err
}

func Interactive(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	done := trace(context.Background(), name, args)
	err := cmd.Run()
	done(err)
	return err
}
