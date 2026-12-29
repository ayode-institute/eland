// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package records

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDecodeWorkflowVersion2(t *testing.T) {
	raw := []byte(`{"v":2,"ts":"2026-12-21T03:00:00Z","issue":"o/p#1","run":"r","step":"implemented-1","instance":"i","state":"implemented","stateKind":"work","status":"running"}`)
	row, err := DecodeWorkflow(raw)
	if err != nil {
		t.Fatal(err)
	}
	if row.State != "implemented" || row.StateKind != StateKindWork || row.Status != StatusRunning ||
		row.Suspension != nil || row.Terminal != nil {
		t.Fatalf("row = %+v", row)
	}
	encoded, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	again, err := DecodeWorkflow(encoded)
	if err != nil || again.Status != row.Status || again.State != row.State {
		t.Fatalf("round trip = %+v err=%v", again, err)
	}
}

func TestDecodeWorkflowSuspendedWork(t *testing.T) {
	raw := []byte(`{"v":2,"ts":"2026-12-21T03:00:00Z","run":"r","state":"implemented","stateKind":"work","status":"suspended","suspension":{"reason":"question","since":"2026-12-20T00:00:00Z","question":"which path?","finding":"F1","decisionRef":"state/decision.json"}}`)
	row, err := DecodeWorkflow(raw)
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != StatusSuspended || row.Suspension == nil ||
		row.Suspension.Reason != ReasonQuestion || row.Suspension.Since == "" ||
		row.Suspension.Question != "which path?" || row.Suspension.Finding != "F1" ||
		row.Suspension.DecisionRef != "state/decision.json" {
		t.Fatalf("row = %+v", row)
	}
}

func TestDecodeWorkflowSuspendedHolding(t *testing.T) {
	raw := []byte(`{"v":2,"ts":"2026-12-21T03:00:00Z","run":"r","state":"disposition","stateKind":"holding","status":"suspended","suspension":{"reason":"decision","since":"2026-12-20T00:00:00Z","question":"continue or close?","finding":"needs a human"}}`)
	row, err := DecodeWorkflow(raw)
	if err != nil {
		t.Fatal(err)
	}
	if row.StateKind != StateKindHolding || row.Status != StatusSuspended ||
		row.Suspension == nil || row.Suspension.Reason != ReasonDecision {
		t.Fatalf("row = %+v", row)
	}
}

// A refused question suspends at the current state, which may itself be a
// terminal state. Status is the execution status; stateKind is metadata and
// never decides terminality.
func TestDecodeWorkflowSuspendedAtATerminalState(t *testing.T) {
	raw := []byte(`{"v":2,"ts":"2026-12-21T03:00:00Z","run":"r","state":"closed","stateKind":"terminal","status":"suspended","suspension":{"reason":"question","since":"2026-12-20T00:00:00Z","question":"confirm closing?"}}`)
	row, err := DecodeWorkflow(raw)
	if err != nil {
		t.Fatalf("a question suspended in a terminal state must be readable: %v", err)
	}
	if row.StateKind != StateKindTerminal || row.Status != StatusSuspended ||
		row.Terminal != nil || row.Suspension == nil || row.Suspension.Reason != ReasonQuestion {
		t.Fatalf("row = %+v", row)
	}
}

// A running record at a terminal state is not terminal either: terminality is
// status plus the terminal object, never the state kind.
func TestDecodeWorkflowRunningAtATerminalStateIsNotTerminal(t *testing.T) {
	row, err := DecodeWorkflow([]byte(`{"v":2,"ts":"2026-12-21T03:00:00Z","run":"r","state":"closed","stateKind":"terminal","status":"running"}`))
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != StatusRunning || row.Terminal != nil {
		t.Fatalf("row = %+v, want running with no terminal", row)
	}
}

func TestDecodeWorkflowTerminalDelivered(t *testing.T) {
	raw := []byte(`{"v":2,"ts":"2026-12-21T03:00:00Z","run":"r","state":"closed","stateKind":"terminal","status":"terminal","terminal":{"outcome":"delivered","delivered":true}}`)
	row, err := DecodeWorkflow(raw)
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != StatusTerminal || row.Terminal == nil ||
		row.Terminal.Outcome != TerminalDelivered || !row.Terminal.Delivered {
		t.Fatalf("row = %+v", row)
	}
}

func TestDecodeWorkflowTerminalAuthorizedNonDelivery(t *testing.T) {
	raw := []byte(`{"v":2,"ts":"2026-12-21T03:00:00Z","run":"r","state":"closed","stateKind":"terminal","status":"terminal","terminal":{"outcome":"superseded","delivered":false,"authorizedBy":"human:operator","reason":"a newer route replaced it","decidedAt":"2026-12-21T02:00:00Z"}}`)
	row, err := DecodeWorkflow(raw)
	if err != nil {
		t.Fatal(err)
	}
	if row.Terminal == nil || row.Terminal.Outcome != TerminalSuperseded || row.Terminal.Delivered ||
		row.Terminal.AuthorizedBy != "human:operator" || row.Terminal.Reason == "" ||
		row.Terminal.DecidedAt == "" {
		t.Fatalf("row = %+v", row)
	}
}

func TestDecodeWorkflowRefusals(t *testing.T) {
	for name, body := range map[string]string{
		"version 1":                       `{"v":1,"ts":"2026-12-21T03:00:00Z","run":"r","state":"implemented","stateKind":"work","status":"running"}`,
		"unknown field":                   `{"v":2,"ts":"2026-12-21T03:00:00Z","run":"r","state":"implemented","stateKind":"work","status":"running","phase":"legacy"}`,
		"unknown stateKind":               `{"v":2,"ts":"2026-12-21T03:00:00Z","run":"r","state":"implemented","stateKind":"paused","status":"running"}`,
		"unknown status":                  `{"v":2,"ts":"2026-12-21T03:00:00Z","run":"r","state":"implemented","stateKind":"work","status":"active"}`,
		"missing state":                   `{"v":2,"ts":"2026-12-21T03:00:00Z","run":"r","stateKind":"work","status":"running"}`,
		"missing run":                     `{"v":2,"ts":"2026-12-21T03:00:00Z","state":"implemented","stateKind":"work","status":"running"}`,
		"suspended without suspension":    `{"v":2,"ts":"2026-12-21T03:00:00Z","run":"r","state":"implemented","stateKind":"work","status":"suspended"}`,
		"running with suspension":         `{"v":2,"ts":"2026-12-21T03:00:00Z","run":"r","state":"implemented","stateKind":"work","status":"running","suspension":{"reason":"question","since":"2026-12-20T00:00:00Z"}}`,
		"unknown suspension reason":       `{"v":2,"ts":"2026-12-21T03:00:00Z","run":"r","state":"implemented","stateKind":"work","status":"suspended","suspension":{"reason":"blocked","since":"2026-12-20T00:00:00Z"}}`,
		"missing suspension since":        `{"v":2,"ts":"2026-12-21T03:00:00Z","run":"r","state":"implemented","stateKind":"work","status":"suspended","suspension":{"reason":"question"}}`,
		"invalid suspension since":        `{"v":2,"ts":"2026-12-21T03:00:00Z","run":"r","state":"implemented","stateKind":"work","status":"suspended","suspension":{"reason":"question","since":"yesterday"}}`,
		"terminal without terminal":       `{"v":2,"ts":"2026-12-21T03:00:00Z","run":"r","state":"closed","stateKind":"terminal","status":"terminal"}`,
		"terminal with suspension":        `{"v":2,"ts":"2026-12-21T03:00:00Z","run":"r","state":"closed","stateKind":"terminal","status":"terminal","suspension":{"reason":"question","since":"2026-12-20T00:00:00Z"},"terminal":{"outcome":"delivered","delivered":true}}`,
		"unknown terminal outcome":        `{"v":2,"ts":"2026-12-21T03:00:00Z","run":"r","state":"closed","stateKind":"terminal","status":"terminal","terminal":{"outcome":"archived","delivered":false,"authorizedBy":"human:operator","reason":"x","decidedAt":"2026-12-21T02:00:00Z"}}`,
		"delivered outcome not delivered": `{"v":2,"ts":"2026-12-21T03:00:00Z","run":"r","state":"closed","stateKind":"terminal","status":"terminal","terminal":{"outcome":"delivered","delivered":false,"authorizedBy":"human:operator","reason":"x","decidedAt":"2026-12-21T02:00:00Z"}}`,
		"non-delivery without authority":  `{"v":2,"ts":"2026-12-21T03:00:00Z","run":"r","state":"closed","stateKind":"terminal","status":"terminal","terminal":{"outcome":"superseded","delivered":false}}`,
		"bad authority":                   `{"v":2,"ts":"2026-12-21T03:00:00Z","run":"r","state":"closed","stateKind":"terminal","status":"terminal","terminal":{"outcome":"superseded","delivered":false,"authorizedBy":"operator","reason":"x","decidedAt":"2026-12-21T02:00:00Z"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodeWorkflow([]byte(body)); err == nil {
				t.Fatalf("%s must be refused", name)
			}
		})
	}
}

func TestDecodeWorkflowRefusesAnUnknownFieldByName(t *testing.T) {
	_, err := DecodeWorkflow([]byte(`{"v":2,"ts":"2026-12-21T03:00:00Z","run":"r","state":"implemented","stateKind":"work","status":"running","legacyState":"active"}`))
	if err == nil || !strings.Contains(err.Error(), "legacyState") {
		t.Fatalf("err = %v, want an unknown-field refusal naming legacyState", err)
	}
}

func TestSuspensionSummary(t *testing.T) {
	if got := SuspensionSummary(&Suspension{Reason: ReasonQuestion}); got != "question" {
		t.Fatalf("summary = %q", got)
	}
	if got := SuspensionSummary(&Suspension{Reason: ReasonQuestion, Question: "which?", Finding: "F1"}); got != "which?\nF1" {
		t.Fatalf("summary = %q", got)
	}
}

func TestDecodeWorkflowLeaseQueueFieldsAndValidation(t *testing.T) {
	raw := []byte(`{"v":2,"ts":"2026-12-21T03:00:00Z","run":"r","state":"implemented","stateKind":"work","status":"suspended","suspension":{"reason":"lease","since":"2026-12-21T02:00:00Z","lease":{"pending":["build:global"],"ticketId":"tkt_queue","position":1,"waitersAhead":2,"ticketExpiresAt":"2026-12-21T03:15:00Z"}}}`)
	row, err := DecodeWorkflow(raw)
	if err != nil {
		t.Fatal(err)
	}
	lease := row.Suspension.Lease
	if lease == nil || lease.TicketID != "tkt_queue" || lease.Position != 1 || lease.WaitersAhead != 2 || lease.TicketExpiresAt != "2026-12-21T03:15:00Z" {
		t.Fatalf("lease queue fields = %+v", lease)
	}
	for name, body := range map[string]string{
		"bad ticket expiry": `{"v":2,"ts":"2026-12-21T03:00:00Z","run":"r","state":"implemented","stateKind":"work","status":"suspended","suspension":{"reason":"lease","since":"2026-12-21T02:00:00Z","lease":{"ticketExpiresAt":"not-a-date"}}}`,
		"negative position": `{"v":2,"ts":"2026-12-21T03:00:00Z","run":"r","state":"implemented","stateKind":"work","status":"suspended","suspension":{"reason":"lease","since":"2026-12-21T02:00:00Z","lease":{"position":-1}}}`,
	} {
		if _, err := DecodeWorkflow([]byte(body)); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}
}
