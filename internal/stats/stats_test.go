package stats

import (
	"testing"

	"github.com/asphodel-labs/argus/internal/model"
	"github.com/asphodel-labs/argus/internal/poller"
)

const me = "me"

func section(kind poller.ScopeKind, prs ...model.PR) poller.Section {
	return poller.Section{Scope: poller.Scope{Kind: kind}, PRs: prs, Total: len(prs)}
}

func TestCount(t *testing.T) {
	pending := model.PR{ReviewDecision: model.DecisionReviewRequired, Rollup: model.CheckSuccess}
	approved := model.PR{ReviewDecision: model.DecisionApproved, Rollup: model.CheckSuccess}
	draft := model.PR{IsDraft: true}
	ciFailed := model.PR{ReviewDecision: model.DecisionApproved, Rollup: model.CheckFailure}
	conflict := model.PR{ReviewDecision: model.DecisionApproved, Mergeable: model.MergeableConflicting}
	queued := model.PR{ReviewDecision: model.DecisionApproved, IsInMergeQueue: true}
	other := model.PR{Number: 1}
	botApp := model.PR{Author: model.Actor{Login: "dependabot", Typename: model.TypenameBot}}
	botLogin := model.PR{Author: model.Actor{Login: "Renovate", Typename: model.TypenameUser}}

	tests := []struct {
		name     string
		sections []poller.Section
		want     Counts
	}{
		{"review section", []poller.Section{section(poller.ScopeNeedsReview, other, other, other)}, Counts{Review: 3}},
		{"bot authors", []poller.Section{section(poller.ScopeNeedsReview, other, botApp, botLogin)}, Counts{Review: 1, BotReview: 2}},
		{"pending", []poller.Section{section(poller.ScopeMine, pending)}, Counts{Waiting: 1}},
		{"approved", []poller.Section{section(poller.ScopeMine, approved)}, Counts{Ready: 1}},
		{"draft", []poller.Section{section(poller.ScopeMine, draft)}, Counts{}},
		{"ci failed", []poller.Section{section(poller.ScopeMine, ciFailed)}, Counts{}},
		{"conflict", []poller.Section{section(poller.ScopeMine, conflict)}, Counts{}},
		{"merge queue", []poller.Section{section(poller.ScopeMine, queued)}, Counts{}},
		{"org and personal sections", []poller.Section{
			section(poller.ScopeOrg, pending, approved),
			section(poller.ScopePersonal, pending, approved),
		}, Counts{}},
		{"all sections", []poller.Section{
			section(poller.ScopeNeedsReview, other, other),
			section(poller.ScopeMine, pending, pending, approved, draft, ciFailed, conflict, queued),
			section(poller.ScopeOrg, pending, approved),
		}, Counts{Review: 2, Waiting: 2, Ready: 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Count(&poller.Snapshot{Sections: tt.sections}, me, []string{"renovate"})
			if got != tt.want {
				t.Errorf("Count = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestCountNoSections(t *testing.T) {
	if got := Count(&poller.Snapshot{}, me, nil); got != (Counts{}) {
		t.Errorf("Count = %+v, want zero counts", got)
	}
}
