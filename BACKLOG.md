# Backlog

- After reviewing hook trust, manually verify Claude Code and Codex events and transcript capture
  across `/clear`, resume and session end.
- Test concurrent `Stop` hooks with dummy transcripts near 32 MiB while polling `jmux status`.
  Confirm each reply reaches the queue within the hook timeout.
- Measure picker latency and check fingerprinting cost on large repositories.
- Track which changes the user has reviewed and flag subsequent edits in CodeDiff.
- Import Notion ticket content in addition to storing a link in a private task.
- Integrate the preview with the personal Fish worktree setup after the layout trial.
