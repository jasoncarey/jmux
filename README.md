# jmux

Keyboard-first worktree and agent management for tmux. Open a repo, start work, and jump directly to
an approval, failed check or unread reply. A reply never counts as a successful test.

## Build and try

Developed on macOS with Go 1.27.5, a C compiler for SQLite, Git, tmux and Neovim. Install Claude
Code or Codex separately.

```sh
make build
./bin/jmux --help
make verify
```

Run `./bin/jmux` inside tmux. For persistent bindings put the binary on the tmux server's PATH and
use [the example configuration](integrations/jmux.conf). Merge its status segment into any existing
status format. Add absolute paths or paths starting with `~/` to `~/.config/jmux/pins`, one repo per
line. Pins, open sessions and the current pane's repo feed the picker.

### Ask Claude

Open `jmux dashboard` inside tmux. With the example bindings, Ctrl-F or Prefix f opens the
dashboard. Ctrl-F takes precedence over applications running inside tmux.

1. In **Agents**, press Ctrl-N. Type to filter projects, move with Ctrl-J/K and press Enter.
2. Ask your question in Claude. Esc hides the chat and returns to Agents. Press Esc again
   to return to your work while Claude continues.
3. Reopen the dashboard to read the reply. Ctrl-L expands the preview. Enter reopens the same
   chat for follow-ups. Ctrl-X on the question row closes it immediately. Saved conversations
   remain available in **Conversations**.

Each question gets a separate tmux session in the repo's base checkout. A linked worktree
selection resolves to its base. jmux leaves the current branch and files in place and does
not fetch updates. Claude receives instructions to investigate without making changes. Its
normal permissions still apply.

### Workspace picker

Run `jmux` or `jmux picker` to open the picker. Ctrl-N here creates a worktree. In the
dashboard, Ctrl-N asks a question in Agents or pins a repo in Projects.

| Input | Behaviour |
| --- | --- |
| Prefix Shift-F | Open the picker. Filter by session, branch or provider state. Enter opens the workspace or jumps to its pending pane. Ctrl-g refreshes. Errors stay visible until you dismiss the popup with Ctrl-c. |
| Ctrl-n | Enter a new branch based on the remote default. Creates a worktree at `~/dev/wt/<repo>/<label>` and a session with editor, agent and shell windows. |
| Ctrl-r, Ctrl-x, Ctrl-d | Rename, close a session or remove a linked worktree. Close and removal require typing yes. Git refuses dirty removals. |
| Prefix a | Visit the next request or failure, then new replies. Already visited actions stay available. |
| Prefix A | Dismiss one item in the current pane. This never approves an agent action. |

jmux supports linked worktrees of bare repositories. If another repository already uses the target
worktree path, jmux adds a short path hash to the repo directory name. Session names get a similar
suffix on collision.

### Track providers

`jmux run claude` and `jmux run codex` register a run inside tmux. Claude gets inline hook settings.
Use Claude Code 2.1.335 or later for
[Interrupt support](https://code.claude.com/docs/en/hooks#interrupt). For Codex inspect
`jmux hooks codex`, merge the definitions into your user hooks file without replacing other hooks,
then review in `/hooks`. Unconfirmed means the CLI has launched but jmux hasn't received a usable
hook. Existing agents are never silently adopted.

Only a top-level turn can produce an unread reply. Focus clears a reply. A subagent permission
request flags the parent pane until the requesting agent makes progress, stops, the turn ends or you
dismiss the alert. Claude API failures appear under Prefix a. Switching conversations with `/resume`
keeps the same pane registered.

### Find the project's checks

Run `jmux inspect` anywhere in a Git worktree. Use `jmux inspect --json` for agents. The report
lists instruction files, candidate checks, each command's source locations and the latest matching
local evidence. Discovery reads files without running their commands or evaluating Makefiles.

jmux looks for literal commands in root-level AGENTS.md, CLAUDE.md, CONTRIBUTING.md and README.md,
common verification targets in Makefiles, and simple GitHub Actions `run` steps. It recognizes
common Make, Go, Cargo, pytest and JavaScript checks. It scans literal and folded YAML blocks one
line at a time. Treat the results as suggestions. Commands split across lines, shell expressions, CI
matrices, working-directory overrides and nested project instructions need manual review.

Source files can link to other files inside the worktree. When an optional source is unreadable, a
link escapes the worktree or a line exceeds the 1 MiB buffer, inspection continues. Look for
warnings on stderr in text mode or in the optional `warnings` array in JSON.

Run a chosen command from the worktree root with `jmux check`. For example, in this repo use
`jmux check -- make verify`, then run `jmux inspect` again. Evidence matches the exact command and
physical directory, including when you enter through a symlink. An aggregate check doesn't give
separate credit to its dependencies.

| Status | Meaning |
| --- | --- |
| `missing` | No matching wrapped check was recorded. |
| `exit 0` | The latest check succeeded and its recorded Git inputs match. |
| `stale` or `unknown` | The check exited zero but inputs changed or couldn't be compared. |
| `running` or `overdue` | The runner is live. Overdue means the recorded time limit has elapsed, which can include cleanup or fingerprinting. |
| `failed`, `timeout` or `interrupted` | Inspect the check's log before retrying. |

The inspection command's own exit status reports whether the report was generated successfully. Read
each check's status to evaluate the evidence.

### Check evidence

```sh
jmux check --timeout 120 -- go test ./...
jmux log
jmux log <id>
```

Checks run without interactive input. The default deadline is 300 seconds. Timeout signals the
process group and returns 124. The runner saves command arguments, working directory, starting HEAD,
exit status, elapsed time and raw output locally. Keep secrets out of commands and logs.

A separate supervisor stops the command group if the runner dies. Cancelling a retry leaves its
previous failure pending. If the final database write fails, jmux warns on stderr, preserves the
command's exit status and saves a pending result in the state directory for recovery on the next
database-backed command.

Run `jmux log` from the check's original directory to compare the checkout with the recorded inputs.
jmux fingerprints HEAD, staged changes, unstaged changes and non-ignored untracked files across the
whole worktree before and after each check. It descends into changed submodules and untracked Git
worktrees. Each capture has a separate time budget. A timeout prints a warning and leaves the
command's exit status intact.

| Log message | Meaning |
| --- | --- |
| `inputs match` | Both recorded fingerprints match the current checkout. |
| `inputs changed` | The checkout differs from the one checked. Rerun the check. |
| `inputs changed during check` | The starting and ending fingerprints differ, even if the command exited zero. |
| `inputs unknown` | A comparison is unavailable, for example with older logs, outside Git or when reading a log by ID from another directory. |

Only wrapped checks are observed. Fingerprints exclude ignored files and the environment. They can
miss transient changes between reads. Local logs are editable, and a zero exit alone cannot
establish coverage.

### Keep a private ticket and handoff

```sh
jmux task new API-42
jmux task edit API-42
jmux task handoff API-42
jmux task show API-42
jmux task list
```

Run these from anywhere in the worktree. The first three open `VISUAL`, `EDITOR` or `nvim` in that
order. Use a single executable name or path. Append `--stdin` to supply the full note directly, for
example `jmux task new API-42 --stdin < ~/ticket.md`. Notes accept up to 1 MiB of UTF-8 text.

Use the ticket for scope and acceptance criteria. Append a handoff with decisions, commands actually
run, unresolved issues and the next test. `show` prints the latest ticket and all handoffs in order.
The local SQLite database keeps previous revisions. If an editor draft fails validation, jmux keeps
the original file in the private state directory and prints its path. A conflicting database edit
also leaves a recovery draft. Tasks follow the physical worktree path, so moving a worktree changes
which tasks you see. Keep secrets out of notes.

### Archive conversations for a task

Create the task first. In tmux, put `--task` before the provider name to opt in for that run. A
plain `jmux run` leaves archiving off.

```sh
jmux run --task API-42 claude
jmux run --task API-42 codex
jmux transcript list API-42
jmux transcript search 'retry' API-42
jmux transcript show 1
```

Use the numeric ID from the first column with `show` to print the saved JSONL. Search matches
literal, case-sensitive text in the raw records. Omit the task from `list` or `search` to see
matches across the current physical worktree. After `/clear`, a new provider session ID gets its own
record. Resuming the same session for the same task extends its original record.

jmux uses the `transcript_path` supplied by
[Claude Code hooks](https://code.claude.com/docs/en/hooks) or
[Codex hooks](https://learn.chatgpt.com/docs/hooks). It reads regular `.jsonl` files under
`~/.claude/projects` or `~/.codex/sessions`, respecting `CLAUDE_CONFIG_DIR` and `CODEX_HOME`.

jmux saves complete UTF-8 JSONL files up to 32 MiB on top-level `Stop`, `SessionEnd` and
`SessionStart` after `/clear`. Prompt and tool activity stays out of the archive until the next
capture. Missing hooks, incomplete writes, timeouts and rewritten files can leave an older copy.
Check the archive before deleting provider history.

**The archive can contain secrets**, including prompts, tool output and earlier turns from a resumed
session. Copies persist in the local SQLite database without encryption or automatic expiry, even
after pane or provider cleanup. Use an absolute, private state directory outside the worktree. jmux
omits the archive from review inputs and preparation drafts.

### Review a snapshot

```sh
jmux review -- reviewer-a reviewer-b
jmux review --json --base origin/main --head topic -- reviewer-a reviewer-b
```

Replace the names with two or more trusted adapter executables installed outside the checkout. These
are user-supplied programs. jmux never selects a provider implicitly. With `--base`, jmux compares
the merge base to `--head` (default `HEAD`) using local Git refs. It leaves the active branch alone.
Without `--base`, the input includes staged and unstaged diffs and **non-ignored untracked files**.
Untracked nested Git checkouts are skipped. Review their contents separately. Check for private data
before using an adapter that sends inputs elsewhere.

If tracked submodules have modified or untracked files, local input and the JSON report list their
paths in `dirty_submodules`. Review those files separately. Matching parent snapshots still yield
`unknown` freshness and a nonzero exit because nested edits can leave the parent diff unchanged. A
change to the submodule commit alone is captured normally.

Each adapter runs concurrently with private scratch space, a separate home and only `PATH`, `HOME`
and `TMPDIR` supplied. macOS `/usr/bin/sandbox-exec` restricts file writes to scratch space and
blocks reading file contents under the live checkout. There is no unsandboxed fallback. Other file
reads and network access remain possible. Use trusted adapters only.

Each adapter reads the same JSON bytes on stdin. Local input contains `head`, `staged`, `unstaged`
and `untracked`. Each untracked entry has a path, Git mode and content. Links contain their target
and non-UTF-8 bytes use `"encoding":"base64"`. PR input contains `head`, `base`, `merge_base` and
`patch`. The serialized snapshot limit is 32 MiB. The adapter must exit zero and write a single JSON
object of at most 1 MiB to stdout.

```json
{"findings":[{"path":"internal/example.go","line":12,"message":"Handle the empty result before indexing."}]}
```

Use relative paths, one-based lines and single-line messages. Return `{"findings":[]}` for no
findings. Exact duplicates combine reviewer names. Different messages remain separate. PR paths must
name a file at the captured head commit. Invalid findings cause a nonzero exit and valid findings
from the same reply remain available. Text output works with Neovim quickfix. Save stdout outside
the checkout and use `nvim -q <file>`. Links open the current checkout, so check the reviewed
revision before editing. PR locations that conflict with local directories or unsafe links appear on
stderr instead of in quickfix. JSON includes those findings.

jmux rechecks the snapshot after the last reviewer finishes. A change marks every reply stale.
Failed comparisons yield unknown freshness. Transient edits between captures can escape detection.
`--timeout SEC` sets the shared reviewer deadline (default 300 seconds). A failed adapter, stale
snapshot or unknown freshness returns nonzero and preserves available findings. Exit zero only
reports that the replies were collected against matching inputs. Human review is still required.

### Prepare a commit or pull request

`jmux prepare commit` prints a commented commit template for staged files.
`jmux prepare pr origin/main` prints an editable Markdown draft for commits on HEAD since the merge
base. Both include the current checkout's check evidence and flag changes outside the selected diff.
Verify that the checks cover what you plan to ship. SQL files and common migration directories
trigger an advisory.

Review and edit the output before using it. These commands omit private task notes and never stage,
commit, push, publish, apply migrations or clean up a worktree.

### Configuration

| Variable | Purpose |
| --- | --- |
| `JMUX_PROVIDER` | Default provider, claude or codex. |
| `JMUX_INPUT_TIMEOUT` | Fingerprint budget per capture, including nested repositories. Defaults to `30s`. For a large checkout try `2m`. |
| `JMUX_PINS` | Alternate pins file. |
| `JMUX_STATE_DIR` | Private SQLite and log directory. Defaults to `$XDG_STATE_HOME/jmux` or `~/.local/state/jmux`. |
| `JMUX_WORKTREE` | Optional executable receiving the selected directory, branch (empty for open) and tmux client as separate arguments. It owns checkout setup and session switching. |

## Development

Start at [CLI dispatch](cmd/jmux/cli.go). Each feature lives with its tests under `internal/`. See
[AGENTS.md](AGENTS.md) for package ownership and the change workflow. Bubble Tea v2 provides
terminal input and rendering. SQLite stores hook state and check history across processes. Module
versions are locked in go.mod and go.sum.

Run `make test` for vet and Go tests. `make integration` builds a local executable and drives a
private tmux server through a real PTY. Python 3 is used only by this test harness. It supplies fake
providers and an isolated HOME. No model credentials or live tmux sessions are required.
