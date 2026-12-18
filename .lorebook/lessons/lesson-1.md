```toml
key = "lesson-1"
kind = "lesson"
number = 1
state = "active"
version = "v-51960a7a1523b593"
seq = 1
author = "foreman"
human = false
adr = false
title = "role: foreman; failure: remote_moved"
short = "On remote_moved, first check that the old train head is an ancestor of the new remote head (git merge-base --is-ancestor). If it is not, list the commits on each side of the fork point. Then compare the files the remote changed between the local head and the remote head (git diff --stat local remote -- <files>). Equal files mean only the history split: the fix is a merge that keeps the local tree, and only the person can push it. Also check that the earlier train landings were pushed at all."
cue_failure = "remote_moved"
cue_role = "foreman"
at = 2026-12-18T23:11:24Z
```

Cue: role: foreman; failure: remote_moved
Lesson: On remote_moved, first check that the old train head is an ancestor of the new remote head (git merge-base --is-ancestor). If it is not, list the commits on each side of the fork point. Then compare the files the remote changed between the local head and the remote head (git diff --stat local remote -- <files>). Equal files mean only the history split: the fix is a merge that keeps the local tree, and only the person can push it. Also check that the earlier train landings were pushed at all.
Evidence: Case remote:1063 (styx, repo 2): ce6ad02 vs b7b95ac, fork point 819f4f9, 13 CM commits not on origin; pr35linux#02 parked.

