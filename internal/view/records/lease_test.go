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

func TestDecodeLeaseReadsEveryWriterState(t *testing.T) {
	for _, raw := range []string{
		`{"v":1,"ts":"2026-12-18T05:22:52Z","issue":"o/p#1","run":"r","state":"none"}`,
		`{"v":1,"ts":"2026-12-18T05:22:52Z","issue":"o/p#1","run":"r","state":"held","leaseId":"lse_1","keys":["build:global"],"acquiredAt":"2026-12-18T05:22:52Z","expiresAt":"2026-12-18T05:37:52Z"}`,
		`{"v":1,"ts":"2026-12-18T05:22:52Z","issue":"o/p#1","run":"r","state":"lease-pending","pending":{"keys":["build:global"],"attempt":2,"blockers":[{"resource":"build:global","leaseId":"lse_2","producer":"hartebeest","expiresAt":"2026-12-18T05:52:52Z","fence":20}]}}`,
	} {
		row, err := DecodeLease([]byte(raw))
		if err != nil {
			t.Fatalf("DecodeLease(%s): %v", raw, err)
		}
		if !row.State.Known() {
			t.Fatalf("state %q must be known", row.State)
		}
	}
}

func TestDecodeLeaseRefusesAnUnknownState(t *testing.T) {
	_, err := DecodeLease([]byte(`{"v":1,"ts":"2026-12-18T05:22:52Z","run":"r","state":"paused"}`))
	if err == nil || !strings.Contains(err.Error(), "not recognized") {
		t.Fatalf("error = %v, want the unrecognized state refused", err)
	}
}

func TestDecodeLeaseRefusesAnUnknownVersion(t *testing.T) {
	_, err := DecodeLease([]byte(`{"v":2,"ts":"2026-12-18T05:22:52Z","run":"r","state":"none"}`))
	if err == nil || !strings.Contains(err.Error(), "version") {
		t.Fatalf("error = %v, want the version refused", err)
	}
}

// A pending state with no key is decoded: the missing key is a finding the
// caller must report, not a reason to reject the writer's row.
func TestDecodeLeaseAllowsPendingWithoutAKey(t *testing.T) {
	row, err := DecodeLease([]byte(`{"v":1,"ts":"2026-12-18T05:22:52Z","run":"r","state":"lease-pending","pending":{"attempt":1}}`))
	if err != nil {
		t.Fatalf("DecodeLease: %v", err)
	}
	if row.Pending == nil || len(row.Pending.Keys) != 0 {
		t.Fatalf("row = %+v, want an empty pending key set", row)
	}
}

// DecodeLease carries the writer's Kudu queue ticket detail in the pending
// snapshot, both the top-level summary and any per-candidate ticket list.
func TestDecodeLeaseReadsQueueTicketDetail(t *testing.T) {
	raw := `{"v":1,"ts":"2026-12-18T05:22:52Z","run":"r","state":"lease-pending","pending":{"keys":["build:global"],"ticketId":"tkt_queue","position":1,"waitersAhead":2,"ticketExpiresAt":"2026-12-18T05:37:52Z","tickets":[{"keys":["build:global"],"ticketId":"tkt_queue","position":1,"waitersAhead":2,"expiresAt":"2026-12-18T05:37:52Z"}],"attempt":1}}`
	row, err := DecodeLease([]byte(raw))
	if err != nil {
		t.Fatalf("DecodeLease: %v", err)
	}
	if row.Pending == nil || row.Pending.TicketID != "tkt_queue" || row.Pending.Position != 1 ||
		row.Pending.WaitersAhead != 2 || row.Pending.TicketExpiresAt != "2026-12-18T05:37:52Z" {
		t.Fatalf("pending = %+v", row.Pending)
	}
	if len(row.Pending.Tickets) != 1 || row.Pending.Tickets[0].TicketID != "tkt_queue" ||
		row.Pending.Tickets[0].Position != 1 || row.Pending.Tickets[0].WaitersAhead != 2 ||
		row.Pending.Tickets[0].ExpiresAt != "2026-12-18T05:37:52Z" {
		t.Fatalf("tickets = %+v", row.Pending.Tickets)
	}
}
