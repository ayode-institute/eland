// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package records

import (
	"testing"
)

func TestDecodeAttemptRunning(t *testing.T) {
	row, err := DecodeAttempt([]byte(`{"version":2,"issue":"o/p#1","ticket":78,"kind":"author","state":"implemented","stateKind":"work","status":"running","requestedAt":"2026-12-21T02:30:00Z","ts":"2026-12-21T02:30:05Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	if row.Ticket != 78 || row.Kind != "author" || row.Status != StatusRunning ||
		row.State != "implemented" || row.RequestedAt == "" || row.TS == "" {
		t.Fatalf("row = %+v", row)
	}
}

func TestDecodeAttemptQueued(t *testing.T) {
	row, err := DecodeAttempt([]byte(`{"version":2,"issue":"o/p#1","ticket":77,"kind":"route","status":"queued","requestedAt":"2026-12-21T02:30:00Z","ts":"2026-12-21T02:30:01Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != StatusQueued || row.State != "" {
		t.Fatalf("row = %+v", row)
	}
}

// Eland claims a ticket before the first workflow snapshot, so a running
// admission row may have no state yet. The state is not invented; it arrives
// with the next row.
func TestDecodeAttemptRunningWithoutState(t *testing.T) {
	row, err := DecodeAttempt([]byte(`{"version":2,"issue":"o/p#1","ticket":78,"kind":"route","status":"running","requestedAt":"2026-12-21T02:30:00Z","ts":"2026-12-21T02:30:05Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != StatusRunning || row.State != "" || row.StateKind != "" {
		t.Fatalf("attempt = %+v, want a state-less running row", row)
	}
}

func TestDecodeAttemptSuspendedAndTerminal(t *testing.T) {
	suspended, err := DecodeAttempt([]byte(`{"version":2,"issue":"o/p#1","ticket":78,"kind":"author","state":"closed","stateKind":"terminal","status":"suspended","suspension":{"reason":"question","since":"2026-12-20T00:00:00Z","question":"confirm?"},"requestedAt":"2026-12-21T02:30:00Z","ts":"2026-12-21T02:30:05Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	if suspended.Status != StatusSuspended || suspended.Suspension == nil ||
		suspended.StateKind != StateKindTerminal || suspended.Terminal != nil {
		t.Fatalf("suspended = %+v", suspended)
	}
	terminal, err := DecodeAttempt([]byte(`{"version":2,"issue":"o/p#1","ticket":78,"kind":"author","state":"closed","stateKind":"terminal","status":"terminal","terminal":{"outcome":"superseded","delivered":false,"authorizedBy":"policy:supersede","reason":"newer attempt","decidedAt":"2026-12-21T02:31:00Z"},"requestedAt":"2026-12-21T02:30:00Z","ts":"2026-12-21T02:30:05Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	if terminal.Status != StatusTerminal || terminal.Terminal == nil ||
		terminal.Terminal.Outcome != TerminalSuperseded || terminal.Terminal.Delivered {
		t.Fatalf("terminal = %+v", terminal)
	}
}

func TestDecodeAttemptRefusals(t *testing.T) {
	for name, body := range map[string]string{
		"version 1":      `{"version":1,"issue":"o/p#1","ticket":78,"kind":"author","status":"running","state":"implemented","stateKind":"work","requestedAt":"2026-12-21T02:30:00Z","ts":"2026-12-21T02:30:05Z"}`,
		"unknown field":  `{"version":2,"issue":"o/p#1","ticket":78,"kind":"author","status":"queued","phase":"starting","requestedAt":"2026-12-21T02:30:00Z","ts":"2026-12-21T02:30:05Z"}`,
		"unknown status": `{"version":2,"issue":"o/p#1","ticket":78,"kind":"author","status":"active","state":"implemented","stateKind":"work","requestedAt":"2026-12-21T02:30:00Z","ts":"2026-12-21T02:30:05Z"}`,
		"no ticket":      `{"version":2,"issue":"o/p#1","kind":"author","status":"queued","requestedAt":"2026-12-21T02:30:00Z","ts":"2026-12-21T02:30:05Z"}`,
		"no issue":       `{"version":2,"ticket":78,"kind":"author","status":"queued","requestedAt":"2026-12-21T02:30:00Z","ts":"2026-12-21T02:30:05Z"}`,
		"no kind":        `{"version":2,"issue":"o/p#1","ticket":78,"status":"queued","requestedAt":"2026-12-21T02:30:00Z","ts":"2026-12-21T02:30:05Z"}`,
		"no requested":   `{"version":2,"issue":"o/p#1","ticket":78,"kind":"author","status":"queued","ts":"2026-12-21T02:30:05Z"}`,
		"no updated":     `{"version":2,"issue":"o/p#1","ticket":78,"kind":"author","status":"queued","requestedAt":"2026-12-21T02:30:00Z"}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodeAttempt([]byte(body)); err == nil {
				t.Fatalf("%s must be refused", name)
			}
		})
	}
}

// A state name is writer-defined; the version-2 reader does not special-case
// the retired vocabulary. What it refuses is a status or kind it does not know.
func TestDecodeAttemptDoesNotSpecialCaseAStateName(t *testing.T) {
	row, err := DecodeAttempt([]byte(`{"version":2,"issue":"o/p#1","ticket":78,"kind":"author","state":"needs-human","stateKind":"holding","status":"running","requestedAt":"2026-12-21T02:30:00Z","ts":"2026-12-21T02:30:05Z"}`))
	if err != nil {
		t.Fatalf("a writer-defined state name must not be refused: %v", err)
	}
	if row.State != "needs-human" {
		t.Fatalf("state = %q", row.State)
	}
}

func TestDecodeAttemptSuspendedWithoutState(t *testing.T) {
	row, err := DecodeAttempt([]byte(`{"version":2,"issue":"o/p#1","ticket":79,"kind":"author","status":"suspended","suspension":{"reason":"failure","since":"2026-12-21T10:00:00Z","finding":"workflow not recorded"},"requestedAt":"2026-12-21T09:00:00Z","ts":"2026-12-21T10:00:00Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != StatusSuspended || row.State != "" || row.StateKind != "" {
		t.Fatalf("attempt = %+v, want a state-less suspension", row)
	}
}
