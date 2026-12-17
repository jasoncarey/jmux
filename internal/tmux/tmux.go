// Package tmux identifies the current tmux server and client and runs tmux commands.
package tmux

import (
	"os"
	"strings"

	"github.com/jasoncarey/jmux/internal/command"
)

func ServerID() string {
	parts := strings.Split(os.Getenv("TMUX"), ",")
	if len(parts) < 3 {
		return ""
	}
	return parts[len(parts)-2]
}

func ClientName() (string, error) {
	if c := os.Getenv("JMUX_CLIENT"); strings.HasPrefix(c, "/") {
		return c, nil
	}
	return Output("display-message", "-p", "#{client_name}")
}

func Output(args ...string) (string, error) {
	return command.Output("tmux", args...)
}

func Run(args ...string) error {
	_, err := Output(args...)
	return err
}
