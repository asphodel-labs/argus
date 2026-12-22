package tui

import (
	"strings"
	"testing"

	"github.com/asphodel-labs/argus/internal/gh"
	"github.com/asphodel-labs/argus/internal/poller"
)

func TestQueueDialog(t *testing.T) {
	pr := openPR()
	env := newActionModel(t, pr)
	m := env.m
	m.poller = newFakePoller()
	before, ok := m.Selected()
	if !ok {
		t.Fatal("missing selection")
	}
	env.press(":", "q", "u", "tab")
	if !strings.HasPrefix(lastLine(m), ":queue█") {
		t.Fatal(lastLine(m))
	}
	env.press("enter")
	check := func(want string) {
		t.Helper()
		if !strings.Contains(m.View().Content, want) {
			t.Fatalf("missing %q in %s", want, m.View().Content)
		}
	}
	check("Queue unavailable")
	refresh := func(q *poller.QueueData) {
		s := detailSnapshot(pr)
		s.Queue = q
		m.handlePoller(poller.Update{Snapshot: s})
	}
	entry := gh.QueueEntry{Position: 1}
	entry.PullRequest.Number = 93
	entry.PullRequest.Title = "Outside"
	g := poller.BranchQueue{Repo: pr.Repo, Branch: "main"}
	for i := 1; i <= 60; i++ {
		entry.Position = i
		g.Entries = append(g.Entries, entry)
	}
	entry.Position = 1
	entry.PullRequest.Title = "Last"
	refresh(&poller.QueueData{Total: 61, Groups: []poller.BranchQueue{g, {Repo: pr.Repo, Branch: "release", Entries: []gh.QueueEntry{entry}}}})
	check(pr.Repo.FullName() + " · main")
	check("1. #93 Outside")
	if !strings.Contains(lastLine(m), "Queue 61") || strings.Contains(m.View().Content, "#93 Last") {
		t.Fatal(lastLine(m))
	}
	env.press("G", "enter")
	check(pr.Repo.FullName() + " · release")
	check("#93 Last")
	refresh(&poller.QueueData{})
	check("Merge queue is empty")
	if !strings.Contains(lastLine(m), "Queue 0") {
		t.Fatal(lastLine(m))
	}
	refresh(nil)
	check("Queue unavailable")
	env.press("esc")
	if after, ok := m.Selected(); !ok || after.ID != before.ID || m.Dialogs() != 0 || len(env.gh.Calls()) != 0 {
		t.Fatal(after, m.Dialogs(), env.gh.Calls())
	}
}
