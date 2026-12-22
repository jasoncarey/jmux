# Backlog

## Dashboard roadmap

Keep task management in Notion. Use Agents to see who's working and Projects to pick up where
you left off.

### 1. Keep base checkouts current

- On first use of each base repo each day, fetch `origin/main` and fast-forward a clean, idle
  checkout already on `main`. Check before starting a chat so the agent sees the updated files.
- Skip linked worktrees, busy or dirty checkouts, other branches and diverged histories. Never
  switch branches, stash, reset or rebase automatically.
- Show the last successful sync in Projects. If the update fails or is skipped, show why and
  let the user ask against the local checkout. Distinguish local commits ahead of origin.

### 2. Delegate work from Projects

- Extend the same launch action with optional branch and prompt fields. Default to Claude for
  company tools and allow Codex. Accept a Notion link as part of the prompt.
- A branch creates a linked worktree. A prompt starts the agent in the background and leaves
  the dashboard open. With no prompt, enter the chat directly.
- Show the initial request and live state in Agents. Show the latest saved reply in Projects,
  even after closing the session. Use local conversation history without a separate task queue
  or an extra model call.

## Verification and performance

- After reviewing hook trust, manually verify Claude Code and Codex events and transcript capture
  across `/clear`, resume and session end.
- Test concurrent `Stop` hooks with dummy transcripts near 32 MiB while polling `jmux status`.
  Confirm each reply reaches the queue within the hook timeout.
- Measure picker latency and check fingerprinting cost on large repositories.
