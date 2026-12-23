Add :review <agent> <mode> for the opened PR

Add :review <agent> <mode> to the Argus command line and name completion. Accept claude, pi and codex with full, quick or interactive. Require exactly two arguments. Show usage listing valid values for missing, extra or invalid arguments. Preserve bare :review when a custom command has that name and avoid duplicate completion entries.
Use the opened PR's loaded detail, even when another list row has focus. Preserve the existing selection and loading messages.
Reuse r39's launch.Claude flow for worktree preparation, session checks, clone prompts, warnings and launch feedback. Resolve the chosen executable independently of the default Claude binary. Report unavailable agents without fallback or launch. Keep agent and mode local to each invocation.
Send exactly one prompt argument `/pr <URL> <mode>` for all three agents. Add a command-specific prompt option because r39 currently uses natural-language prompts for Pi and Codex. Preserve existing keyboard shortcuts, default launches and argus pr behavior.
Add TestReviewCommand in internal/tui with fake runners covering all nine combinations, exact executable and prompt, one launch per invocation, opened versus highlighted PR, missing selection and detail, invalid arguments, unavailable agents, open sessions, clone prompts, feedback, completion, bare custom review and unchanged defaults. Add TestReviewCommandPrompt in internal/launch to verify prompt quoting and isolation from existing launch behavior.
Document syntax, supported values and the example `:review codex quick` in README.md.

## Files

- `internal/tui/cmdline.go`
- `internal/tui/cmdline_test.go`
- `internal/tui/launch.go`
- `internal/tui/launch_test.go`
- `internal/launch/claude.go`
- `internal/launch/claude_test.go`
- `cmd/argus/main.go`
- `README.md`