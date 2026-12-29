// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package corpus_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ayode-institute/eland/internal/view/records"
	"github.com/ayode-institute/eland/internal/view/render"
)

// The workflow corpus is the version-2 read contract in bytes: a running work
// state, suspended work and holding states, a question suspended in a terminal
// state, both terminal outcomes, and one refusal per closed-schema rule.
func TestWorkflowCorpus(t *testing.T) {
	dir := filepath.Join("testdata", "workflow")
	at, err := time.Parse(time.RFC3339, "2026-12-21T12:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]struct {
		status  records.Status
		state   string
		kind    records.StateKind
		outcome records.TerminalOutcome
		display string
	}{
		"canonical-running-work.json": {
			status: records.StatusRunning, state: "implemented", kind: records.StateKindWork,
			display: "implemented",
		},
		"canonical-suspended-work.json": {
			status: records.StatusSuspended, state: "implemented", kind: records.StateKindWork,
			display: "suspended 36h",
		},
		"canonical-suspended-holding.json": {
			status: records.StatusSuspended, state: "disposition", kind: records.StateKindHolding,
			display: "suspended 48h · holding: disposition",
		},
		"canonical-suspended-terminal-state.json": {
			status: records.StatusSuspended, state: "closed", kind: records.StateKindTerminal,
			display: "suspended 10h",
		},
		"canonical-terminal-delivered.json": {
			status: records.StatusTerminal, state: "closed", kind: records.StateKindTerminal,
			outcome: records.TerminalDelivered, display: "closed delivered",
		},
		"canonical-terminal-authorized.json": {
			status: records.StatusTerminal, state: "closed", kind: records.StateKindTerminal,
			outcome: records.TerminalSuperseded, display: "closed superseded",
		},
	} {
		t.Run(name, func(t *testing.T) {
			body, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			row, err := records.DecodeWorkflow(body)
			if err != nil {
				t.Fatal(err)
			}
			if row.Status != want.status || row.State != want.state || row.StateKind != want.kind {
				t.Fatalf("row = %+v, want status=%s state=%s kind=%s", row, want.status, want.state, want.kind)
			}
			if want.outcome != "" && (row.Terminal == nil || row.Terminal.Outcome != want.outcome) {
				t.Fatalf("terminal = %+v, want outcome %s", row.Terminal, want.outcome)
			}
			if got := render.DisplayWorkflow(&row, at); got != want.display {
				t.Fatalf("display = %q, want %q", got, want.display)
			}
			// Every accepted row round-trips through the writer's own encoding.
			encoded, err := json.Marshal(row)
			if err != nil {
				t.Fatal(err)
			}
			again, err := records.DecodeWorkflow(encoded)
			if err != nil {
				t.Fatalf("round trip: %v", err)
			}
			if again.Status != row.Status || again.State != row.State ||
				again.StateKind != row.StateKind {
				t.Fatalf("round trip = %+v, want %+v", again, row)
			}
		})
	}
}

// The suspended terminal-state fixture is the model detail that a refused
// question suspends the current state without making it terminal. The terminal
// object is absent and the display must say suspended.
func TestSuspendedTerminalStateIsNotTerminal(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("testdata", "workflow", "canonical-suspended-terminal-state.json"))
	if err != nil {
		t.Fatal(err)
	}
	row, err := records.DecodeWorkflow(body)
	if err != nil {
		t.Fatal(err)
	}
	if row.Terminal != nil {
		t.Fatalf("a suspended row carries a terminal: %+v", row.Terminal)
	}
	at, _ := time.Parse(time.RFC3339, "2026-12-21T12:00:00Z")
	if got := render.DisplayWorkflow(&row, at); !strings.HasPrefix(got, "suspended") {
		t.Fatalf("display = %q, want suspended despite stateKind terminal", got)
	}
}

// A missing suspension timestamp is refused by the decoder. The display has no
// age to state and would say only "suspended"; refusing keeps every accepted
// row displayable and keeps the two behaviours from diverging.
func TestWorkflowCorpusRefusesAMissingSuspensionTimestamp(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("testdata", "workflow", "missing-suspension-since.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := records.DecodeWorkflow(body); err == nil || !strings.Contains(err.Error(), "since") {
		t.Fatalf("err = %v, want a missing-since refusal", err)
	}
	// The display's last line of defense states no invented age.
	at, _ := time.Parse(time.RFC3339, "2026-12-21T12:00:00Z")
	workflow := &records.Workflow{
		Status:     records.StatusSuspended,
		Suspension: &records.Suspension{Reason: records.ReasonQuestion},
	}
	if got := render.DisplayWorkflow(workflow, at); got != "suspended" {
		t.Fatalf("display = %q, want suspended alone", got)
	}
}

func TestWorkflowCorpusRefusals(t *testing.T) {
	for name, want := range map[string]string{
		"unknown-field.json":      "legacyState",
		"unknown-state-kind.json": "stateKind",
		"unknown-status.json":     "status",
	} {
		t.Run(name, func(t *testing.T) {
			body, err := os.ReadFile(filepath.Join("testdata", "workflow", name))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := records.DecodeWorkflow(body); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("err = %v, want a refusal naming %q", err, want)
			}
		})
	}
}

// The queue corpus uses the same version-2 execution model: a suspended lease
// wait and an authorised terminal cancellation.
func TestQueueCorpus(t *testing.T) {
	at, _ := time.Parse(time.RFC3339, "2026-12-21T12:00:00Z")
	leaseBody, err := os.ReadFile(filepath.Join("testdata", "workflow", "queue-suspended-lease.json"))
	if err != nil {
		t.Fatal(err)
	}
	lease, err := records.DecodePendingLease(leaseBody)
	if err != nil {
		t.Fatal(err)
	}
	if lease.Status != records.StatusSuspended || lease.Suspension == nil ||
		lease.Suspension.Reason != records.ReasonLease || lease.Suspension.Lease == nil ||
		lease.Suspension.Lease.HeldBy == "" {
		t.Fatalf("lease = %+v", lease)
	}
	if lease.Suspension.Lease.TicketID != "tkt_queue" || lease.Suspension.Lease.Position != 1 ||
		lease.Suspension.Lease.WaitersAhead != 2 || lease.Suspension.Lease.TicketExpiresAt == "" {
		t.Fatalf("queue lease fields = %+v", lease.Suspension.Lease)
	}
	if got := render.QueueSummary(&lease, at); !strings.Contains(got, "suspended 28h 30m") ||
		!strings.Contains(got, "queue ticket tkt_queue") || !strings.Contains(got, "position 1") ||
		!strings.Contains(got, "waiters ahead 2") || !strings.Contains(got, "ticket expires ") {
		t.Fatalf("summary = %q, want the elapsed suspension and queue ticket", got)
	}
	if lines := strings.Join(render.QueueLines(&lease, at), "\n"); !strings.Contains(lines, "queue ticket tkt_queue") ||
		!strings.Contains(lines, "queue position 1") || !strings.Contains(lines, "waiters ahead 2") {
		t.Fatalf("lines = %q, want recorded queue ticket details", lines)
	}

	autoResumeBody, err := os.ReadFile(filepath.Join("testdata", "workflow", "queue-auto-resume.json"))
	if err != nil {
		t.Fatal(err)
	}
	autoResume, err := records.DecodePendingLease(autoResumeBody)
	if err != nil {
		t.Fatal(err)
	}
	if autoResume.Status != records.StatusQueued || autoResume.Action != "auto-resume" ||
		autoResume.AutoResumeAnchor != "implementing/implementing-1" || autoResume.AutoResumeAttempts != 1 {
		t.Fatalf("auto-resume = %+v", autoResume)
	}

	terminalBody, err := os.ReadFile(filepath.Join("testdata", "workflow", "queue-terminal-authorized.json"))
	if err != nil {
		t.Fatal(err)
	}
	terminal, err := records.DecodePendingLease(terminalBody)
	if err != nil {
		t.Fatal(err)
	}
	if terminal.Status != records.StatusTerminal || terminal.Active() ||
		terminal.Terminal == nil || terminal.Terminal.Delivered ||
		terminal.Terminal.Outcome != records.TerminalCancelled {
		t.Fatalf("terminal = %+v", terminal)
	}
}
