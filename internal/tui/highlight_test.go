package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/asphodel-labs/argus/internal/model"
)

func TestOverviewChangesHighlight(t *testing.T) {
	const keyword = "38;2;255;123;114"
	const added, removed = "48;2;18;51;31", "48;2;66;28;31"
	patch := "@@ -1,3 +1,3 @@\n package a\n-/* old\n+func added() {}\n var after int"
	for _, tc := range []struct {
		file    string
		colored bool
	}{{"file.go", true}, {"file.unknown", false}} {
		pr, det := overviewFixture()
		det.files[1] = []model.ChangedFile{{Filename: tc.file, Additions: new(1), Deletions: new(1), Patch: patch}}
		m := newDetailModel(t, det, fixedNow, detailSnapshot(pr))
		run(m, m.openPR(pr))
		m.focus = FocusDetail
		m.detail.setSize(7, 60)
		m.detail.layout()
		row := m.detail.lines[len(m.detail.lines)-2]
		if ansi.Strip(row) != "+func …" || strings.Contains(row, keyword) != tc.colored || !strings.Contains(row, added) {
			t.Fatalf("truncated %s: %q", tc.file, row)
		}
		press(m, "w")
		for _, width := range []int{60, 7} {
			m.detail.setSize(width, 60)
			m.detail.layout()
			raw := strings.Join(m.detail.lines, "\n")
			_, raw, _ = strings.Cut(raw, "@@ -1,3")
			plain := strings.ReplaceAll(ansi.Strip(raw), "\n", "")
			if want := strings.ReplaceAll(patch[len("@@ -1,3"):], "\n", ""); plain != want {
				t.Fatalf("%s width %d: %q, want %q", tc.file, width, plain, want)
			}
			if !strings.Contains(raw, added) || !strings.Contains(raw, removed) {
				t.Fatalf("%s: no line backgrounds: %q", tc.file, raw)
			}
			for _, row := range strings.Split(raw, "\n") {
				word := ansi.Strip(row)
				if strings.HasPrefix(word, "+func") || strings.HasPrefix(word, " var") {
					if strings.Contains(row, keyword) != tc.colored {
						t.Fatalf("%s width %d: %q", tc.file, width, row)
					}
				}
			}
		}
	}
}

func TestOverviewChangesHighlightCutLine(t *testing.T) {
	pr, det := overviewFixture()
	pr.ChangeTotals = &model.ChangeTotals{ChangedFiles: new(1), Additions: new(1), Deletions: new(0)}
	det.prs["A"] = pr
	det.files[1] = []model.ChangedFile{{Filename: "file.go", Patch: "@@ -1 +1,2 @@\n+var s = `" + strings.Repeat("x", 5000) + "`\n func after() {}"}}
	m := newDetailModel(t, det, fixedNow, detailSnapshot(pr))
	run(m, m.openPR(pr))
	m.detail.setSize(40, 6)
	m.detail.layout()
	last := m.detail.lines[len(m.detail.lines)-1]
	if !strings.Contains(overviewLines(m), "xxxxxxxx…") || !strings.Contains(last, "38;2;255;123;114mfunc") {
		t.Fatalf("%q", last)
	}
}
