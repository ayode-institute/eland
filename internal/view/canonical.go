// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package view

import (
	"fmt"
	"strings"
	"time"

	"github.com/ayode-institute/eland/internal/view/records"
	"github.com/ayode-institute/eland/internal/view/registry"
)

// currentState is the single canonical resolution of an issue's active writer
// state. The reader never chooses between a leaf snapshot and a queue row by
// branching on source names: every candidate is compared by its writer
// timestamp, with attempt > queue > snapshot only as a tie-break.
type currentState struct {
	Workflow         *records.Workflow
	Source           string
	PreviousWorkflow *records.Workflow
	PreviousSource   string
}

type workflowCandidate struct {
	workflow *records.Workflow
	source   string
	priority int
	at       time.Time
	hasAt    bool
}

func parseRecordInstant(values ...string) (time.Time, bool) {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if at, err := time.Parse(time.RFC3339Nano, value); err == nil {
			return at, true
		}
	}
	return time.Time{}, false
}

func (candidate workflowCandidate) newerThan(other workflowCandidate) bool {
	if candidate.hasAt != other.hasAt {
		return candidate.hasAt
	}
	if candidate.hasAt && !candidate.at.Equal(other.at) {
		return candidate.at.After(other.at)
	}
	return candidate.priority > other.priority
}

// resolveCurrentState selects one canonical current workflow from the leaf
// snapshot, the active queue row and the current attempt projection.
func resolveCurrentState(snapshot *records.Workflow, queue *records.PendingLease, attempt *records.Attempt) currentState {
	candidates := make([]workflowCandidate, 0, 3)
	if snapshot != nil {
		at, ok := parseRecordInstant(snapshot.TS)
		candidates = append(candidates, workflowCandidate{workflow: snapshot, source: "snapshot", priority: 0, at: at, hasAt: ok})
	}
	if queue != nil && queue.Active() {
		workflow := workflowFromPendingLease(*queue)
		at, ok := parseRecordInstant(queue.UpdatedAt, queue.RequestedAt)
		candidates = append(candidates, workflowCandidate{workflow: workflow, source: "queue", priority: 1, at: at, hasAt: ok})
	}
	if attempt != nil {
		workflow := workflowFromAttempt(*attempt)
		at, ok := parseRecordInstant(attempt.TS, attempt.RequestedAt)
		candidates = append(candidates, workflowCandidate{workflow: workflow, source: "attempt", priority: 2, at: at, hasAt: ok})
	}
	if len(candidates) == 0 {
		return currentState{}
	}
	best := candidates[0]
	for _, candidate := range candidates[1:] {
		if candidate.newerThan(best) {
			best = candidate
		}
	}
	state := currentState{Workflow: best.workflow, Source: best.source}
	if best.source != "snapshot" && snapshot != nil {
		state.PreviousWorkflow = snapshot
		state.PreviousSource = "snapshot"
	}
	return state
}

// issueIdentityKey parses an issue reference into the canonical comparison key.
func issueIdentityKey(raw string) string {
	id, err := records.ParseIssueID(raw)
	if err != nil {
		return ""
	}
	return id.Key()
}

func validateAttemptIssue(attemptIssue, leafIssue string) error {
	if strings.TrimSpace(attemptIssue) == "" {
		return nil
	}
	if strings.TrimSpace(leafIssue) == "" {
		return nil
	}
	attemptID, err := records.ParseIssueID(attemptIssue)
	if err != nil {
		return fmt.Errorf("attempt row names invalid issue %q: %v", attemptIssue, err)
	}
	leafID, err := records.ParseIssueID(leafIssue)
	if err != nil {
		return fmt.Errorf("leaf serves invalid issue %q: %v", leafIssue, err)
	}
	if !attemptID.Same(leafID) {
		return fmt.Errorf("attempt row names issue %s, but the leaf serves %s", attemptIssue, leafIssue)
	}
	return nil
}

// pendingLeaseForIssue returns the newest active ticket for an issue, matched by
// canonical IssueID rather than raw spelling.
func pendingLeaseForIssue(rows []records.PendingLease, rawIssue string) *records.PendingLease {
	wanted := issueIdentityKey(rawIssue)
	if wanted == "" {
		return nil
	}
	var selected *records.PendingLease
	for _, row := range rows {
		if !row.Active() || issueIdentityKey(row.Issue) != wanted {
			continue
		}
		if selected == nil || row.Ticket > selected.Ticket {
			copy := row
			selected = &copy
		}
	}
	return selected
}

type leafCurrent struct {
	State        currentState
	Attempt      *records.Attempt
	AttemptError string
}

// resolveLeafCurrent reads the leaf's current-attempt projection and resolves it
// with the attached queue row and leaf snapshot into one canonical current state.
func resolveLeafCurrent(leaf *registry.Leaf, issue string, snapshot *records.Workflow, queue *records.PendingLease) leafCurrent {
	result := leafCurrent{}
	if leaf == nil {
		result.State = resolveCurrentState(snapshot, queue, nil)
		return result
	}
	attempt, err := leaf.CurrentAttempt()
	if err != nil {
		result.AttemptError = err.Error()
		result.State = resolveCurrentState(snapshot, queue, nil)
		return result
	}
	result.Attempt = attempt
	if attempt == nil {
		result.State = resolveCurrentState(snapshot, queue, nil)
		return result
	}
	if err := validateAttemptIssue(attempt.Issue, issue); err != nil {
		result.AttemptError = err.Error()
		result.State = resolveCurrentState(snapshot, queue, nil)
		return result
	}
	result.State = resolveCurrentState(snapshot, queue, attempt)
	canonicalizeWorkflowIssue := func(workflow *records.Workflow) *records.Workflow {
		if workflow == nil || strings.TrimSpace(issue) == "" {
			return workflow
		}
		if workflow.Issue != "" && !records.SameIssue(workflow.Issue, issue) {
			return workflow
		}
		copy := *workflow
		copy.Issue = issue
		return &copy
	}
	result.State.Workflow = canonicalizeWorkflowIssue(result.State.Workflow)
	result.State.PreviousWorkflow = canonicalizeWorkflowIssue(result.State.PreviousWorkflow)
	return result
}
