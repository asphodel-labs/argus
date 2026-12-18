Detail pane with tabs: Overview, Discussions, CI

Split the detail pane of argus (internal/tui/detail.go) into three tabs, and add tab and PR keys.

Tab bar: the first line of the detail pane, not scrolled: `Overview  Discussions (N)  CI (N)`. The active tab has the Title style, the others are muted. Discussions N = threads + PR comments + reviews with a body. CI N = checks. It shows while a PR is selected, also during the load and on a load error.
- Overview: title, the status line of today, `Updated <age> (<YYYY-MM-DD HH:MM>)` from PR.UpdatedAt with `age` (internal/tui/list.go), Labels, Reviews, people line, Merge, stack, description.
- Discussions: threads (unresolved first) and the conversation, as today. Folds, current item, and the inline box live here; `detailPane.items` exist only on this tab.
- CI: `detailBuilder.checks`.
The tab is global and stays when the PR changes. A tab switch shows the top of the tab. On Discussions a current item stays current and its header shows.

Focus: a tab switch sets the focus. Discussions focuses the detail pane; Overview and CI focus the list. <Tab>/<S-Tab> still switch the focus. In the detail focus: on Discussions j/k (down/up) move to the next/previous item (today's `jumpItem`). On Overview/CI, j/k move the list cursor, and <C-d>, <C-u>, <PageDown>, <PageUp>, gg, G scroll the detail.

Keymap (internal/keymap/keymap.go, default.toml with its header, internal/tui/keys.go help groups, README.md Keys section):
- New `next_tab` (`l`, `<Right>`) and `prev_tab` (`h`, `<Left>`): both panes, wrap around.
- New `next_pr` (`]`) and `prev_pr` (`[`): both panes, every tab. Move the list cursor to the next/previous visible PR row (skip section, group, and load-more rows, no wrap) and call `openPR` at once (no auto-load delay). Tab and focus stay.
- `next_section`/`prev_section` move to `}`/`{`.
- `focus_left`/`focus_right` stay as actions with no default key.
- `openCompose` (internal/tui/compose.go) switches the tab to Discussions.
- `itemAction` (internal/tui/actions.go) with no current item shows `open the Discussions tab with <keys>`.
- internal/tui/mouse.go: click and wheel in the detail pane take the tab bar line into account.
The list pane, the PRDetail data, and `ciDialog` do not change.

Criteria (each one has a test in internal/tui or internal/keymap):
- The tab bar shows three tabs with counts. Overview has the title, status, Updated, labels, and description, and no checks or threads. Discussions has the threads and the conversation. CI has the checks.
- l/<Right> and h/<Left> switch the tab in both panes and wrap. Discussions focuses the detail pane; Overview and CI focus the list.
- On Discussions j/k move the current item; on Overview j/k move the list cursor.
- ]/[ move the list cursor over a section row to the next/previous PR, start a PRDetail call for an uncached PR with no delay, and keep the tab.
- }/{ jump list sections. c on Overview switches to Discussions and opens the inline box. r on CI shows the Discussions message.
- A mouse click on a Discussions item selects it with the tab bar on top.
- The keymap README test passes with the new Keys tables.
- `make lint` passes.
- Record with `cm memory record` the key decisions: next_tab/prev_tab on h/l/<Left>/<Right>, next_pr/prev_pr on ]/[, next_section/prev_section on }/{, and the tab sets the focus.

## Files

- `internal/tui/detail.go`
- `internal/tui/detail_test.go`
- `internal/tui/app.go`
- `internal/tui/app_test.go`
- `internal/tui/actions.go`
- `internal/tui/compose.go`
- `internal/tui/mouse.go`
- `internal/tui/mouse_test.go`
- `internal/tui/keys.go`
- `internal/tui/list.go`
- `internal/keymap/keymap.go`
- `internal/keymap/default.toml`
- `internal/keymap/keymap_test.go`
- `README.md`