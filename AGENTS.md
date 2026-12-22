# jmux

Read README.md before changing a workflow. Check `git status --short -uall` for existing work,
including untracked files.

## Quick questions

In `jmux dashboard`, Ctrl-N in Agents opens [Ask Claude](README.md#ask-claude). The chat runs
in its own tmux pane in the base checkout, even when launched from a linked worktree. In a
question session, investigate and report only. Leave files and external systems unchanged.

Keep question panes (`@jmux_role=question`) separate from workspace sessions. Esc hides the
chat, Enter reattaches and Ctrl-X on the question row closes only that pane. The implementation
is in `internal/workspace/dashboard_question.go`. After building, test with
`python3 integration/test_jmux.py -k dashboard_question`.

## Find the owner

Start at the command in `cmd/jmux/cli.go`, then work in the feature package. Run
`go list -f '{{.Doc}}' ./internal/...` for the package map. Keep command dispatch thin. Keep tests,
queries and decisions with the feature that uses them. Extract shared code when a second caller
needs the same behavior.

## Make a change

- Name the observable behavior and how to verify it. For a fix, reproduce the failure first. Before
  moving code, run a test that pins the behavior. Separate structural changes from new behavior and
  verify each step.
- Prefer small functions and concrete types. Keep the one-line package summary required by lint.
  Prefer clear code and tests over inline comments. Explain unusual external constraints only
  when the code cannot express them.
- Run the focused test first, for example `go test ./internal/check`. Use `integration/test_jmux.py`
  for behavior that crosses the CLI, Git, tmux or provider processes.
- Let code and tests explain behavior. Leave documentation alone unless the user asks or a feature
  or decision is deferred. Record deferrals briefly in `BACKLOG.md` and remove them when resolved.
  Keep session summaries and verification results out of the repository.

## Dependencies

- Use the latest stable Go release and latest stable upstream versions when adding or updating
  tools. Check the current major module path too. Keep go.mod and go.sum reproducible.
- Prefer the standard library. Add an external dependency only when it earns its place. Check the
  transitive cost and explain the reason.
- Choose popular, actively maintained tools. Check upstream releases, recent activity and adoption.
  Avoid abandoned packages and pre-releases.

## Verification

Run `gofmt` on changed Go files and `make verify` before finishing. This requires `make lint`
(golangci-lint v2, Ruff, Pyright and markdownlint-cli2), formatting checks, `go vet ./...`,
`go test ./...`, `make integration` and module verification.

Preserve private test homes, isolated tmux sockets, dummy providers and local Git remotes. Never
test against daily sessions or send real prompts in automation.

An agent reply cannot establish a successful check or review. Keep personal pins, secrets, logs and
runtime state outside the repository. Do not add agent credits to commits.
