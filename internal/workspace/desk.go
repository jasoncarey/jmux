package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/jasoncarey/jmux/internal/cleanup"
	"github.com/jasoncarey/jmux/internal/command"
	"github.com/jasoncarey/jmux/internal/diagnostic"
	"github.com/jasoncarey/jmux/internal/provider"
	"github.com/jasoncarey/jmux/internal/store"
	"github.com/jasoncarey/jmux/internal/tmux"
)

func otherAgent(agent string) string {
	if agent == "claude" {
		return "codex"
	}
	return "claude"
}

func newDesk(e entry, branch, agent, client string, background bool) error {
	if os.Getenv("JMUX_WORKTREE") != "" {
		return Open(e.path, branch, client)
	}
	if _, err := exec.LookPath(agent); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	path, name, err := prepare(e.path, branch)
	if err != nil {
		return err
	}
	size, err := tmux.Output("display-message", "-p", "-c", client, "#{client_width} #{client_height}")
	if err != nil {
		return err
	}
	width, height, ok := strings.Cut(size, " ")
	if !ok {
		return errors.New("cannot determine terminal size")
	}
	args := []string{"new-session", "-d", "-x", width, "-y", height, "-P", "-F", "#{session_id} #{pane_id}", "-s", name, "-c", path, "-n", "Agents"}
	for _, key := range []string{"JMUX_STATE_DIR", "JMUX_PINS", "JMUX_LEGACY_HOOKS"} {
		if val, ok := os.LookupEnv(key); ok {
			args = append(args, "-e", key+"="+val)
		}
	}
	ids, err := tmux.Output(args...)
	if err != nil {
		return err
	}
	session, shell, ok := strings.Cut(ids, " ")
	if !ok {
		return fmt.Errorf("unexpected tmux session: %s", ids)
	}
	title := e.branch
	if e.note.ID != "" {
		title = e.note.ID + "   " + e.note.Title
	}
	if branch != "" {
		title = branch
	}
	if err = styleDesk(session, shell, clean(title)); err != nil {
		return err
	}
	pane, err := tmux.Output("split-window", "-b", "-h", "-l", "62%", "-t", shell, "-P", "-F", "#{pane_id}", "-c", path, exe, "run", agent)
	if err != nil {
		return err
	}
	if err = role(pane, "implement", providerName(agent)+"  /  Implement"); err != nil {
		return err
	}
	if err = tmux.Run("set-option", "-t", session, "@jmux_implementer", agent); err != nil {
		return err
	}
	if background {
		return nil
	}
	return tmux.Run("switch-client", "-c", client, "-t", session)
}

func updateTitle(e entry) error {
	target := "=" + e.session + ":"
	id, err := tmux.Output("display-message", "-p", "-t", target, "#{?@jmux_implementer,#{session_id},}")
	if err != nil || id == "" {
		return err
	}
	return tmux.Run("set-option", "-t", id, "@jmux_task", strings.ReplaceAll(clean(e.note.ID+"   "+e.note.Title), "#", "##"))
}

func previewStatus() string {
	var tabs strings.Builder
	for _, tab := range []struct{ key, name string }{{"1", "solo"}, {"r", "pair"}, {"2", "nvim"}, {"3", "diff"}, {"4", "git"}} {
		fmt.Fprintf(&tabs, "#{?#{==:#{@jmux_view},%s},#[bg=#283457]#[fg=#7dcfff]#[bold],#[default]} %s %s #[default]", tab.name, tab.key, tab.name)
	}
	return `#[bg=#283457,fg=#7aa2f7,bold] jmux #[default] #[fg=#c0caf5,bold]#{?#{e|/:#{client_width},170},#{=|32|…:@jmux_task}  #[default]#{=|22|…:session_name},#{=|16|…:session_name}}#[default]#[align=right]#{?#{e|/:#{client_width},120}, ^a f overview  x close pane  X close session  ,}` + tabs.String() + ` #[fg=#e0af68]#("$JMUX_PREVIEW_BIN" status) `
}

func styleDesk(session, shell, title string) error {
	status := "#[bg=#283457,fg=#7aa2f7,bold] jmux #[default]  #[fg=#c0caf5,bold]#{@jmux_task}#[default]   #{session_name}#[align=right]#{W:  #I #W  ,#[bg=#283457,fg=#7aa2f7,bold]  #I #W  #[default]}  "
	if os.Getenv("JMUX_PREVIEW_BIN") != "" {
		status = previewStatus()
		if err := tmux.Run("set-option", "-w", "-t", shell, "@jmux_view", "solo"); err != nil {
			return err
		}
	}
	if err := tmux.Run("set-option", "-t", session, "@jmux_task", strings.ReplaceAll(title, "#", "##"), ";",
		"set-option", "-t", session, "status", "on", ";",
		"set-option", "-t", session, "status-position", "top", ";",
		"set-option", "-t", session, "status-style", "bg=#16161e,fg=#8994b8", ";",
		"set-option", "-t", session, "status-format[0]", status, ";",
		"set-option", "-t", session, "base-index", "1", ";",
		"move-window", "-r", "-t", session); err != nil {
		return err
	}
	if err := tmux.Run("set-option", "-w", "-t", shell, "pane-border-status", "top", ";",
		"set-option", "-w", "-t", shell, "pane-border-format", " #[fg=#{?pane_active,#7aa2f7,#a9b1d6},bold]#{?@jmux_label,#{@jmux_label},#{pane_current_command}}#[default] ", ";",
		"set-option", "-w", "-t", shell, "pane-active-border-style", "fg=#7aa2f7", ";",
		"set-option", "-w", "-t", shell, "pane-border-style", "fg=#343b58"); err != nil {
		return err
	}
	return role(shell, "shell", "Shell  /  Tests")
}

func providerName(s string) string {
	if s == "claude" {
		return "Claude"
	}
	return "Codex"
}

func role(id, name, label string) error {
	return tmux.Run("set-option", "-p", "-t", id, "@jmux_role", name, ";", "set-option", "-p", "-t", id, "@jmux_label", label)
}

func SwitchView(args []string) error {
	if len(args) != 2 {
		return errors.New("view requires an action and tmux client")
	}
	info, err := tmux.Output("display-message", "-p", "-c", args[1], "#{session_name}\t#{session_path}")
	if err != nil {
		return err
	}
	name, path, ok := strings.Cut(info, "\t")
	if !ok {
		return errors.New("no active session")
	}
	e := entry{session: name, path: canonical(path)}
	if err = deskAction(e, args[0], args[1]); err != nil {
		message := clean(err.Error())
		if errors.Is(err, context.DeadlineExceeded) {
			message = "view switch timed out · see events.jsonl"
		}
		return tmux.Run("display-message", "-c", args[1], "jmux · "+strings.ReplaceAll(message, "#", "##"))
	}
	return nil
}

func deskAction(e entry, action, client string) (result error) {
	switch action {
	case "editor", "diff", "implement", "reviewer", "lazygit":
	default:
		return errors.New("unknown workspace view")
	}
	start := time.Now()
	diagnostic.Record("view.start", time.Time{}, nil, "view", action)
	defer func() { diagnostic.Record("view.end", start, result, "view", action) }()
	var editor string
	if err := focusView(e, action, client, &editor); err != nil || editor == "" {
		return err
	}
	return switchEditorTab(editor, action == "diff")
}

func deskIdentity(e entry) (string, string, error) {
	target := "=" + e.session + ":"
	info, err := tmux.Output("display-message", "-p", "-t", target, "#{session_id}\t#{@jmux_implementer}\t#{session_path}")
	if err != nil {
		return "", "", err
	}
	parts := strings.SplitN(info, "\t", 3)
	if len(parts) != 3 || !provider.Supported(parts[1]) || canonical(parts[2]) != e.path {
		return "", "", errors.New("select a session created in the preview")
	}
	return parts[0], parts[1], nil
}

// Focus the editor before waiting for plugins. Slow startup must not hold the
// view lock or pull a client back after it has moved to another window.
func focusView(e entry, action, client string, editor *string) error {
	session, agent, err := deskIdentity(e)
	if err != nil {
		return err
	}
	// tmux runs view shortcuts in parallel. Lock through discovery and role assignment.
	if root := os.Getenv("JMUX_STATE_DIR"); root != "" {
		start := time.Now()
		lock, err := lockViews(root)
		diagnostic.Record("view.lock", start, err, "session", session)
		if err != nil {
			return err
		}
		defer cleanup.Close(lock)
	}
	panes, err := deskPanes(session)
	if err != nil {
		return err
	}
	ids := panes.ids
	pane := ids[action]
	switch action {
	case "implement", "reviewer":
		pane, err = panes.showAgents(e.path, otherAgent(agent), action == "reviewer")
	case "editor", "diff":
		pane = ids["editor"]
		fresh := pane == ""
		if fresh {
			pane, err = createEditor(session, e.path)
		}
		if !fresh || action == "diff" {
			*editor = pane
		}
	case "lazygit":
		if pane == "" {
			if _, err := exec.LookPath("lazygit"); err != nil {
				return err
			}
			pane, err = tmux.Output("new-window", "-d", "-P", "-F", "#{pane_id}", "-t", session+":", "-c", e.path, "-n", "LazyGit", "lazygit")
			if err == nil {
				err = role(pane, "lazygit", "LazyGit")
			}
		}
	default:
		return errors.New("unknown workspace view")
	}
	if err != nil {
		return err
	}
	if os.Getenv("JMUX_PREVIEW_BIN") != "" {
		view := map[string]string{"editor": "nvim", "diff": "diff", "lazygit": "git", "implement": "solo", "reviewer": "solo"}[action]
		if action == "reviewer" && pane != ids["implement"] {
			view = "pair"
		}
		if err = tmux.Run("set-option", "-t", session, "status-format[0]", previewStatus()); err != nil {
			return err
		}
		if *editor == "" {
			err = tmux.Run("set-option", "-w", "-t", pane, "@jmux_view", view)
		}
		if err != nil {
			return err
		}
	}
	err = tmux.Run("switch-client", "-c", client, "-t", pane, ";", "select-pane", "-t", pane)
	diagnostic.Record("view.focus", time.Time{}, err, "session", session, "pane", pane, "view", action)
	return err
}

const editorSwitch = `(function()
    local api = vim.api
    if api.nvim_get_mode().mode ~= "n" then return "return Neovim to normal mode first" end
    local want = %t
    local current = api.nvim_get_current_tabpage()
    local function review(tab)
        local lifecycle = package.loaded["codediff.ui.lifecycle"]
        return lifecycle and lifecycle.get_session(tab) ~= nil or false
    end
    if not vim.g.jmux_tab_watch and vim.env.TMUX_PANE then
        vim.g.jmux_tab_watch = true
        api.nvim_create_autocmd("TabEnter", { callback = function()
            vim.schedule(function()
                local view = review(api.nvim_get_current_tabpage()) and "diff" or "nvim"
                vim.system({"tmux","set-option","-w","-t",vim.env.TMUX_PANE,"@jmux_view",view})
            end)
        end })
    end
    if review(current) == want then return "" end
    if want then vim.g.jmux_edit_tab = current end
    local last = vim.g.jmux_edit_tab
    if not want and last and api.nvim_tabpage_is_valid(last) and not review(last) then
        api.nvim_set_current_tabpage(last)
        return ""
    end
    for _,tab in ipairs(api.nvim_list_tabpages()) do
        if review(tab) == want then api.nvim_set_current_tabpage(tab) return "" end
    end
    if want and vim.fn.exists(":CodeDiff") == 0 then return "CodeDiff is not installed" end
    vim.cmd(want and "CodeDiff" or "tabnew")
    return ""
end)()`

func createEditor(session, path string) (string, error) {
	if _, err := exec.LookPath("nvim"); err != nil {
		return "", err
	}
	dir := os.Getenv("JMUX_STATE_DIR")
	if dir == "" {
		dir = os.TempDir()
	}
	socket := filepath.Join(dir, "jmux-"+store.NewID()[:16]+".sock")
	pane, err := tmux.Output("new-window", "-d", "-P", "-F", "#{pane_id}", "-t", session+":", "-c", path, "-n", "Neovim", "nvim", "--listen", socket)
	if err != nil {
		return "", err
	}
	if err = role(pane, "editor", "Neovim"); err != nil {
		return "", err
	}
	return pane, tmux.Run("set-option", "-p", "-t", pane, "@jmux_socket", socket, ";", "set-option", "-w", "-t", pane, "@jmux_view", "nvim")
}

func switchEditorTab(pane string, diff bool) error {
	socket, err := tmux.Output("show-options", "-pqv", "-t", pane, "@jmux_socket")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for {
		if _, err = os.Stat(socket); err == nil {
			break
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
	expr := "luaeval('" + strings.ReplaceAll(fmt.Sprintf(editorSwitch, diff), "\n", " ") + "')"
	result, err := command.OutputContext(ctx, "nvim", "--server", socket, "--remote-expr", expr)
	if err != nil {
		return err
	}
	if result != "" {
		return errors.New(result)
	}
	view := "nvim"
	if diff {
		view = "diff"
	}
	return tmux.Run("set-option", "-w", "-t", pane, "@jmux_view", view)
}

func lockViews(root string) (*os.File, error) {
	lock, err := os.OpenFile(filepath.Join(root, "views.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		cleanup.Close(lock)
		return nil, err
	}
	return lock, nil
}
