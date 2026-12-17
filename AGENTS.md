# jmux

Read README.md before changing a workflow. Check `git status --short -uall` for existing work, including untracked files.

## Find the owner

Start at the command in `cmd/jmux/cli.go`, then work in the feature package. Keep tests beside the behavior they exercise.

| Package | Owns |
| --- | --- |
| `internal/workspace` | Picker, list, preview, worktree discovery and session setup |
| `internal/provider` | Agent launch, hook configuration and event transitions |
| `internal/attention` | Live pane snapshot, queue order, focus, jumps and dismissal |
| `internal/check` | Check execution, deadlines, input fingerprints and history |
| `internal/inspect` | Repository instructions, verification commands, source references and reports |
| `internal/review` | Snapshot capture, reviewer processes and merged findings |
| `internal/task` | Private tickets and handoffs |
| `internal/transcript` | Task-linked conversation capture, search and retrieval |
| `internal/prepare` | Commit templates, PR drafts and migration advisories |

Keep command dispatch thin. Shared packages handle SQLite setup and schema (`store`), tmux calls (`tmux`), worktree roots and revision resolution (`repo`) and bounded command output (`command`). Keep queries and decisions with the feature that uses them. Extract shared code when a second caller needs the same behavior.

## Make a change

- Name the observable behavior and how to verify it. For a fix, reproduce the failure first. Before moving code, run a test that pins the behavior. Separate structural changes from new behavior and verify each step.
- Prefer small functions and concrete types. Avoid code comments. Simplify the implementation or express the constraint in a test first. Reserve comments for unusual external constraints that still need explanation.
- Run the focused test first, for example `go test ./internal/check`. Use `integration/test_jmux.py` for behavior that crosses the CLI, Git, tmux or provider processes.
- Let code and tests explain behavior. Leave documentation alone unless the user asks or a feature or decision is deferred. Record deferrals briefly in `BACKLOG.md` and remove them when resolved. Keep session summaries and verification results out of the repository.

## Dependencies

- Use the latest stable Go release and latest stable upstream versions when adding or updating tools. Check the current major module path too. Keep go.mod and go.sum reproducible.
- Prefer the standard library. Add an external dependency only when it earns its place. Check the transitive cost and explain the reason.
- Choose popular, actively maintained tools. Check upstream releases, recent activity and adoption. Avoid abandoned packages and pre-releases.

## Verification

Run `gofmt` on changed Go files, then `make verify` for formatting, `go vet ./...`, `go test ./...`, `make integration` and module verification. Preserve private test homes, isolated tmux sockets, dummy providers and local Git remotes. Never test against daily sessions or send real prompts in automation.

An agent reply cannot establish a successful check or review. Keep personal pins, secrets, logs and runtime state outside the repository. Do not add agent credits to commits.
