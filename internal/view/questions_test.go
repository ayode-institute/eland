// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package view

import (
	"testing"

	"github.com/ayode-institute/eland/internal/view/records"
	"github.com/ayode-institute/eland/internal/view/render"
)

func TestQuestionsIncludeWorkflowDecisionSuspensionWithoutQueueSuspension(t *testing.T) {
	state := liveState{document: render.Live{Instances: []render.Instance{{
		Key:   "repo-00000001",
		Issue: "o/proj#1",
		Queue: &records.PendingLease{Version: 2, Ticket: 42, Issue: "o/proj#1", Status: records.StatusRunning},
		Workflow: &records.Workflow{
			V: 2, TS: "2026-12-30T01:00:00Z", Run: "run-1", State: "disposition", StateKind: records.StateKindHolding,
			Status: records.StatusSuspended,
			Suspension: &records.Suspension{
				Reason: records.ReasonDecision, Since: "2026-12-30T01:00:00Z",
				Question: "Choose a disposition for this route.",
				Finding:  "routing refused: route review cycles exhausted",
			},
		},
	}}}}
	rows := state.questionsOf()
	if len(rows) != 1 {
		t.Fatalf("questions = %+v, want one row", rows)
	}
	row := rows[0]
	if row.Kind != "decision" || row.Status != "OPEN" || row.Ticket != 42 || row.Question != "Choose a disposition for this route." ||
		row.Finding != "routing refused: route review cycles exhausted" {
		t.Fatalf("question row = %+v", row)
	}
}

func TestQuestionsIncludeAttemptQuestionSuspensionWithoutQueueSuspension(t *testing.T) {
	state := liveState{document: render.Live{Instances: []render.Instance{{
		Key:   "repo-00000002",
		Issue: "o/proj#2",
		Attempt: &records.Attempt{
			Version: 2, Issue: "o/proj#2", Ticket: 43, Kind: "route", State: "disposition", StateKind: records.StateKindHolding,
			Status: records.StatusSuspended, RequestedAt: "2026-12-30T01:00:00Z", TS: "2026-12-30T01:01:00Z",
			Suspension: &records.Suspension{
				Reason: records.ReasonQuestion, Since: "2026-12-30T01:01:00Z",
				Question: "Which path should the route take?",
			},
		},
		Workflow: &records.Workflow{
			V: 2, Issue: "o/proj#2", TS: "2026-12-30T01:01:00Z", Run: "run-2", State: "disposition", StateKind: records.StateKindHolding,
			Status: records.StatusSuspended,
			Suspension: &records.Suspension{
				Reason: records.ReasonQuestion, Since: "2026-12-30T01:01:00Z",
				Question: "Which path should the route take?",
			},
		},
	}}}}
	rows := state.questionsOf()
	if len(rows) != 1 {
		t.Fatalf("questions = %+v, want one row", rows)
	}
	row := rows[0]
	if row.Kind != "question" || row.Status != "OPEN" || row.Ticket != 43 || row.Question != "Which path should the route take?" {
		t.Fatalf("question row = %+v", row)
	}
}
