Discussion hints can recommend unbound keys

Follow-up of panenav#01 after its review in main (commit 2a8af6bbf8b91b94ec1d6fbee4db37ceae7d66a9).

Criteria:
1. Fixed: [low] internal/tui/actions.go:430 — A valid user binding such as "J" = "down" removes the only default next_item binding. Pressing r in focused, nonempty Discussions before selecting an item then says "select a discussion item with next_item" because keyText falls back to the action name. That sequence cannot select an item, although K remains available. Use an effective alternative binding when available and avoid presenting unbound action names as executable keys. Cover this case in the remapping tests.
2. Fixed: criterion 6 not met: Keep existing navigation action names and test remapping. Update default.toml, focused help, README Keys and discussion hints, including empty Discussions and effective remapped keys. Remove obsolete focus, wrap and scroll instructions. Update existing tests that assert the superseded behavior.