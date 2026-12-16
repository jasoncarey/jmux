# Engineering handoff

## 17 December 2026

The initial Go implementation replaces the Python Fleet prototype in the daily path when installed. The original dotfiles keep personal pins, keybindings, environment setup, provider preferences and a rollback path. Keep personal paths and work data out of this repository.

The goal is to give direction once and spend attention on decisions, verification, review and shipping. Avoid stale notifications and focus stealing. Support multiple simultaneous providers per worktree. Preserve human authorship on commits, with no generated agent credits. An agent finishing a turn means only that a response is available.

### Current state

The checkout was clean at `720c9cb` before this pass. Inspection is committed at `7bbc022`. The review, task and preparation changes are unstaged, including new packages in `internal/`. Nothing was committed or published.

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

### Snapshot reviews, tasks and preparation

`jmux review` gives two or more user-selected executables the same JSON bytes concurrently, then checks freshness for all replies together. The SHA-256 identifies the exact input. Review output goes to stdout as quickfix locations or JSON. It does not update check history or confer approval. Local input separates staged and unstaged diffs and includes non-ignored untracked files. PRs use a local merge base and head, with no checkout switch. PR freshness follows the selected commits. Editor links still point at the current checkout.

Use trusted adapters outside the worktree. The macOS sandbox blocks reading live checkout contents and restricts writes to private scratch space. Other reads and networking remain available. Review currently requires `/usr/bin/sandbox-exec` and a committed HEAD. No provider adapters ship with jmux. Snapshots stay in memory. The 32 MiB limit is applied to the serialized input, so large Git diffs can use more memory during capture. Dirty submodule internals need separate review. Transient edits can be missed.

`jmux task` stores ticket revisions and handoffs in the additive `task_notes` table keyed by physical worktree path, task ID and version. Moving or reusing paths affects which notes appear. The editor accepts one executable. `--stdin` accepts a complete replacement note. If SQLite rejects a save, jmux writes a private recovery draft and prints its path. Recovery depends on a writable state directory.

`jmux prepare commit` and `jmux prepare pr BASE` print drafts only. They reuse inspection evidence for the whole working tree, warn about additional changes and keep migrations advisory. Review the output before use. Task notes stay out of drafts. Staging, committing, publishing and cleanup remain explicit human actions.

### Verification

The baseline `make verify` passed all 20 integration tests. The new CLI fixture first failed on the missing command, then caught duplicate Makefile citations on a case-insensitive filesystem. Focused tests also caught Make variable assignments being interpreted as targets and missing revision metadata in older rows. Fixed all three.

Reproduced all four inspection review findings before fixing them. The symlinked checkout test explicitly sets `PWD`. Source fixtures include in-tree and escaping links, a non-directory workflows path, YAML block variants and a command after a line larger than 1 MiB. Both text and JSON retain partial results and warn. A simulated live PID with an elapsed deadline exercises overdue reporting.

Ran `gofmt`, `go test ./internal/inspect ./internal/check`, focused CLI tests, `git diff --check` and final `make verify`. Formatting, vet, Go tests, build, all 24 isolated integration tests and module verification passed.

Real Claude and Codex events still need validation after trust review. The suite uses dummy providers. Daily picker latency and fingerprint cost on large repositories remain unmeasured.

Started this pass with 24 passing integration tests. New CLI fixtures failed before dispatch was added. Focused tests also exposed a live checkout read, a bypass of the reply size limit and acceptance of unexpected JSON fields. Fixed all three. The local fixture edits an untracked file between replies, checks both stale flags and matches the shared input digest. The PR fixtures cover diverged refs, head movement with an unchanged patch and headless Neovim quickfix. Additional tests cover failed, invalid and timed-out reviewers, worktree-specific notes, editor failure, draft scope and advisory migrations.

The first full run caught a vet error in trailing JSON validation. After that fix all 30 tests passed. A further test reproduced lost drafts on concurrent edits. The regression now checks that a second CLI edit via stdin wins, the first edit reports a conflict and its draft survives with mode 0600.

Ran `gofmt`, focused Go and CLI tests, `go test -race ./internal/review` on the review unit tests, and `git diff --check`. Final `make verify` passed formatting, vet, Go tests, build, all 31 isolated integration tests and module verification. Only dummy reviewers and providers ran.

### Review and draft fixes

Reproduced all three reports against the unstaged implementation. A Git-reported `sub/` entry aborted local capture, validation deleted rejected editor drafts and a directory in the live checkout discarded the entire PR reply. Local snapshots now skip untracked nested repositories and still include ordinary subdirectory files. Changes inside skipped repositories do not affect review freshness.

On validation failure the original editor file stays in its private directory. The CLI prints its location. Tests compare the full bytes of rejected notes containing terminal escapes, an embedded carriage return, no content and more than 1 MiB. The saved ticket stays unchanged. This recovery applies to editor input. Callers supplying invalid stdin retain responsibility for their source.

PR reviewers now validate paths in one Git batch per reply against the captured head commit. Files at that commit survive local file and directory conflicts. Quickfix omits conflicting paths and prints their findings to stderr. JSON retains them. A bad finding still produces an error and nonzero exit, with valid findings from the same reply included. Paths absent at the head, including deleted files, cannot serve as PR finding locations.

Ran `gofmt`, `go test -count=1 ./internal/review ./internal/task`, focused isolated CLI tests and `git diff --check`. Final `make verify` passed formatting, vet, Go tests, build, all 34 isolated integration tests and module verification. The next PR test should move the head ref to a commit that deletes a reported file while a reviewer is still running. Expect a stale finding retained against the original commit.

**Next work**

1. Start the transcript item in [BACKLOG.md](BACKLOG.md) with dummy provider records and a private task. Simulate `/clear`, remove the provider copy and verify the original is searchable by worktree and task while the new conversation remains separate. Keep transcript contents out of review inputs and drafts.
2. Stress review capture on large binary diffs and changing submodules in a temporary repository. Bound Git output during collection and distinguish incomplete nested changes from fully captured inputs.

**Working agreements** — read AGENTS.md, inspect the working tree, reproduce the last result and update this file with decisions, risks, evidence and the next test before finishing. No daemon is required at this stage.
