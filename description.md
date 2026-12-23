Complete commands and arguments one word at a time with Tab

Replace common-prefix completion in internal/tui/cmdline.go with current-word prefix matching. Preserve the landed command history.
- Show matching built-in and configured names in existing order. Prefer review over ready for r and re, and exact names such as q over longer matches. Complete merge and force separately.
- Offer review agents claude, pi, codex and modes full, quick, interactive in that order. Share ordered definitions with reviewCommand in launch.go. Preserve validation, launch behavior and exact custom-command dispatch, including bare :review.
- Render the predicted suffix dimmed after the cursor. Preview the next word once the preceding word is complete without modifying input. Preserve the width limit and rune-safe editing.
- Tab accepts one word without a trailing space. Consecutive Tabs cycle the original matches and wrap. Typed spaces advance to the next word. Typing, Backspace and history navigation reset cycling. No match hides the suggestion and makes Tab harmless.
- Update existing completion tests and add focused tests under TestCommandLineCompletion for the exact sequence :r<Tab> cl<Tab> q<Tab> producing :review claude quick, matching lists, dim suffixes, next-word previews, filtering, cycling commands and arguments, editing resets, no match, width limits, multibyte names, :merge force, :q, :queue and configured commands. Verify Tab never executes a command.
- Extend TestCommandLineHistory to prove Enter submits and records only accepted text, Up/Down reset cycling and restore recalled text and the original draft without suggestions.
- Extend TestReviewCommand to cover every offered agent and mode combination, invalid arguments and bare custom :review dispatch without starting real agents.
- Update README.md with the exact example, typed spaces, cycling and Enter behavior. Remove obsolete common-prefix guidance. Add a focused TestCommandLineCompletion subtest checking the documented example and instructions.
- «you check» [open: file internal/tui/launch.go] [check: person, public launch risk] Review the shared review definitions and confirm that the public launch path still selects and starts the intended agent and mode with unchanged validation and confirmation behavior.

## Files

- `internal/tui/cmdline.go`
- `internal/tui/cmdline_test.go`
- `internal/tui/launch.go`
- `internal/tui/launch_test.go`
- `README.md`