PR labels: detail line, sort by label (s), filter by label (L)

Show GitHub PR labels in argus and let the user sort and filter the list by label.

Work:
- Add `labels(first: 20) { nodes { name } }` to `searchQuery` in internal/gh/search.go and `detailQuery` in internal/gh/detail.go. Add `Labels []string` (names in GitHub order) to `model.PR` in internal/model/pr.go. Add labels to the fixtures internal/gh/testdata/search_page1.json and detail_full.json.
- Detail pane: `detailBuilder.build` in internal/tui/detail.go adds a plain line `Labels: bug, ui` after the Reviews line and the people line. A PR without labels gets no line. No colours.
- Sort: new action `label_sort` (keymap.ActLabelSort, text "Sort: update time or label"), default key `s`. It switches the list order between update time (today's order) and label. In label order, each repo group from `groupByRepo` in internal/tui/list.go sorts its PRs by first label name, case-insensitive alphabetical order. PRs without labels come last. Equal keys keep the newest update first. The repo group order and `stackOrder` stay, so a stack stays together. The sort applies to every section. The status bar shows `sort: label` while it is on. The sort is not saved after a restart.
- Filter: new action `label_filter` (keymap.ActLabelFilter, text "Label filter"), default key `L`. It opens a picker of the same kind as `authorPicker`: `all labels` first, then the label names of the PRs in the sections that the filters apply to, in case-insensitive order. `Filters` in internal/tui/filters.go gets `Label`. `Match` keeps a PR that has the label (case-insensitive). `String` adds `label <name>`. It does not apply to My PRs, like the other filters.
- Keys: add both actions to internal/keymap/keymap.go and bind them in internal/keymap/default.toml. Describe them under "The list filters" in the comment of default.toml. Add them to `listActions` in internal/tui/keys.go and handle them in `handleListAction`. Add both rows to the README.md key table, and add `s` and `L` to the line about the filter keys.

Out of scope: label colours, label changes on GitHub, finder search of labels, saving the sort or the filter, poller events, the stats hook.

Done when:
- A gh test shows that the search and the detail parse the label names from the fixtures into `model.PR.Labels`.
- A TUI test shows the `Labels: <names>` line for a PR with labels, and no Labels line for a PR without labels.
- A list test shows the label order (first label name, PRs without labels last, a stack kept together). A second `s` goes back to update order. The status bar shows `sort: label`.
- A list test shows that `L` opens the label picker with `all labels` first, that a chosen label hides the other PRs in every section except My PRs, and that the status bar shows `label <name>`.
- `TestREADMEKeysMatchDefaults` passes with the new README rows.
- `make test` and `make lint` pass.

## Files

- `internal/model/pr.go`
- `internal/gh/search.go`
- `internal/gh/detail.go`
- `internal/gh/search_test.go`
- `internal/gh/detail_test.go`
- `internal/gh/testdata/search_page1.json`
- `internal/gh/testdata/detail_full.json`
- `internal/tui/filters.go`
- `internal/tui/list.go`
- `internal/tui/list_test.go`
- `internal/tui/detail.go`
- `internal/tui/detail_test.go`
- `internal/tui/keys.go`
- `internal/tui/app.go`
- `internal/tui/statusbar.go`
- `internal/keymap/keymap.go`
- `internal/keymap/default.toml`
- `README.md`