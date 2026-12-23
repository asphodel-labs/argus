Tab overwrites pasted command arguments

Follow-up of cmdtab#01 after its review in main (commit 3368ac6becd78edebcec9943101488af8feb1f17).

Criteria:
1. Fixed: [medium] internal/tui/cmdline.go:174 — Paste events append text through internal/tui/layout.go:87 without clearing the cached completion cycle. Type :r<Tab>, paste ` claude q`, then press Tab. The displayed suggestion predicts quick, but Tab replaces the entire command with :ready. Enter can then mark a draft PR ready. Even :rev<Tab> followed by pasting ` pi quick` and pressing Tab loses both arguments, which the base preserved. Clear the cycle on paste and add a regression test covering matching and unmatched pasted text.
2. Fixed: criterion 4 not met: Tab accepts one word without a trailing space. Consecutive Tabs cycle the original matches and wrap. Typed spaces advance to the next word. Typing, Backspace and history navigation reset cycling. No match hides the suggestion and makes Tab harmless.