Replace the PR follow-up label with 🔁

Change the existing FollowUp marker in internal/tui/list.go and update TestFollowUpRow. Keep its styling and spacing. Leave detection and clearing logic untouched.
- A flagged PR row shows 🔁 before its title without the old label.
- An unflagged row has no follow-up marker. Clearing the flag restores the original row.
- The status icon remains visible and the rendered row stays 100 columns wide in TestFollowUpRow.
- Existing follow-up detection and clearing tests pass unchanged.

## Files

- `internal/tui/list.go`
- `internal/tui/list_test.go`