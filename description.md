Backward navigation scrolls past an already visible edge

Follow-up of itemnav#01 after its review in main (commit a952899edc93d397f7782c73ff1055c1800bcf5f).

Criteria:
1. Fixed: [medium] internal/tui/detail.go:525 — After j enters the next thread at the bottom of the viewport, the preceding thread's final line is still visible. Pressing k selects that preceding thread but also moves its end to the bottom, unnecessarily scrolling one line. The same issue occurs with files and can move several rows. The calculation uses prev.end-d.height even when prev.end-1 is already visible. Preserve the offset in that case, as required by d-0029. The new assertion at internal/tui/detail_test.go:2010 currently enshrines the unwanted movement.
2. Fixed: criterion 2 not met: When several items fit, focus advances one item per press without unnecessary viewport movement. Both folded file header rows belong to one target. No wrapping or automatic folding. Keep the focused item visible and › on its header when shown.