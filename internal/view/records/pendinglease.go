// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package records

import (
	"encoding/json"
	"fmt"
	"strings"
)

// PendingLease is one newest queue row from `_index/@pendingLeases`. The row is
// Eland's full snapshot; older rows for the same ticket are its audit trail.
// Version 2 carries the route's state, state kind and execution status, with a
// suspension or a terminal completion when one is recorded.
type PendingLease struct {
	Version           int                 `json:"version"`
	Ticket            uint64              `json:"ticket"`
	IdempotencyKey    string              `json:"idempotencyKey"`
	Kind              string              `json:"kind"`
	Path              string              `json:"path"`
	RunDir            string              `json:"runDir,omitempty"`
	Issue             string              `json:"issue,omitempty"`
	Title             string              `json:"title,omitempty"`
	Description       string              `json:"description,omitempty"`
	Author            json.RawMessage     `json:"author,omitempty"`
	ProviderID        string              `json:"providerId,omitempty"`
	Report            string              `json:"report,omitempty"`
	MaxDuration       string              `json:"maxDuration,omitempty"`
	Priority          int                 `json:"priority,omitempty"`
	RequiredResources []string            `json:"requiredResources"`
	State             string              `json:"state,omitempty"`
	StateKind         StateKind           `json:"stateKind,omitempty"`
	Status            Status              `json:"status"`
	Suspension        *Suspension         `json:"suspension,omitempty"`
	Terminal          *TerminalCompletion `json:"terminal,omitempty"`
	DecisionFile      string              `json:"decisionFile,omitempty"`
	Action            string              `json:"action,omitempty"`
	RequestedAt       string              `json:"requestedAt"`
	UpdatedAt         string              `json:"updatedAt,omitempty"`
	StartedAt         string              `json:"startedAt,omitempty"`
	Attempts          int                 `json:"attempts"`
	LastAttemptAt     string              `json:"lastAttemptAt,omitempty"`
	NextAttemptAt     string              `json:"nextAttemptAt,omitempty"`
	LastError         string              `json:"lastError,omitempty"`
	Blockers          []string            `json:"blockers"`
	Position          int                 `json:"position,omitempty"`
	PID               int                 `json:"pid,omitempty"`
	LogPath           string              `json:"logPath,omitempty"`
	Reopened          bool                `json:"reopened,omitempty"`
	// AutoResumeAttempts and AutoResumeAnchor record the writer's bounded
	// automatic recovery of a transient infrastructure stop.
	AutoResumeAttempts int    `json:"autoResumeAttempts,omitempty"`
	AutoResumeAnchor   string `json:"autoResumeAnchor,omitempty"`
}

// DecodePendingLease decodes one version-2 Eland queue row. An unknown field,
// version, status, state kind, suspension reason or terminal outcome is refused;
// there is no legacy mapping.
func DecodePendingLease(raw []byte) (PendingLease, error) {
	var row PendingLease
	if err := strictFields(raw, &row); err != nil {
		return PendingLease{}, fmt.Errorf("decode @pendingLeases: %w", err)
	}
	if row.Version != 2 {
		return PendingLease{}, fmt.Errorf("decode @pendingLeases: version %d is not 2", row.Version)
	}
	if row.Ticket == 0 {
		return PendingLease{}, fmt.Errorf("decode @pendingLeases: ticket is absent")
	}
	if !row.Status.Known() {
		return PendingLease{}, fmt.Errorf("decode @pendingLeases: status %q is not queued, running, suspended or terminal", row.Status)
	}
	if err := validateQueuedExecution(row.Status, row.State, row.StateKind, row.Suspension, row.Terminal); err != nil {
		return PendingLease{}, fmt.Errorf("decode @pendingLeases: %w", err)
	}
	return row, nil
}

// Active reports whether the ticket is still in the queue. queued, running and
// suspended are active; only terminal is finished.
func (p PendingLease) Active() bool {
	return p.Status != StatusTerminal
}

// validateQueuedExecution applies the shared execution rules to a queue row. A
// queued ticket and a running ticket claimed before its first workflow snapshot
// may have no route state; a state they do name must be a complete, known pair.
func validateQueuedExecution(status Status, state string, kind StateKind, suspension *Suspension, terminal *TerminalCompletion) error {
	trimmedState := strings.TrimSpace(state)
	switch status {
	case StatusQueued:
		if (trimmedState == "") != (kind == "") {
			return fmt.Errorf("a queued ticket carries both state and stateKind or neither")
		}
		if trimmedState != "" && !kind.Known() {
			return fmt.Errorf("a queued ticket's stateKind %q is not work, holding or terminal", kind)
		}
		if suspension != nil || terminal != nil {
			return fmt.Errorf("a queued ticket carries no suspension or terminal")
		}
		return nil
	case StatusRunning:
		// Eland claims a running ticket before the first workflow snapshot, so
		// the admission row can legitimately have no state yet. A state it does
		// name must still be a complete, known pair.
		if trimmedState != "" && !kind.Known() {
			return fmt.Errorf("a running ticket's stateKind %q is not work, holding or terminal", kind)
		}
		if (trimmedState == "") != (kind == "") {
			return fmt.Errorf("a running ticket carries both state and stateKind or neither")
		}
		return validateExecution(status, suspension, terminal)
	case StatusTerminal:
		if trimmedState == "" {
			return fmt.Errorf("a terminal ticket needs state")
		}
		if !kind.Known() {
			return fmt.Errorf("a terminal ticket's stateKind %q is not work, holding or terminal", kind)
		}
		return validateExecution(status, suspension, terminal)
	case StatusSuspended:
		// A writer may suspend before any machine state is recorded: an
		// authoring refusal, or an exit with no readable workflow. The status
		// and the suspension are the record; the state is optional and must
		// be either absent or a known pair.
		if (trimmedState == "") != (kind == "") {
			return fmt.Errorf("a suspended ticket carries both state and stateKind or neither")
		}
		if trimmedState != "" && !kind.Known() {
			return fmt.Errorf("a suspended ticket's stateKind %q is not work, holding or terminal", kind)
		}
		return validateExecution(status, suspension, terminal)
	}
	return fmt.Errorf("status %q is not recognized", status)
}
