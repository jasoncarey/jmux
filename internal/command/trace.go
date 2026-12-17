package command

import (
	"context"
	"time"

	"github.com/jasoncarey/jmux/internal/diagnostic"
)

func trace(ctx context.Context, name string, args []string) func(error) {
	start := time.Now()
	switch name {
	case "git", "gh", "ps", "tmux", "nvim":
	default:
		name = "external"
	}
	fields := []any{"tool", name}
	if end, ok := ctx.Deadline(); ok {
		fields = append(fields, "budget_ms", end.Sub(start).Round(time.Millisecond).Milliseconds())
	}
	for _, arg := range args {
		switch arg {
		case "--remote-expr", "status", "diff", "rev-parse", "worktree", "fetch", "log", "pr",
			"list-panes", "list-sessions", "list-windows", "switch-client", "select-pane",
			"display-message", "capture-pane", "display-popup", "set-option", "show-options",
			"new-window", "new-session", "split-window", "break-pane", "move-pane", "select-layout",
			"send-keys", "paste-buffer", "save-buffer", "load-buffer", "source-file":
			fields = append(fields, "operation", arg)
			return func(err error) { diagnostic.Record("subprocess", start, err, fields...) }
		}
	}
	return func(err error) { diagnostic.Record("subprocess", start, err, fields...) }
}
