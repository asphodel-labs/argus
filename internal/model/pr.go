// Package model holds the pull request types and the derived status.
package model

import (
	"strings"
	"time"
)

// Typename values of a GitHub actor.
const (
	TypenameUser = "User"
	TypenameBot  = "Bot"
	TypenameTeam = "Team"
)

// Actor is the author of a PR, a review, or a comment. It is also a
// requested reviewer, an assignee, or a user that a picker offers.
// ID and Name are set only for these. The Login of a team is
// "org/slug".
type Actor struct {
	ID       string
	Login    string
	Name     string
	Typename string
}

// CheckState is the state of the status check rollup of the head commit.
// The empty value means that the head commit has no checks.
type CheckState string

// Rollup states from the GitHub StatusState enum.
const (
	CheckNone     CheckState = ""
	CheckSuccess  CheckState = "SUCCESS"
	CheckPending  CheckState = "PENDING"
	CheckExpected CheckState = "EXPECTED"
	CheckFailure  CheckState = "FAILURE"
	CheckError    CheckState = "ERROR"
)

// ReviewDecision is the review decision of a PR.
// The empty value means that the repository requires no review.
type ReviewDecision string

// Review decisions from the GitHub PullRequestReviewDecision enum.
const (
	DecisionNone             ReviewDecision = ""
	DecisionReviewRequired   ReviewDecision = "REVIEW_REQUIRED"
	DecisionApproved         ReviewDecision = "APPROVED"
	DecisionChangesRequested ReviewDecision = "CHANGES_REQUESTED"
)

// Mergeable is the mergeable state of a PR.
type Mergeable string

// Mergeable states from the GitHub MergeableState enum.
const (
	MergeableUnknown     Mergeable = "UNKNOWN"
	MergeableYes         Mergeable = "MERGEABLE"
	MergeableConflicting Mergeable = "CONFLICTING"
)

// MergeStateStatus is the merge state of a PR from the GitHub
// MergeStateStatus enum, for example CLEAN, BLOCKED, or BEHIND.
type MergeStateStatus string

// MergeMethod is a merge method from the GitHub PullRequestMergeMethod enum.
type MergeMethod string

// Merge methods.
const (
	MergeMethodMerge  MergeMethod = "MERGE"
	MergeMethodSquash MergeMethod = "SQUASH"
	MergeMethodRebase MergeMethod = "REBASE"
)

// Repo identifies a repository.
type Repo struct {
	Owner string
	Name  string
}

// FullName returns "owner/name".
func (r Repo) FullName() string {
	return r.Owner + "/" + r.Name
}

// PR is a pull request. A search fills the summary fields.
// The detail query also fills Body, Checks, Reviews, Comments, and the
// merge fields.
type PR struct {
	FollowUp        bool
	FollowUpOnly    bool // No independent request or assignment at the last membership check.
	FollowUpChecked bool // Summary includes viewer review history.
	ChangeTotals    *ChangeTotals
	ID              string
	Repo            Repo
	Number          int
	Title           string
	URL             string
	// State is the GitHub PullRequestState: OPEN, CLOSED, or MERGED.
	State          string
	Author         Actor
	IsDraft        bool
	IsInMergeQueue bool
	Mergeable      Mergeable
	ReviewDecision ReviewDecision
	Rollup         CheckState
	HeadSHA        string
	BaseSHA        string // Base branch tip at detail query time.
	// HeadRef is the head branch name. Only the detail query sets it.
	HeadRef   string
	BaseRef   string
	CreatedAt time.Time
	UpdatedAt time.Time
	// Labels holds the label names in GitHub order.
	Labels []string

	// Threads holds the review threads. A summary can hold only the last
	// comment of each thread.
	Threads []Thread

	// Activity counts and the author of the newest comment, review, or
	// thread comment. The event diff compares them between snapshots.
	CommentCount int
	ReviewCount  int
	ThreadCount  int
	NewestAuthor Actor

	Body     string
	Checks   []Check
	Reviews  []Review
	Comments []Comment

	// MergeStateStatus, MergeMethods, and DeleteBranchOnMerge come from the
	// detail query. MergeMethods holds the methods that the repository allows.
	MergeStateStatus    MergeStateStatus
	MergeMethods        []MergeMethod
	DeleteBranchOnMerge bool

	// RequestedReviewers holds the users, teams, and bots that the PR
	// requests a review from. Assignees holds the users that the PR is
	// assigned to. Both come from the detail query.
	RequestedReviewers []Actor
	Assignees          []Actor

	// Stack is the place of the PR in a GitHub stack of PRs. It is zero if
	// the PR is not in a stack.
	Stack Stack
}

// Stack is the place of a PR in a GitHub stack of PRs.
type Stack struct {
	// ID is the node ID of the stack. Number identifies the stack in its
	// repository.
	ID     string
	Number int
	// Size is the number of PRs in the stack. Position is the place of the
	// PR: 1 is the PR closest to the base branch.
	Size     int
	Position int
	// Entries holds the PRs of the stack in position order. Only the detail
	// query fills it.
	Entries []StackEntry
}

// InStack reports whether the PR is in a stack.
func (s Stack) InStack() bool { return s.ID != "" }

// StackEntry is one PR of a stack.
type StackEntry struct {
	Position int
	Number   int
	Title    string
	// State is the GitHub PullRequestState: OPEN, CLOSED, or MERGED.
	State string
}

// Check is one check run or status context on the head commit.
// Status holds a CheckStatusState value, for example COMPLETED. Conclusion
// holds a CheckConclusionState value after the check completes. A status
// context maps to PENDING, or to COMPLETED with its state as Conclusion.
type Check struct {
	Name       string
	Status     string
	Conclusion string
	// App is the app slug of a check run, or the creator login of a status
	// context.
	App string
	URL string
	// WorkflowRunID is the GitHub Actions run id. It is 0 for other checks.
	WorkflowRunID int64
	// Rerunnable is true only for a check run of GitHub Actions.
	Rerunnable bool
}

// Review is a submitted or pending review.
type Review struct {
	ID          string
	Author      Actor
	State       string
	Body        string
	SubmittedAt time.Time
}

// Thread is a review thread on a diff line or a file.
type Thread struct {
	ID   string
	Path string
	// Line is 0 for a file thread and for an outdated thread.
	Line int
	// OriginalLine is the line in the diff where the thread started.
	OriginalLine int
	// Outdated is true when a later commit changed the line.
	Outdated   bool
	IsResolved bool
	// Hunk is the diff hunk of the first comment, up to the commented line.
	Hunk     string
	Comments []Comment
}

// WaitsFor reports whether the thread is unresolved and its last comment is
// not from me.
func (t Thread) WaitsFor(me string) bool {
	last := t.LastComment()
	return !t.IsResolved && last != nil && !strings.EqualFold(last.Author.Login, me)
}

// LastComment returns the newest comment of the thread, or nil if the
// thread has no comments.
func (t Thread) LastComment() *Comment {
	if len(t.Comments) == 0 {
		return nil
	}
	return &t.Comments[len(t.Comments)-1]
}

// Comment is a PR comment or a review thread comment.
type Comment struct {
	ID        string
	Author    Actor
	Body      string
	CreatedAt time.Time
	Reactions []Reaction
}

// Reaction is the count of one reaction content on a comment.
type Reaction struct {
	Content          string
	Count            int
	ViewerHasReacted bool
}

// WorkflowRun is one GitHub Actions run.
type WorkflowRun struct {
	ID int64
	// Number is the run_number of the workflow.
	Number int
	// Attempt is the run_attempt. A rerun increments it.
	Attempt int
	// Workflow is the workflow name.
	Workflow string
	// Title is the display_title.
	Title string
	Event string
	// Status is queued, in_progress, completed, or another REST status.
	Status string
	// Conclusion is success, failure, cancelled, or another REST
	// conclusion. It is empty until the run completes.
	Conclusion string
	HeadSHA    string
	UpdatedAt  time.Time
	// URL is the html_url of the run.
	URL string
}

// Failed reports whether the run has failed jobs: the conclusion is
// failure, timed_out, or startup_failure.
func (r WorkflowRun) Failed() bool {
	switch r.Conclusion {
	case "failure", "timed_out", "startup_failure":
		return true
	}
	return false
}

// ChangeTotals holds PR-wide counts independent of file pagination.
type ChangeTotals struct {
	ChangedFiles, Additions, Deletions *int
}

// ChangedFile preserves absent counts separately from reported zeroes.
type ChangedFile struct {
	Filename             string
	PreviousFilename     string `json:"previous_filename"`
	Status               string
	Additions, Deletions *int
	Patch                string
	Binary               bool
	Truncated            bool
}
