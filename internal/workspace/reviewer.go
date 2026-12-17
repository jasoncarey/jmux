package workspace

import (
	"errors"
	"os"
	"os/exec"
	"strings"

	"github.com/jasoncarey/jmux/internal/tmux"
)

type deskLayout struct {
	ids    map[string]string
	window map[string]string
	count  map[string]int
}

func deskPanes(session string) (deskLayout, error) {
	p := deskLayout{map[string]string{}, map[string]string{}, map[string]int{}}
	data, err := tmux.Output("list-panes", "-s", "-t", session, "-F", "#{window_id} #{pane_id} #{@jmux_role}")
	if err != nil {
		return p, err
	}
	for line := range strings.SplitSeq(data, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		p.count[f[0]]++
		if len(f) == 3 {
			p.window[f[2]] = f[0]
			p.ids[f[2]] = f[1]
		}
	}
	return p, nil
}

func (p deskLayout) showAgents(path, agent string, toggle bool) (string, error) {
	main, review := p.ids["implement"], p.ids["reviewer"]
	if main == "" {
		if toggle && review != "" {
			return review, nil
		}
		if !toggle && p.ids["shell"] != "" {
			return p.ids["shell"], nil
		}
		return "", errors.New("implementer pane closed")
	}
	if p.inDesk("reviewer") || (!toggle && p.inDesk("review-shell")) {
		return main, p.hideReviewer()
	}
	if !toggle {
		return main, nil
	}
	return p.openReviewer(path, agent)
}

func (p deskLayout) inDesk(role string) bool {
	return p.window[role] != "" && p.window[role] == p.window["implement"]
}

func (p deskLayout) standard(n int) bool {
	return p.inDesk("shell") && p.count[p.window["implement"]] == n
}

func (p deskLayout) hideReviewer() error {
	main := p.ids["implement"]
	var park []string
	for _, name := range []string{"reviewer", "review-shell"} {
		if p.inDesk(name) {
			park = append(park, p.ids[name])
		}
	}
	restore := p.standard(2 + len(park))
	if restore && len(park) == 2 {
		if err := rememberLayout(main, "@jmux_paired"); err != nil {
			return err
		}
	}
	args := []string{"break-pane", "-d", "-s", park[0], "-n", "Review"}
	if len(park) == 2 {
		args = append(args, ";", "move-pane", "-d", "-v", "-s", park[1], "-t", park[0])
	}
	if err := tmux.Run(args...); err != nil || !restore {
		return err
	}
	saved, err := tmux.Output("show-options", "-pqv", "-t", main, "@jmux_solo")
	if err != nil {
		return err
	}
	if saved != "" {
		return tmux.Run("select-layout", "-t", main, saved)
	}
	// Older preview sessions have a full-width shell and no saved solo layout.
	return tmux.Run("move-pane", "-d", "-h", "-l", "38%", "-s", p.ids["shell"], "-t", main)
}

func rememberLayout(main, key string) error {
	return tmux.Run("set-option", "-pF", "-t", main, key, "#{window_layout}")
}

func (p deskLayout) openReviewer(path, agent string) (string, error) {
	main, review := p.ids["implement"], p.ids["reviewer"]
	if p.standard(2) {
		if err := rememberLayout(main, "@jmux_solo"); err != nil {
			return "", err
		}
	}
	if review == "" {
		id, err := startReviewer(path, agent, "split-window", "-d", "-h", "-t", main)
		if err != nil {
			return "", err
		}
		review = id
	} else if err := tmux.Run("move-pane", "-d", "-h", "-s", review, "-t", main); err != nil {
		return "", err
	}
	if p.standard(2) {
		if err := tmux.Run("move-pane", "-d", "-v", "-l", "28%", "-s", p.ids["shell"], "-t", main,
			";", "resize-pane", "-t", main, "-x", "50%"); err != nil {
			return "", err
		}
	}
	if second := p.ids["review-shell"]; second == "" {
		id, err := tmux.Output("split-window", "-d", "-v", "-l", "28%", "-P", "-F", "#{pane_id}", "-t", review, "-c", path)
		if err != nil {
			return "", err
		}
		if err := role(id, "review-shell", "Shell  /  Review"); err != nil {
			return "", err
		}
	} else if err := tmux.Run("move-pane", "-d", "-v", "-l", "28%", "-s", second, "-t", review); err != nil {
		return "", err
	}
	if p.standard(2) && p.ids["reviewer"] != "" {
		saved, err := tmux.Output("show-options", "-pqv", "-t", main, "@jmux_paired")
		if err != nil {
			return "", err
		}
		if saved != "" {
			return review, tmux.Run("select-layout", "-t", main, saved)
		}
	}
	return review, nil
}

func startReviewer(path, agent string, args ...string) (string, error) {
	if _, err := exec.LookPath(agent); err != nil {
		return "", err
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	review, err := tmux.Output(append(args, "-P", "-F", "#{pane_id}", "-c", path, exe, "run", agent)...)
	if err != nil {
		return "", err
	}
	return review, role(review, "reviewer", providerName(agent)+"  /  Review")
}
