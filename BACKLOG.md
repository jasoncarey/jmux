# Backlog

- After reviewing hook trust, manually verify Claude Code and Codex events and transcript capture
  across `/clear`, resume and session end.
- Test concurrent `Stop` hooks with dummy transcripts near 32 MiB while polling `jmux status`.
  Confirm each reply reaches the queue within the hook timeout.
- Measure picker latency and check fingerprinting cost on large repositories.
- Track which changes the user has reviewed and flag subsequent edits in CodeDiff.
- Import Notion ticket content in addition to storing a link in a private task.
- Integrate the preview with the personal Fish worktree setup after the layout trial.
- Define required checks and snapshot-based review evidence before automating follow-up fixes
  or notifying the user that a task is ready for approval.
- Explore publishing a draft PR from a sidebar task after explicit approval. The experiment asks
  the agent for a title, description and check results, then leaves publication to the user.
