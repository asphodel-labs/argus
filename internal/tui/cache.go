package tui

import (
	"context"

	tea "charm.land/bubbletea/v2"
	"github.com/asphodel-labs/argus/internal/model"
	"github.com/asphodel-labs/argus/internal/state"
)

// Restore only presentation state. In particular this bypasses the poller
// update path which computes marks and invokes the notifier and stats hook.
func (m *Model) restore(c *state.PRCache) {
	s := c.Snapshot
	m.snapshot = s
	m.status.Saved = true
	m.status.LastRefresh = s.RefreshedAt
	m.status.Queue = s.QueueLabel()
	for _, sec := range s.Sections {
		for i, pr := range sec.PRs {
			id := pr.ID
			item, ok := c.Details[id]
			if !ok || item.PR.ID != id {
				continue
			}
			// Older search summaries lacked the base SHA. Recover it from
			// the saved revision before comparing with the live list.
			if pr.BaseSHA == "" {
				pr.BaseSHA = item.PR.BaseSHA
				sec.PRs[i].BaseSHA = pr.BaseSHA
			}
			if _, exists := m.detail.cache[id]; exists {
				continue
			}
			e := detailEntry{summary: summaryOf(pr), pr: item.PR, at: item.At, verification: &checkJob{id: id}}
			if item.FilesLoaded {
				e.changes = &filesLoadedMsg{id: id, files: item.Files}
			}
			m.detail.cache[id] = e
			rev := &revisionLoads{base: e.pr.BaseSHA, head: e.pr.HeadSHA, files: make(map[string]fileDiffMsg)}
			for path, diff := range item.Diffs {
				rev.files[path] = fileDiffMsg{id: id, path: path, revision: rev, patch: diff.Patch, binary: diff.Binary}
			}
			m.detail.fileLoads[id] = rev
		}
	}
	m.list.setSnapshot(s)
	m.followCursor()
}

// Until a full refresh succeeds, m.snapshot is still the restored list.
// Detail and file loads can safely update that list's cache while offline.
func (m *Model) saveCache() {
	if m.cache == nil || m.snapshot == nil {
		return
	}
	c := state.PRCache{Snapshot: m.snapshot, Details: make(map[string]state.CachedDetail)}
	for _, sec := range m.snapshot.Sections {
		for _, pr := range sec.PRs {
			id := pr.ID
			e, ok := m.detail.cache[id]
			if !ok || !e.summary.matches(pr) {
				continue
			}
			item := state.CachedDetail{PR: e.pr, At: e.at}
			if e.changes != nil && e.changes.err == nil {
				item.FilesLoaded = true
				item.Files = e.changes.files
			}
			if rev := m.detail.fileLoads[id]; rev != nil && len(rev.files) > 0 {
				item.Diffs = make(map[string]state.CachedDiff)
				for path, f := range rev.files {
					if !f.pending && f.err == nil {
						item.Diffs[path] = state.CachedDiff{Patch: f.patch, Binary: f.binary}
					}
				}
			}
			c.Details[id] = item
		}
	}
	m.cache.Save(c)
}

type checkReader interface {
	PRChecks(context.Context, model.PR) (model.CheckState, []model.Check, error)
}

type checkJob struct{ id string }
type checkQueue struct {
	pending []*checkJob
	running int
}
type checksMsg struct {
	job    *checkJob
	rollup model.CheckState
	checks []model.Check
	err    error
}

// Each full refresh replaces pending work. A job pointer identifies one
// verification of one entry, even if a removed ID later reappears.
func (m *Model) verifyChecks() tea.Cmd {
	if _, ok := m.detailer.(checkReader); !ok {
		return nil
	}
	m.checks.pending = nil
	seen := make(map[string]bool)
	for _, sec := range m.snapshot.Sections {
		for _, pr := range sec.PRs {
			id := pr.ID
			e, ok := m.detail.cache[id]
			if !ok || e.verification == nil || seen[id] {
				continue
			}
			seen[id] = true
			e.verification = &checkJob{id: id}
			m.detail.cache[id] = e
			m.checks.pending = append(m.checks.pending, e.verification)
		}
	}
	m.detail.dirty = true
	return m.startChecks()
}

func (m *Model) startChecks() tea.Cmd {
	var cmds []tea.Cmd
	q := &m.checks
	for q.running < 2 && len(q.pending) > 0 {
		job := q.pending[0]
		q.pending = q.pending[1:]
		e := m.detail.cache[job.id]
		if e.verification != job {
			continue
		}
		q.running++
		ctx, reader := m.ctx, m.detailer.(checkReader)
		cmds = append(cmds, func() tea.Msg {
			rollup, checks, err := reader.PRChecks(ctx, e.pr)
			return checksMsg{job, rollup, checks, err}
		})
	}
	return tea.Batch(cmds...)
}

func (m *Model) checksLoaded(msg checksMsg) tea.Cmd {
	m.checks.running--
	id := msg.job.id
	if e := m.detail.cache[id]; e.verification == msg.job && msg.err == nil {
		e.pr.Rollup, e.pr.Checks = msg.rollup, msg.checks
		e.verification = nil
		m.detail.cache[id] = e
		if m.detail.sel.ID == id {
			m.detail.dirty = true
		}
		m.saveCache()
	}
	return m.startChecks()
}
