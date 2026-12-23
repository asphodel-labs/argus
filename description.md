Resolve Argus navigation shortcuts by physical key

Use Bubble Tea keyboard enhancements and BaseCode for navigation, with a standard Russian character fallback when physical information is absent. Preserve associated text and route navigation through the existing keymap engine. Keep dialogs and inline composers on original input. Add TestLayoutNavigation and TestLayoutTextInput in internal/tui/layout_test.go. Compare English and Russian events with and without BaseCode for о/л → j/k, О/Л → J/K, р/д → h/l and х/ъ → [ and ]. Assert equivalent PR selection, tab changes, line scrolling and adjacent header jumps in Discussions and Overview diffs. Cover { and }, gg/G, Ctrl+D/U, za, / and n/N, modifiers, configured bindings, arrows, a non-Russian physical key and BaseCode taking precedence over conflicting text. Verify the view requests the required keyboard information. Verify literal Russian typing, paste and editing in replies, search and command inputs. Preserve English shortcuts and prevent new translated merge, approve or quit actions. No OS-specific integration or new settings.

## Files

- `internal/tui/app.go`
- `internal/tui/layout.go`
- `internal/tui/layout_test.go`
- `internal/keymap/keymap.go`