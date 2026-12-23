Longer hints clip cancellation instructions

Follow-up of cmdenter#01 after its review in main (commit 5ce41a2d016fb698f85f325fb505961057366815).

Criteria:
1. Fixed: [low] internal/tui/dialogs.go:197 — The optional and required footer lines now exceed the dialog's 72-column content limit. They are returned without wrapping, so an 80-column terminal clips the dialog border and narrower terminals lose part of the Esc cancellation hint. Inline compose also truncates these lines to the pane width. Wrap the footer help using the supplied width, as the review dialog already does, and check the rendered result at constrained widths.