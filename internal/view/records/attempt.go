// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package records

import (
	"fmt"
	"strings"
	"time"
)

// Attempt is one row of Eland's `@attempts` projection: the issue's current
// attempt, as the writer recorded it. The newest row is the current attempt.
//
// The projection is not route history. The leaf's `@state` collection remains
// the last completed step, and a reader shows the attempt beside it rather than
// letting the previous attempt's terminal record mask a new ticket.
type Attempt struct {
	Version     int                 `json:"version"`
	Issue       string              `json:"issue"`
	Ticket      uint64              `json:"ticket"`
	Kind        string              `json:"kind"`
	Title       string              `json:"title,omitempty"`
	Description string              `json:"description,omitempty"`
	State       string              `json:"state,omitempty"`
	StateKind   StateKind           `json:"stateKind,omitempty"`
	Status      Status              `json:"status"`
	Suspension  *Suspension         `json:"suspension,omitempty"`
	Terminal    *TerminalCompletion `json:"terminal,omitempty"`
	RequestedAt string              `json:"requestedAt"`
	TS          string              `json:"ts"`
}

// DecodeAttempt decodes one version-2 current-attempt row. An unknown field,
// version, status, state kind, suspension reason or terminal outcome is refused;
// the projection has no legacy history to map.
func DecodeAttempt(raw []byte) (Attempt, error) {
	var row Attempt
	if err := strictFields(raw, &row); err != nil {
		return Attempt{}, fmt.Errorf("decode @attempts: %w", err)
	}
	if row.Version != 2 {
		return Attempt{}, fmt.Errorf("decode @attempts: version %d is not 2", row.Version)
	}
	if row.Ticket == 0 {
		return Attempt{}, fmt.Errorf("decode @attempts: ticket is absent")
	}
	if strings.TrimSpace(row.Issue) == "" {
		return Attempt{}, fmt.Errorf("decode @attempts: issue is absent")
	}
	if strings.TrimSpace(row.Kind) == "" {
		return Attempt{}, fmt.Errorf("decode @attempts: kind is absent")
	}
	if !row.Status.Known() {
		return Attempt{}, fmt.Errorf("decode @attempts: status %q is not queued, running, suspended or terminal", row.Status)
	}
	if err := validateQueuedExecution(row.Status, row.State, row.StateKind, row.Suspension, row.Terminal); err != nil {
		return Attempt{}, fmt.Errorf("decode @attempts: %w", err)
	}
	if err := validateAttemptInstant("requestedAt", row.RequestedAt); err != nil {
		return Attempt{}, err
	}
	if err := validateAttemptInstant("ts", row.TS); err != nil {
		return Attempt{}, err
	}
	return row, nil
}

func validateAttemptInstant(field, value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return fmt.Errorf("decode @attempts: %s is absent", field)
	}
	if _, err := time.Parse(time.RFC3339Nano, value); err != nil {
		return fmt.Errorf("decode @attempts: %s %q is not RFC3339: %v", field, value, err)
	}
	return nil
}
