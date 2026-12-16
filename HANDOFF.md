# Engineering handoff

## 17 December 2026

The initial Go implementation replaces the Python Fleet prototype in the daily path when installed. The original dotfiles keep personal pins, keybindings, environment setup, provider preferences and a rollback path. Keep personal paths and work data out of this repository.

The goal is to give direction once and spend attention on decisions, verification, review and shipping. Avoid stale notifications and focus stealing. Support multiple simultaneous providers per worktree. Preserve human authorship on commits, with no generated agent credits. An agent finishing a turn means only that a response is available.

### Current state

The Go implementation was already untracked at pickup. Inspect `git status --short -uall` alongside the diff. The user deferred the commit workflow until the handoff is complete. Nothing was staged, committed or installed.

Start at [AGENTS.md](AGENTS.md) for the package map. Each feature owns its behavior, queries and Go tests. Command dispatch lives in `cmd/jmux`. The picker and pane routing share one queue order. Prefer names, simple control flow and executable examples over comments.

`jmux check` now records Git fingerprints before and after execution. `jmux log` compares them from the original directory. The additive `check_inputs` table leaves the Fleet `runs` schema intact. Old checks remain readable with unknown inputs. Fingerprinting stays off the picker and status paths. It reads all non-ignored untracked files, so large generated trees can be expensive. Ignored files, environment changes and edits reverted between reads can escape detection. Logs remain editable.

### Claude review follow-up

- Hooks now track concurrent permission requests by agent in the existing tool field, preserve the pane registration across Claude resume events and route StopFailure to the pending queue. Only top-level stops create replies. The [Claude reference](https://code.claude.com/docs/en/hooks#interrupt) lists Interrupt from 2.1.335 and [Codex](https://learn.chatgpt.com/docs/hooks#interrupt) also supports it. Kept both registrations. Installed versions were Claude Code 2.1.348 and Codex CLI 0.178.0. Existing Codex hook users should compare their configuration with `jmux hooks codex` for SubagentStop.
- A short-lived supervisor watches the runner's pipe and terminates the command group on EOF. A cancelled retry preserves earlier failures. If a final SQLite write fails, the CLI retains the command exit status, warns and queues a private result for replay. Recovery depends on writable state storage. Deliberately detached processes can escape process group cleanup.
- Input capture has a separate 30-second budget per snapshot, configurable with `JMUX_INPUT_TIMEOUT`. Changed submodules and untracked nested checkouts contribute their own Git state. Timeouts warn and produce unknown inputs.
- Workspace setup reads the primary worktree from Git, fetches the remote default HEAD and resolves collisions before creating a worktree. It can still leave a usable checkout if a later tmux command fails. The example popup stays open on error. The reported invalid-byte panic did not reproduce on Go 1.27.5. Search now consumes the matched substring directly, with a regression test.

### Verification

The pre-review baseline passed 11 integration tests. Focused tests reproduced missed permissions, lost resume tracking, a forced SQLite lock changing exit 17 to 1, a cancelled retry hiding a failure, a child outliving the runner, slow and nested Git inputs returning unknown, and branch creation from a bare repo failing. The private popup test verified error retention and Ctrl-c dismissal. A separate test caught stale running history after SIGKILL outside tmux.

Ran `gofmt`, focused Go and integration tests, `git diff --check` and final `make verify`. Formatting, vet, Go tests, build, all 20 isolated integration tests and module verification passed. History and pane refresh now both mark dead runners interrupted. The 25-worktree fixture had a 53 ms median list time in the final run.

Real Claude and Codex events still need validation after trust review. The suite uses dummy providers. Daily picker latency and fingerprint cost on large repositories remain unmeasured.

**Next work**

1. Discover repo-specific instructions and test recipes from project files and CI. Start with a temporary repo containing AGENTS.md, a Makefile and a CI workflow. Test that discovery identifies the verification command and cites its source without executing it. Then distinguish missing checks, stale evidence and hung jobs.
2. Run independent read-only reviews against one snapshot for local changes and PRs. Preserve disagreements, combine duplicates, link findings to the editor and invalidate obsolete findings.
3. Add editable ticket intake, durable task handoffs and explicit commit and PR preparation. Keep migrations advisory unless the user's policy changes. Keep publishing and destructive cleanup explicit.

**Working agreements** — read AGENTS.md, inspect the working tree, reproduce the last result and update this file with decisions, risks, evidence and the next test before finishing. No daemon is required at this stage.
