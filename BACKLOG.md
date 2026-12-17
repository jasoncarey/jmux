# Backlog

- After reviewing hook trust, manually verify Claude Code and Codex events and transcript capture
  across `/clear`, resume and session end.
- Test concurrent `Stop` hooks with dummy transcripts near 32 MiB while polling `jmux status`.
  Confirm each reply reaches the queue within the hook timeout.
- Measure picker latency and check fingerprinting cost on large repositories.
