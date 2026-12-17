package provider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/jasoncarey/jmux/internal/store"
	"github.com/jasoncarey/jmux/internal/tmux"
)

// Keep only the latest completed review in the reviewer pane, outside the transcript archive.
func reviewReply(id string, e event) error {
	switch e.Name {
	case "Stop", "UserPromptSubmit", "SessionStart", "SessionEnd":
	default:
		return nil
	}
	pane := os.Getenv("TMUX_PANE")
	if pane == "" || tmux.ServerID() == "" {
		return nil
	}
	meta, err := tmux.Output("display-message", "-p", "-t", pane, "#{pane_id} #{@jmux_role}")
	if err != nil || meta != pane+" reviewer" {
		return err
	}
	var text string
	if e.Name != "Stop" || json.Unmarshal(e.Message, &text) != nil || strings.TrimSpace(text) == "" || len(text) > 32<<10 {
		return tmux.Run("set-option", "-pu", "-t", pane, "@jmux_findings")
	}
	// Feed the message on stdin to keep review text out of process arguments.
	encode := base64.RawStdEncoding.EncodeToString
	payload := encode([]byte(id)) + "." + store.NewID() + "." + encode([]byte(text))
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "tmux", "source-file", "-")
	cmd.Stdin = strings.NewReader(fmt.Sprintf("set-option -p -t %s @jmux_findings %s\n", pane, payload))
	return cmd.Run()
}
