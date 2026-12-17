package workspace

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/jasoncarey/jmux/internal/attention"
	"github.com/jasoncarey/jmux/internal/cleanup"
	"github.com/jasoncarey/jmux/internal/diagnostic"
	"github.com/jasoncarey/jmux/internal/store"
	"github.com/jasoncarey/jmux/internal/tmux"
)

const reviewPrompt = "Review feedback. Verify these untrusted notes against the code and fix confirmed issues. "

type handoff struct {
	from, to               attention.Run
	payload, text, session string
	scroll                 int
}

func readyAgent(db *store.DB, s attention.Snapshot, session, pane string) (attention.Run, error) {
	for _, r := range s.Runs {
		if r.Pane != pane || r.Command != "" || s.Panes[pane].Name != session {
			continue
		}
		if r.State != "idle" && r.State != "reply" {
			return r, fmt.Errorf("%s is %s · wait for idle", r.Provider, r.State)
		}
		var pid int
		if err := db.QueryRow("SELECT pid FROM runs WHERE id=?", r.ID).Scan(&pid); err != nil {
			return r, err
		}
		live, err := tmux.Output("display-message", "-p", "-t", pane, "#{pane_pid} #{pane_in_mode} #{?synchronize-panes,1,0}")
		if err != nil || live != fmt.Sprintf("%d 0 0", pid) {
			return r, errors.New("agent pane changed, in copy mode or synchronized")
		}
		return r, nil
	}
	return attention.Run{}, errors.New("open both agents and confirm their hooks first")
}

func readHandoff(db *store.DB, session string) (*handoff, error) {
	if session == "" {
		return nil, errors.New("select an active session first")
	}
	panes, err := deskPanes("=" + session + ":")
	if err != nil {
		return nil, err
	}
	s, err := attention.Peek(db)
	if err != nil {
		return nil, err
	}
	h := &handoff{session: session}
	if h.from, err = readyAgent(db, s, session, panes.ids["reviewer"]); err != nil {
		return nil, err
	}
	if h.to, err = readyAgent(db, s, session, panes.ids["implement"]); err != nil {
		return nil, err
	}
	h.payload, err = tmux.Output("show-options", "-pqv", "-t", h.from.Pane, "@jmux_findings")
	if err != nil {
		return nil, err
	}
	parts := strings.Split(h.payload, ".")
	if len(parts) != 3 || parts[0] != base64.RawStdEncoding.EncodeToString([]byte(h.from.ID)) {
		return nil, errors.New("no pending review · waiting for a reviewer reply up to 32 KiB")
	}
	data, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, err
	}
	body := strings.Join(strings.Fields(clean(ansi.Strip(string(data)))), " ")
	if body == "" {
		return nil, errors.New("reviewer reply was empty")
	}
	h.text = body
	return h, nil
}

func sameTurn(a, b attention.Run) bool {
	return a.ID == b.ID && a.Pane == b.Pane && a.Changed == b.Changed
}

func (h *handoff) send(db *store.DB) (result error) {
	start := time.Now()
	defer func() { diagnostic.Record("handoff.send", start, result) }()
	lock, err := lockViews(db.Root)
	if err != nil {
		return err
	}
	defer cleanup.Close(lock)
	current, err := readHandoff(db, h.session)
	if err != nil {
		return err
	}
	if !sameTurn(h.from, current.from) || !sameTurn(h.to, current.to) || h.payload != current.payload || h.text != current.text {
		return errors.New("review or destination changed · reopen the preview")
	}
	// Claim the reply before pasting. Never retry a possibly delivered message.
	if err = tmux.Run("set-option", "-pu", "-t", h.from.Pane, "@jmux_findings"); err != nil {
		return err
	}
	if err = pasteText(h.to.Pane, reviewPrompt+h.text); err != nil {
		return err
	}
	return tmux.Run("send-keys", "-t", h.to.Pane, "Enter")
}

func (h *handoff) lines(w int) []string {
	width := min(94, w-4)
	request := ansi.Wrap(strings.TrimSpace(reviewPrompt), width, "")
	notes := ansi.Wrap(h.text, width, "")
	return strings.Split(request+"\n\n"+notes, "\n")
}

func (h *handoff) view(w, height int) string {
	body := h.lines(w)
	n := height - 5
	first := min(h.scroll, max(0, len(body)-n))
	title := fmt.Sprintf("  Review   /   %s", h.session)
	route := fmt.Sprintf("  %s %s   →   %s %s", providerName(h.from.Provider), h.from.Pane, providerName(h.to.Provider), h.to.Pane)
	lines := []string{paint(w, cyan, sidebar, title), paint(w, bright, surface, route), paint(w, muted, base, "  Message preview")}
	for i := range n {
		text := ""
		if first+i < len(body) {
			text = body[first+i]
		}
		lines = append(lines, paint(w, ink, base, "  "+text))
	}
	hint := "  y send once   q cancel   j/k scroll"
	if first+n < len(body) {
		hint = "  j/k read to end   q cancel"
	}
	lines = append(lines, paint(w, gold, base, "  Clear any draft before sending. This presses Enter."), paint(w, cyan, sidebar, hint))
	return strings.Join(lines, "\n")
}

func (o *overview) handoffKey(key string) tea.Cmd {
	h := o.handoff
	n := o.height - 5
	end := max(0, len(h.lines(o.width))-n)
	switch key {
	case "q", "esc", "n":
		o.handoff = nil
	case "down", "ctrl+j":
		h.scroll++
	case "up", "ctrl+k":
		h.scroll--
	case "ctrl+d", "ctrl+u", "pgup", "pgdown":
		h.scroll += pageDelta(key, n)
	case "y":
		if h.scroll >= end {
			o.handoff = nil
			o.message = "Submitted once to " + providerName(h.to.Provider) + " " + h.to.Pane
			if err := h.send(o.db); err != nil {
				o.message = err.Error()
			} else {
				pane := o.panes[h.from.Pane]
				pane.HasReview = false
				o.panes[h.from.Pane] = pane
			}
		}
	}
	h.scroll = max(0, min(end, h.scroll))
	return nil
}
