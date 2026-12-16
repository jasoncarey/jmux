# Engineering handoff

## 17 December 2026

The initial Go implementation replaces the Python Fleet prototype in the daily path when installed. The original dotfiles keep personal pins, keybindings, environment setup, provider preferences and a rollback path. Keep personal paths and work data out of this repository.

The goal is to give direction once and spend attention on decisions, verification, review and shipping. Avoid stale notifications and focus stealing. Support multiple simultaneous providers per worktree. Preserve human authorship on commits, with no generated agent credits. An agent finishing a turn means only that a response is available.

### Current state

The initial implementation is committed at `9b50a2f`. The checkout was clean before inspection work. The new changes are unstaged, including new files under `internal/inspect` and `internal/check`. The commit workflow remains deferred.

Start at [AGENTS.md](AGENTS.md) for the package map. Each feature owns its behavior, queries and Go tests. Command dispatch lives in `cmd/jmux`. The picker and pane routing share one queue order. Prefer names, simple control flow and executable examples over comments.

`jmux check` now records Git fingerprints before and after execution. `jmux log` compares them from the original directory. The additive `check_inputs` table leaves the Fleet `runs` schema intact. Old checks remain readable with unknown inputs. Fingerprinting stays off the picker and status paths. It reads all non-ignored untracked files, so large generated trees can be expensive. Ignored files, environment changes and edits reverted between reads can escape detection. Logs remain editable.

### Repository inspection

Use `jmux inspect` or `jmux inspect --json` from any directory in a worktree. It reads root-level instructions, Make targets and simple GitHub Actions steps, lists candidate checks with source lines and shows the latest exact command run from that root. Discovery never executes a recipe. Candidates can include examples. Read the source before choosing which checks to run. Shell expansions, CI matrices, working-directory overrides and nested instructions need manual review.

`internal/inspect` owns discovery and output. `internal/check` owns the evidence comparison and shares record loading with `jmux log`. One Git fingerprint is captured on demand per report. A zero exit needs matching inputs to appear current. The additive `check_limits` table records new deadlines. An overdue runner can still be cleaning up or hashing inputs. Older runs have no known limit.

Checks, history and inspection now use physical paths. Older records saved with a symlink spelling were left untouched because an alias can be retargeted. They remain accessible by ID. Discovery follows in-tree source links and reports skipped sources and oversized lines on stderr or in JSON `warnings`. GitHub Actions literal and folded block headers accept indentation, chomping and trailing comments. Discovery still treats each command line separately.

### Claude review follow-up

- Hooks now track concurrent permission requests by agent in the existing tool field, preserve the pane registration across Claude resume events and route StopFailure to the pending queue. Only top-level stops create replies. The [Claude reference](https://code.claude.com/docs/en/hooks#interrupt) lists Interrupt from 2.1.335 and [Codex](https://learn.chatgpt.com/docs/hooks#interrupt) also supports it. Kept both registrations. Installed versions were Claude Code 2.1.348 and Codex CLI 0.178.0. Existing Codex hook users should compare their configuration with `jmux hooks codex` for SubagentStop.
- A short-lived supervisor watches the runner's pipe and terminates the command group on EOF. A cancelled retry preserves earlier failures. If a final SQLite write fails, the CLI retains the command exit status, warns and queues a private result for replay. Recovery depends on writable state storage. Deliberately detached processes can escape process group cleanup.
- Input capture has a separate 30-second budget per snapshot, configurable with `JMUX_INPUT_TIMEOUT`. Changed submodules and untracked nested checkouts contribute their own Git state. Timeouts warn and produce unknown inputs.
- Workspace setup reads the primary worktree from Git, fetches the remote default HEAD and resolves collisions before creating a worktree. It can still leave a usable checkout if a later tmux command fails. The example popup stays open on error. The reported invalid-byte panic did not reproduce on Go 1.27.5. Search now consumes the matched substring directly, with a regression test.

### Verification

The baseline `make verify` passed all 20 integration tests. The new CLI fixture first failed on the missing command, then caught duplicate Makefile citations on a case-insensitive filesystem. Focused tests also caught Make variable assignments being interpreted as targets and missing revision metadata in older rows. Fixed all three.

Reproduced all four inspection review findings before fixing them. The symlinked checkout test explicitly sets `PWD`. Source fixtures include in-tree and escaping links, a non-directory workflows path, YAML block variants and a command after a line larger than 1 MiB. Both text and JSON retain partial results and warn. A simulated live PID with an elapsed deadline exercises overdue reporting.

Ran `gofmt`, `go test ./internal/inspect ./internal/check`, focused CLI tests, `git diff --check` and final `make verify`. Formatting, vet, Go tests, build, all 24 isolated integration tests and module verification passed.

Real Claude and Codex events still need validation after trust review. The suite uses dummy providers. Daily picker latency and fingerprint cost on large repositories remain unmeasured.

**Next work**

1. Run independent read-only reviews against one snapshot for local changes and PRs. Start with a temporary repo containing staged, unstaged and untracked changes. Give two dummy reviewers the same immutable inputs, edit the live checkout between replies and assert both results are flagged as stale. Preserve disagreements, combine duplicates and link findings to the editor.
2. Add editable ticket intake, durable task handoffs and explicit commit and PR preparation. Keep migrations advisory unless the user's policy changes. Keep publishing and destructive cleanup explicit.

**Working agreements** — read AGENTS.md, inspect the working tree, reproduce the last result and update this file with decisions, risks, evidence and the next test before finishing. No daemon is required at this stage.
