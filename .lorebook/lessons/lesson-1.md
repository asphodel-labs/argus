```toml
key = "lesson-1"
kind = "lesson"
number = 1
state = "active"
version = "v-50bcc1245c00cbb0"
seq = 2
base = "v-51960a7a1523b593"
author = "foreman"
human = false
adr = false
title = "role: foreman; failure: remote_moved"
short = "On remote_moved, run git merge-base --is-ancestor <old head> <new remote head>; if it fails, list the commits on each side of the fork point and check that earlier train landings were pushed. If git diff --stat <local> <remote> -- <files the remote changed> shows no change, only the history split: the fix is a merge that keeps the local tree, and only the person can push it."
cue_failure = "remote_moved"
cue_role = "foreman"
at = 2026-12-20T12:08:14Z
```

Cue: role: foreman; failure: remote_moved
Lesson: On remote_moved, run git merge-base --is-ancestor <old head> <new remote head>; if it fails, list the commits on each side of the fork point and check that earlier train landings were pushed. If git diff --stat <local> <remote> -- <files the remote changed> shows no change, only the history split: the fix is a merge that keeps the local tree, and only the person can push it.
Evidence: Case remote:1063 (styx, repo 2): ce6ad02 vs b7b95ac, fork point 819f4f9, 13 CM commits not on origin; pr35linux#02 parked.

