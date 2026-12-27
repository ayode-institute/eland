// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package records

import (
	"strings"
	"testing"
)

func TestDecodePendingLeaseQueued(t *testing.T) {
	row, err := DecodePendingLease([]byte(`{"version":2,"ticket":1842,"idempotencyKey":"run:/x","kind":"run","path":"/x","issue":"o/p#1","requiredResources":["build:global"],"status":"queued","action":"enqueue","requestedAt":"2026-12-18T18:00:00Z","blockers":["build:global"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if row.Ticket != 1842 || row.Status != StatusQueued || row.State != "" ||
		len(row.Blockers) != 1 || !row.Active() {
		t.Fatalf("row = %+v", row)
	}
}

func TestDecodePendingLeaseRunning(t *testing.T) {
	row, err := DecodePendingLease([]byte(`{"version":2,"ticket":7,"kind":"route","path":"/r","issue":"o/p#2","requiredResources":[],"status":"running","state":"implemented","stateKind":"work","requestedAt":"2026-12-18T18:00:00Z","blockers":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != StatusRunning || row.State != "implemented" ||
		row.StateKind != StateKindWork || !row.Active() {
		t.Fatalf("row = %+v", row)
	}
}

// A running ticket claimed before its first workflow snapshot has no state yet.
// The admission row is still valid; a state it names must be a complete pair.
func TestDecodePendingLeaseRunningWithoutState(t *testing.T) {
	row, err := DecodePendingLease([]byte(`{"version":2,"ticket":7,"kind":"route","path":"/r","issue":"o/p#2","requiredResources":[],"status":"running","requestedAt":"2026-12-18T18:00:00Z","blockers":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != StatusRunning || row.State != "" || row.StateKind != "" || !row.Active() {
		t.Fatalf("row = %+v, want a state-less running row", row)
	}
}

func TestDecodePendingLeaseSuspendedLease(t *testing.T) {
	row, err := DecodePendingLease([]byte(`{"version":2,"ticket":7,"kind":"route","path":"/r","issue":"o/p#2","requiredResources":["build:global"],"status":"suspended","state":"pull-request","stateKind":"work","suspension":{"reason":"lease","since":"2026-12-18T18:00:00Z","finding":"build:global is held","lease":{"pending":["build:global"],"heldBy":"hartebeest:o/p#9","expiresAt":"2026-12-18T18:45:00Z","retryCount":2}},"requestedAt":"2026-12-18T18:00:00Z","blockers":["build:global"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != StatusSuspended || row.Suspension == nil ||
		row.Suspension.Reason != ReasonLease || row.Suspension.Lease == nil ||
		row.Suspension.Lease.HeldBy != "hartebeest:o/p#9" ||
		row.Suspension.Lease.RetryCount != 2 || !row.Active() {
		t.Fatalf("row = %+v", row)
	}
}

func TestDecodePendingLeaseSuspendedDependency(t *testing.T) {
	row, err := DecodePendingLease([]byte(`{"version":2,"ticket":7,"kind":"route","path":"/r","issue":"o/p#2","requiredResources":[],"status":"suspended","state":"planned","stateKind":"work","suspension":{"reason":"dependency","since":"2026-12-18T18:00:00Z","dependency":{"dependsOn":"o/p#1","wakeWhen":"terminal"}},"requestedAt":"2026-12-18T18:00:00Z","blockers":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if row.Suspension == nil || row.Suspension.Dependency == nil ||
		row.Suspension.Dependency.DependsOn != "o/p#1" ||
		row.Suspension.Dependency.WakeWhen != "terminal" {
		t.Fatalf("row = %+v", row)
	}
}

func TestDecodePendingLeaseTerminal(t *testing.T) {
	delivered, err := DecodePendingLease([]byte(`{"version":2,"ticket":7,"kind":"route","path":"/r","issue":"o/p#2","requiredResources":[],"status":"terminal","state":"closed","stateKind":"terminal","terminal":{"outcome":"delivered","delivered":true},"requestedAt":"2026-12-18T18:00:00Z","blockers":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if delivered.Active() || delivered.Terminal == nil || !delivered.Terminal.Delivered {
		t.Fatalf("delivered = %+v", delivered)
	}
	closed, err := DecodePendingLease([]byte(`{"version":2,"ticket":8,"kind":"route","path":"/r","issue":"o/p#3","requiredResources":[],"status":"terminal","state":"closed","stateKind":"terminal","terminal":{"outcome":"cancelled","delivered":false,"authorizedBy":"human:operator","reason":"cancelled before launch","decidedAt":"2026-12-18T18:00:00Z"},"requestedAt":"2026-12-18T18:00:00Z","blockers":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if closed.Active() || closed.Terminal == nil || closed.Terminal.Delivered ||
		closed.Terminal.Outcome != TerminalCancelled {
		t.Fatalf("closed = %+v", closed)
	}
}

// Eland's bounded automatic recovery records its anchor and attempt count on
// the queue row. A row carrying them is still a normal version-2 ticket, not an
// unknown-field refusal.
func TestDecodePendingLeaseAutoResume(t *testing.T) {
	row, err := DecodePendingLease([]byte(`{"version":2,"ticket":393,"kind":"route","path":"/r","issue":"o/p#2","requiredResources":[],"status":"queued","state":"implementing","stateKind":"work","action":"auto-resume","autoResumeAnchor":"implementing/implementing-1","autoResumeAttempts":1,"lastAttemptAt":"2026-12-25T18:38:12Z","requestedAt":"2026-12-25T17:47:22Z","blockers":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if row.Ticket != 393 || row.Status != StatusQueued || row.Action != "auto-resume" ||
		row.AutoResumeAnchor != "implementing/implementing-1" || row.AutoResumeAttempts != 1 {
		t.Fatalf("row = %+v, want the recorded automatic recovery attributes", row)
	}
}

func TestDecodePendingLeaseRefusals(t *testing.T) {
	for name, body := range map[string]string{
		"version 1":                 `{"version":1,"ticket":1,"status":"queued"}`,
		"unknown field":             `{"version":2,"ticket":1,"status":"queued","state":"queued","legacyState":"pending"}`,
		"unknown status":            `{"version":2,"ticket":1,"status":"active"}`,
		"missing ticket":            `{"version":2,"status":"queued"}`,
		"running with half state":   `{"version":2,"ticket":1,"status":"running","state":"planned"}`,
		"queued with half state":    `{"version":2,"ticket":1,"status":"queued","state":"planned"}`,
		"suspended without since":   `{"version":2,"ticket":1,"status":"suspended","state":"planned","stateKind":"work","suspension":{"reason":"question"}}`,
		"terminal without terminal": `{"version":2,"ticket":1,"status":"terminal","state":"closed","stateKind":"terminal"}`,
		"stateKind terminal suspended question is valid shape but unknown kind": `{"version":2,"ticket":1,"status":"suspended","state":"closed","stateKind":"finished","suspension":{"reason":"question","since":"2026-12-20T00:00:00Z"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodePendingLease([]byte(body)); err == nil {
				t.Fatalf("%s must be refused", name)
			}
		})
	}
}

func TestDecodePendingLeaseAcceptsSuspendedTerminalState(t *testing.T) {
	row, err := DecodePendingLease([]byte(`{"version":2,"ticket":9,"kind":"route","path":"/r","issue":"o/p#9","requiredResources":[],"status":"suspended","state":"closed","stateKind":"terminal","suspension":{"reason":"question","since":"2026-12-20T00:00:00Z","question":"confirm closing?"},"requestedAt":"2026-12-18T18:00:00Z","blockers":[]}`))
	if err != nil {
		t.Fatalf("a question suspended at a terminal state must be readable: %v", err)
	}
	if row.Status != StatusSuspended || row.StateKind != StateKindTerminal ||
		row.Terminal != nil || row.Suspension == nil || row.Suspension.Reason != ReasonQuestion {
		t.Fatalf("row = %+v", row)
	}
}

func TestDecodePendingLeaseRefusesUnknownFieldByName(t *testing.T) {
	_, err := DecodePendingLease([]byte(`{"version":2,"ticket":1,"status":"queued","phase":"starting"}`))
	if err == nil || !strings.Contains(err.Error(), "phase") {
		t.Fatalf("err = %v, want an unknown-field refusal naming phase", err)
	}
}

// A ticket may suspend before any machine state is recorded: an authoring
// refusal or an exit with no readable workflow. Status and suspension are the
// record; the reader must not require a state it was never given.
func TestDecodePendingLeaseSuspendedWithoutState(t *testing.T) {
	row, err := DecodePendingLease([]byte(`{"version":2,"ticket":9,"kind":"author","path":"/checkout","issue":"o/p#1","requiredResources":[],"status":"suspended","suspension":{"reason":"decision","since":"2026-12-21T10:00:00Z","question":"inspect the refusal"},"requestedAt":"2026-12-21T09:00:00Z","blockers":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != StatusSuspended || row.State != "" || row.StateKind != "" || !row.Active() {
		t.Fatalf("row = %+v, want a state-less suspension", row)
	}
}
