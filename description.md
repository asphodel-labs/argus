Add Pi and Codex selection to argus pr

Extend runPR and the existing agterm review launcher with `-agent claude|pi|codex`. Keep the omitted flag equivalent to Claude. Use binPath for the chosen executable and reuse the existing worktree, mise, shell and session handling.

Acceptance criteria:
- Add TestPRAgent covering omitted and explicit Claude, Pi and Codex with and without -mode. Reject empty and unknown names before GitHub or worktree operations. Retain URL and mode validation. Verify CLI help.
- Add TestReviewAgentLaunch using fake executables and runners. Pi and Codex start interactively with one safely quoted plain-language PR review prompt containing the URL and optional mode. Preserve Claude's exact /pr prompt and settings flags. Pass no Claude flags or permission bypasses to the new agents.
- Verify the reviews workspace, PR worktree, background --no-select behavior and duplicate-session guard before fetch for each agent.
- Keep built-in p on Claude and Shift+P configurable. Add TestPRAgentTemplate covering both new agents with the selected PR URL expanded as one shell argument. Preserve existing review feedback.
- Update README and usage with the default, supported agents, mode behavior and a Shift+P [[commands]] example using `run = "argus pr -agent pi {{.URL}}"`. Verify the documented example in the template test.
- Use offline fixtures and fake commands throughout.

## Files

- `cmd/argus/main.go`
- `cmd/argus/main_test.go`
- `internal/launch/claude.go`
- `internal/launch/claude_test.go`
- `internal/commands/commands_test.go`
- `README.md`