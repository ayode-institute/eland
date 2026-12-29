// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package decide

import (
	"strings"
	"testing"

	"github.com/ayode-institute/eland/internal/view/records"
)

func pendingLease() *records.Lease {
	return &records.Lease{
		V: 1, State: records.LeasePending, Run: "r",
		Pending: &records.LeasePendingDetail{
			Keys: []string{"build:global", "stack:development/example/blue"},
			Blockers: []records.LeaseBlocker{
				{Resource: "build:global", LeaseID: "lse_2", Producer: "hartebeest", ExpiresAt: "2026-12-18T05:52:52Z"},
				{Resource: "stack:development/example/blue", LeaseID: "lse_3", Producer: "hartebeest", ExpiresAt: "2026-12-18T05:52:52Z"},
			},
			TicketID: "tkt_queue", Position: 2, WaitersAhead: 1, TicketExpiresAt: "2026-12-18T05:45:00Z",
			Attempt: 2, Deadline: "2026-12-18T06:00:00Z",
		},
	}
}

// A pending lease is a recorded route status, not a liveness verdict: it
// overrides unmeasured, dead and a stale working row.
func TestLeasePendingOutranksLiveness(t *testing.T) {
	for name, prepared := range map[string]Decision{
		"unmeasured": {Verdict: records.VerdictUnmeasured, Reason: ReasonNoLiveness},
		"dead":       {Verdict: records.VerdictDead, Reason: ReasonDead},
		"working":    {Verdict: records.VerdictWorking, Reason: ReasonWorking},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := WithLease(prepared, pendingLease())
			if err != nil {
				t.Fatalf("WithLease: %v", err)
			}
			if got.Verdict != records.VerdictLeasePending {
				t.Fatalf("verdict = %s, want lease-pending", got.Verdict)
			}
			if got.Reason != ReasonLeasePending {
				t.Fatalf("reason = %s, want %s", got.Reason, ReasonLeasePending)
			}
			for _, want := range []string{"build:global", "stack:development/example/blue", "hartebeest", "lse_2", "lse_3", "tkt_queue", "position 2", "waiters ahead 1", "expires 2026-12-18T05:45:00Z", "attempt 2"} {
				if !strings.Contains(got.Refusal, want) {
					t.Errorf("refusal %q must contain %q", got.Refusal, want)
				}
			}
		})
	}
}

// A pending state with no key reports the missing key; it does not render blank
// and does not borrow a key from another source.
func TestLeasePendingWithoutAKeyReportsTheMissingKey(t *testing.T) {
	lease := pendingLease()
	lease.Pending.Keys = nil
	got, err := WithLease(Decision{Verdict: records.VerdictUnmeasured}, lease)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Refusal, "no pending key") {
		t.Fatalf("refusal = %q, want the missing key reported", got.Refusal)
	}
}

// A held or empty snapshot carries evidence without changing the liveness
// verdict.
func TestLeaseThatIsNotPendingLeavesTheVerdictUnchanged(t *testing.T) {
	for _, state := range []records.LeaseState{records.LeaseNone, records.LeaseHeld} {
		prepared := Decision{Verdict: records.VerdictWorking, Reason: ReasonWorking}
		got, err := WithLease(prepared, &records.Lease{V: 1, State: state})
		if err != nil {
			t.Fatal(err)
		}
		if got.Verdict != records.VerdictWorking || got.Reason != ReasonWorking {
			t.Fatalf("state %s changed the verdict to %s/%s", state, got.Verdict, got.Reason)
		}
		if got.Lease == nil || got.Lease.State != state {
			t.Fatalf("state %s did not carry the lease evidence: %+v", state, got.Lease)
		}
	}
}

func TestWithLeaseRefusesAnUnknownState(t *testing.T) {
	_, err := WithLease(Decision{}, &records.Lease{V: 1, State: "paused"})
	if err == nil || !strings.Contains(err.Error(), "not recognized") {
		t.Fatalf("error = %v, want the unknown state refused", err)
	}
}

// A ticket recorded only in the tickets list still renders its queue detail,
// and a queue wait without held blockers does not invent a holder.
func TestLeasePendingTextReadsQueueTicketListAndDoesNotInventAHolder(t *testing.T) {
	lease := &records.Lease{
		V: 1, State: records.LeasePending, Run: "r",
		Pending: &records.LeasePendingDetail{
			Keys: []string{"build:global"},
			Tickets: []records.LeaseQueueTicket{{
				Keys: []string{"build:global"}, TicketID: "tkt_list", Position: 1, WaitersAhead: 2, ExpiresAt: "2026-12-18T05:45:00Z",
			}},
			Attempt: 1,
		},
	}
	got, err := WithLease(Decision{Verdict: records.VerdictUnmeasured}, lease)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"tkt_list", "position 1", "waiters ahead 2", "expires 2026-12-18T05:45:00Z"} {
		if !strings.Contains(got.Refusal, want) {
			t.Errorf("refusal %q must contain %q", got.Refusal, want)
		}
	}
	if strings.Contains(got.Refusal, "held by another instance") {
		t.Fatalf("refusal %q invented a held blocker for a queue-only wait", got.Refusal)
	}
}
