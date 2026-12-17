# Backlog

## Preserve agent transcripts

Implemented for task-linked runs and verified with dummy providers. See [archive usage](README.md#archive-conversations-for-a-task). Live provider validation remains open.

Keep a private local archive of Claude Code and Codex conversations outside the repository. Link each transcript to its worktree and task so it stays searchable after `/clear`, session closure or provider history cleanup.

Test with dummy transcripts. After clearing the conversation and removing the provider's copy, confirm the original transcript is still readable from jmux and the new conversation has a separate record.
