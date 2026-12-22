Make navigation follow pane focus and preserve discussion targeting

Change the existing Argus navigation handlers and default keymap. Reuse stepPR, jumpItem and followScroll. Replace the old focus and wrap behavior in stepTab and the list delegation for detail Up/Down in handleDetailAction.

Acceptance criteria:
- Test both panes on Overview, Discussions and CI. Up/Down and k/j retain list row navigation and PR loading in the list. In details they scroll exactly one rendered line, clamped at either end, without changing the PR or list cursor. Cover short and empty content.
- Right/l from the list focuses the current detail tab without resetting scroll. Right/l advances Overview → Discussions → CI. Left/h reverses the order and returns from Overview to the list. Left in the list and Right on CI do nothing. Actual tab changes keep detail focus and existing tab initialization. Tab and Shift-Tab still toggle focus.
- [ and ] immediately open the previous and next visible PR from either pane on each tab, skip non-PR rows, keep focus and tab, and stop at the ends.
- In focused Discussions, line scrolling uses followScroll. Add remappable next_item (J) and prev_item (K) using the existing item jumps. They reveal the selected header, stop at the ends and do nothing outside focused Discussions. Test long expanded threads and several items fitting on one screen. Verify the › marker, reply, quote, reaction, resolve and fold targets agree, including existing restrictions by item type. Empty discussions have no target.
- Add TestPaneNavigationWorkflow using local fixtures and mocked actions to cover browsing PRs, reading Overview changes, invoking the existing revdiff review, reading and answering a thread, approving and opening the next PR without manually returning to the list. Verify editor and dialog key priority. Preserve page, half-page, top, bottom, section, mouse and prefix behavior.
- Keep existing navigation action names and test remapping. Update default.toml, focused help, README Keys and discussion hints, including empty Discussions and effective remapped keys. Remove obsolete focus, wrap and scroll instructions. Update existing tests that assert the superseded behavior.
- Record that the new navigation replaces d-0014, d-0015 and d-0018 in Project memory. Keep d-0016 and d-0017 unchanged.

## Files

- `internal/keymap/default.toml`
- `internal/keymap/keymap.go`
- `internal/keymap/keymap_test.go`
- `internal/keymap/readme_test.go`
- `internal/tui/app.go`
- `internal/tui/detail.go`
- `internal/tui/keys.go`
- `internal/tui/actions.go`
- `internal/tui/app_test.go`
- `internal/tui/detail_test.go`
- `internal/tui/dialogs_test.go`
- `internal/tui/compose_test.go`
- `README.md`