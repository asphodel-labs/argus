// Package stats counts the PR stats of a snapshot and runs the stats hook.
package stats

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"text/template"
	"time"

	"github.com/asphodel-labs/argus/internal/config"
	"github.com/asphodel-labs/argus/internal/execx"
	"github.com/asphodel-labs/argus/internal/model"
	"github.com/asphodel-labs/argus/internal/poller"
)

// Counts holds the stats of one snapshot. The fields are the template fields
// of the stats hook.
type Counts = config.StatsData

// Count returns the stats of snap for the user me.
// Review and BotReview are the numbers of PRs in the needs-review section by
// people and by bots. model.IsBot with botLogins finds the bots. Waiting and Ready
// are the PRs of the my-PRs section with StatusPendingReview and
// StatusApproved.
func Count(snap *poller.Snapshot, me string, botLogins []string) Counts {
	var c Counts
	for _, sec := range snap.Sections {
		switch sec.Scope.Kind {
		case poller.ScopeNeedsReview:
			for _, pr := range sec.PRs {
				if model.IsBot(pr.Author, botLogins) {
					c.BotReview++
				} else {
					c.Review++
				}
			}
		case poller.ScopeMine:
			for _, pr := range sec.PRs {
				switch model.DeriveStatus(pr, me) {
				case model.StatusPendingReview:
					c.Waiting++
				case model.StatusApproved:
					c.Ready++
				}
			}
		}
	}
	return c
}

// hookTimeout limits one run of the hook command. A hung command must not
// block the next notifier call for ever.
const hookTimeout = 30 * time.Second

// Hook runs the stats hook command when the counts of a snapshot change.
// The TUI calls Process for one snapshot at a time.
type Hook struct {
	Runner   execx.Runner
	Template *template.Template
	User     string
	// BotLogins are the logins that count as bots, as in the bot filter.
	BotLogins []string

	last *Counts // the counts of the last run, nil if that run failed
}

// Process counts the stats of snap and runs the hook command with sh -c.
// It skips the run when the last run succeeded with the same counts.
// A failed run returns an error and clears the kept counts, so the next
// snapshot runs again with any counts.
func (h *Hook) Process(ctx context.Context, snap *poller.Snapshot) error {
	c := Count(snap, h.User, h.BotLogins)
	if h.last != nil && *h.last == c {
		return nil
	}
	var buf bytes.Buffer
	if err := h.Template.Execute(&buf, c); err != nil {
		return fmt.Errorf("stats hook: render: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, hookTimeout)
	defer cancel()
	// A failed run can change the published counts before it fails.
	h.last = nil
	_, stderr, code, err := h.Runner.Run(ctx, "sh", "-c", buf.String())
	if err != nil {
		// When the timeout kills sh, err is the kill signal, not the
		// context error. The message must name the timeout.
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("stats hook: timed out after %s: %w", hookTimeout, err)
		}
		return fmt.Errorf("stats hook: %w", err)
	}
	if code != 0 {
		if msg := strings.TrimSpace(stderr); msg != "" {
			return fmt.Errorf("stats hook: exit code %d: %s", code, msg)
		}
		return fmt.Errorf("stats hook: exit code %d", code)
	}
	h.last = &c
	return nil
}
