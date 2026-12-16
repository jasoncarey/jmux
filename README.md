# jmux

Keyboard-first worktree and agent management for tmux. Open a repo, start work, and jump directly to an approval, failed check or unread reply. A reply never counts as a successful test.

## Build and try

Developed on macOS with Go 1.27.5, a C compiler for SQLite, Git, tmux and Neovim. Install Claude Code or Codex separately.

```sh
make build
./bin/jmux --help
make verify
```

Run `./bin/jmux` inside tmux. For persistent bindings put the binary on the tmux server's PATH and use [the example configuration](integrations/jmux.conf). Merge its status segment into any existing status format. Add absolute paths or paths starting with `~/` to `~/.config/jmux/pins`, one repo per line. Pins, open sessions and the current pane's repo feed the picker.

| Input | Behaviour |
| --- | --- |
| Prefix f | Filter by session, branch or provider state. Enter opens the workspace or jumps to its pending pane. Ctrl-g refreshes. Errors stay visible until you dismiss the popup with Ctrl-c. |
| Ctrl-n | Enter a new branch based on the remote default. Creates a worktree at `~/dev/wt/<repo>/<label>` and a session with editor, agent and shell windows. |
| Ctrl-r, Ctrl-x, Ctrl-d | Rename, close a session or remove a linked worktree. Close and removal require typing yes. Git refuses dirty removals. |
| Prefix a | Visit the next request or failure, then new replies. Already visited actions stay available. |
| Prefix A | Dismiss one item in the current pane. This never approves an agent action. |

jmux supports linked worktrees of bare repositories. If another repository already uses the target worktree path, jmux adds a short path hash to the repo directory name. Session names get a similar suffix on collision.

### Track providers

`jmux run claude` and `jmux run codex` register a run inside tmux. Claude gets inline hook settings. Use Claude Code 2.1.335 or later for [Interrupt support](https://code.claude.com/docs/en/hooks#interrupt). For Codex inspect `jmux hooks codex`, merge the definitions into your user hooks file without replacing other hooks, then review in `/hooks`. Unconfirmed means the CLI has launched but jmux hasn't received a usable hook. Existing agents are never silently adopted.

Only a top-level turn can produce an unread reply. Focus clears a reply. A subagent permission request flags the parent pane until the requesting agent makes progress, stops, the turn ends or you dismiss the alert. Claude API failures appear under Prefix a. Switching conversations with `/resume` keeps the same pane registered.

### Find the project's checks

Run `jmux inspect` anywhere in a Git worktree. Use `jmux inspect --json` for agents. The report lists instruction files, candidate checks, each command's source locations and the latest matching local evidence. Discovery reads files without running their commands or evaluating Makefiles.

jmux looks for literal commands in root-level AGENTS.md, CLAUDE.md, CONTRIBUTING.md and README.md, common verification targets in Makefiles, and simple GitHub Actions `run` steps. It recognizes common Make, Go, Cargo, pytest and JavaScript checks. It scans literal and folded YAML blocks one line at a time. Treat the results as suggestions. Commands split across lines, shell expressions, CI matrices, working-directory overrides and nested project instructions need manual review.

Source files can link to other files inside the worktree. When an optional source is unreadable, a link escapes the worktree or a line exceeds the 1 MiB buffer, inspection continues. Look for warnings on stderr in text mode or in the optional `warnings` array in JSON.

Run a chosen command from the worktree root with `jmux check`. For example, in this repo use `jmux check -- make verify`, then run `jmux inspect` again. Evidence matches the exact command and physical directory, including when you enter through a symlink. An aggregate check doesn't give separate credit to its dependencies.

| Status | Meaning |
| --- | --- |
| `missing` | No matching wrapped check was recorded. |
| `exit 0` | The latest check succeeded and its recorded Git inputs match. |
| `stale` or `unknown` | The check exited zero but inputs changed or couldn't be compared. |
| `running` or `overdue` | The runner is live. Overdue means the recorded time limit has elapsed, which can include cleanup or fingerprinting. |
| `failed`, `timeout` or `interrupted` | Inspect the check's log before retrying. |

The inspection command's own exit status reports whether the report was generated successfully. Read each check's status to evaluate the evidence.

### Check evidence

```sh
jmux check --timeout 120 -- go test ./...
jmux log
jmux log <id>
```

Checks run without interactive input. The default deadline is 300 seconds. Timeout signals the process group and returns 124. The runner saves command arguments, working directory, starting HEAD, exit status, elapsed time and raw output locally. Keep secrets out of commands and logs.

A separate supervisor stops the command group if the runner dies. Cancelling a retry leaves its previous failure pending. If the final database write fails, jmux warns on stderr, preserves the command's exit status and saves a pending result in the state directory for recovery on the next database-backed command.

Run `jmux log` from the check's original directory to compare the checkout with the recorded inputs. jmux fingerprints HEAD, staged changes, unstaged changes and non-ignored untracked files across the whole worktree before and after each check. It descends into changed submodules and untracked Git worktrees. Each capture has a separate time budget. A timeout prints a warning and leaves the command's exit status intact.

| Log message | Meaning |
| --- | --- |
| `inputs match` | Both recorded fingerprints match the current checkout. |
| `inputs changed` | The checkout differs from the one checked. Rerun the check. |
| `inputs changed during check` | The starting and ending fingerprints differ, even if the command exited zero. |
| `inputs unknown` | A comparison is unavailable, for example with older logs, outside Git or when reading a log by ID from another directory. |

Only wrapped checks are observed. Fingerprints exclude ignored files and the environment. They can miss transient changes between reads. Local logs are editable, and a zero exit alone cannot establish coverage.

### Configuration

| Variable | Purpose |
| --- | --- |
| `JMUX_PROVIDER` | Default provider, claude or codex. |
| `JMUX_INPUT_TIMEOUT` | Fingerprint budget per capture, including nested repositories. Defaults to `30s`. For a large checkout try `2m`. |
| `JMUX_PINS` | Alternate pins file. |
| `JMUX_STATE_DIR` | Private SQLite and log directory. Defaults to `$XDG_STATE_HOME/jmux` or `~/.local/state/jmux`. |
| `JMUX_WORKTREE` | Optional executable receiving the selected directory, branch (empty for open) and tmux client as separate arguments. It owns checkout setup and session switching. |

## Development

Start at [CLI dispatch](cmd/jmux/cli.go). Each feature lives with its tests under `internal/`. See [AGENTS.md](AGENTS.md) for package ownership and the change workflow. Bubble Tea v2 provides terminal input and rendering. SQLite stores hook state and check history across processes. Module versions are locked in go.mod and go.sum.

Run `make test` for vet and Go tests. `make integration` builds a local executable and drives a private tmux server through a real PTY. Python 3 is used only by this test harness. It supplies fake providers and an isolated HOME. No model credentials or live tmux sessions are required. See [HANDOFF.md](HANDOFF.md) before continuing development.
