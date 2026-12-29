// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package records

import "fmt"

// LeaseState is the writer's route-level lease state, not a liveness verdict.
// A live route records "none" before its first span opens; a missing record is
// not a zero and is reported by the reader as "not recorded".
type LeaseState string

const (
	// LeaseNone is a route that holds no lease.
	LeaseNone LeaseState = "none"
	// LeaseHeld is a route holding one lease.
	LeaseHeld LeaseState = "held"
	// LeasePending is a route waiting for a held resource. It is not a failure:
	// it is the serialization the lease exists to provide.
	LeasePending LeaseState = "lease-pending"
)

// Known reports whether a state is one a writer may emit. An unrecognized state
// is refused rather than coerced.
func (s LeaseState) Known() bool {
	switch s {
	case LeaseNone, LeaseHeld, LeasePending:
		return true
	}
	return false
}

// LeaseBlocker is one held resource that prevents an acquisition.
type LeaseBlocker struct {
	Resource  string `json:"resource"`
	LeaseID   string `json:"leaseId"`
	Producer  string `json:"producer,omitempty"`
	Subject   string `json:"subject,omitempty"`
	Run       string `json:"run,omitempty"`
	Instance  string `json:"instance,omitempty"`
	ExpiresAt string `json:"expiresAt"`
	Fence     uint64 `json:"fence,omitempty"`
}

// LeaseQueueTicket is one pending Kudu FIFO ticket recorded by the writer.
type LeaseQueueTicket struct {
	Keys         []string `json:"keys"`
	TicketID     string   `json:"ticketId"`
	Position     int      `json:"position,omitempty"`
	WaitersAhead int      `json:"waitersAhead,omitempty"`
	ExpiresAt    string   `json:"expiresAt,omitempty"`
}

// LeasePending is what a blocked acquisition recorded.
type LeasePendingDetail struct {
	Keys            []string           `json:"keys"`
	Blockers        []LeaseBlocker     `json:"blockers,omitempty"`
	Tickets         []LeaseQueueTicket `json:"tickets,omitempty"`
	TicketID        string             `json:"ticketId,omitempty"`
	Position        int                `json:"position,omitempty"`
	WaitersAhead    int                `json:"waitersAhead,omitempty"`
	TicketExpiresAt string             `json:"ticketExpiresAt,omitempty"`
	Attempt         int                `json:"attempt"`
	Since           string             `json:"since,omitempty"`
	Deadline        string             `json:"deadline,omitempty"`
}

// Lease is one `state/lease.json` snapshot, written beside liveness.json and
// supervision.json. It is the writer's row, not the reader's inference.
type Lease struct {
	V          int                 `json:"v"`
	TS         string              `json:"ts"`
	Issue      string              `json:"issue,omitempty"`
	Run        string              `json:"run"`
	Step       string              `json:"step,omitempty"`
	Instance   string              `json:"instance,omitempty"`
	State      LeaseState          `json:"state"`
	LeaseID    string              `json:"leaseId,omitempty"`
	Keys       []string            `json:"keys,omitempty"`
	AcquiredAt string              `json:"acquiredAt,omitempty"`
	ExpiresAt  string              `json:"expiresAt,omitempty"`
	Pending    *LeasePendingDetail `json:"pending,omitempty"`
}

// DecodeLease decodes one lease snapshot. The state vocabulary is closed: an
// unknown state is refused, because a reader that guesses at a new value reports
// a fiction. A pending state with no key is decoded and reported by the caller
// as a missing key; absent detail is a finding, not a decode failure.
func DecodeLease(raw []byte) (Lease, error) {
	var row Lease
	if err := strict(raw, &row); err != nil {
		return Lease{}, fmt.Errorf("decode lease: %w", err)
	}
	if row.V != 1 {
		return Lease{}, fmt.Errorf("decode lease: version %d is not 1", row.V)
	}
	if !row.State.Known() {
		return Lease{}, fmt.Errorf("decode lease: state %q is not recognized", row.State)
	}
	return row, nil
}
