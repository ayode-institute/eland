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

// StateKind is the machine's declared role for a state. It is not terminality:
// a state named `closed` is terminal only when the machine declares it so, and
// a route's execution status is read from `status` alone.
type StateKind string

const (
	StateKindWork     StateKind = "work"
	StateKindHolding  StateKind = "holding"
	StateKindTerminal StateKind = "terminal"
)

// Known reports whether the writer recorded a state kind this reader defines.
func (k StateKind) Known() bool {
	switch k {
	case StateKindWork, StateKindHolding, StateKindTerminal:
		return true
	}
	return false
}

// Status is a route's execution status. A terminal status is never inferred
// from a state name or a state kind: it requires both `status: "terminal"` and
// a terminal completion object.
type Status string

const (
	StatusQueued    Status = "queued"
	StatusRunning   Status = "running"
	StatusSuspended Status = "suspended"
	StatusTerminal  Status = "terminal"
)

// Known reports whether the status is part of the writer's version-2 vocabulary.
func (s Status) Known() bool {
	switch s {
	case StatusQueued, StatusRunning, StatusSuspended, StatusTerminal:
		return true
	}
	return false
}

// SuspensionReason explains why execution halted in the current state. A reason
// is not a state and does not change the state name.
type SuspensionReason string

const (
	ReasonQuestion   SuspensionReason = "question"
	ReasonDecision   SuspensionReason = "decision"
	ReasonFailure    SuspensionReason = "failure"
	ReasonLease      SuspensionReason = "lease"
	ReasonDependency SuspensionReason = "dependency"
	ReasonCompletion SuspensionReason = "completion"
)

// Known reports whether the writer recorded a suspension reason this reader
// defines.
func (r SuspensionReason) Known() bool {
	switch r {
	case ReasonQuestion, ReasonDecision, ReasonFailure, ReasonLease, ReasonDependency, ReasonCompletion:
		return true
	}
	return false
}

// TerminalOutcome is how a route ended. Only delivered means the goal was
// achieved; every other outcome is an authorised non-delivery.
type TerminalOutcome string

const (
	TerminalDelivered       TerminalOutcome = "delivered"
	TerminalSuperseded      TerminalOutcome = "superseded"
	TerminalWithdrawn       TerminalOutcome = "withdrawn"
	TerminalDuplicate       TerminalOutcome = "duplicate"
	TerminalNotReproducible TerminalOutcome = "not-reproducible"
	TerminalRejected        TerminalOutcome = "rejected"
	TerminalCancelled       TerminalOutcome = "cancelled"
)

// Known reports whether the writer recorded a terminal outcome this reader
// defines.
func (o TerminalOutcome) Known() bool {
	switch o {
	case TerminalDelivered, TerminalSuperseded, TerminalWithdrawn, TerminalDuplicate,
		TerminalNotReproducible, TerminalRejected, TerminalCancelled:
		return true
	}
	return false
}

// LeaseSuspension carries the attributes of a lease wait.
type LeaseSuspension struct {
	Pending         []string `json:"pending,omitempty"`
	HeldBy          string   `json:"heldBy,omitempty"`
	ExpiresAt       string   `json:"expiresAt,omitempty"`
	RetryCount      int      `json:"retryCount,omitempty"`
	TicketID        string   `json:"ticketId,omitempty"`
	Position        int      `json:"position,omitempty"`
	WaitersAhead    int      `json:"waitersAhead,omitempty"`
	TicketExpiresAt string   `json:"ticketExpiresAt,omitempty"`
}

// DependencySuspension carries the attributes of a dependency wait.
type DependencySuspension struct {
	DependsOn string `json:"dependsOn"`
	WakeWhen  string `json:"wakeWhen"`
}

// Suspension is why execution is halted in the current state. It never changes
// the state, and it never makes the route terminal.
type Suspension struct {
	Reason      SuspensionReason      `json:"reason"`
	Since       string                `json:"since"`
	Question    string                `json:"question,omitempty"`
	Finding     string                `json:"finding,omitempty"`
	DecisionRef string                `json:"decisionRef,omitempty"`
	Lease       *LeaseSuspension      `json:"lease,omitempty"`
	Dependency  *DependencySuspension `json:"dependency,omitempty"`
}

// TerminalCompletion is the completion the terminal state's agent persisted. A
// non-delivery outcome carries the authorised decision that closed the route.
type TerminalCompletion struct {
	Outcome      TerminalOutcome `json:"outcome"`
	Delivered    bool            `json:"delivered"`
	AuthorizedBy string          `json:"authorizedBy,omitempty"`
	Reason       string          `json:"reason,omitempty"`
	DecidedAt    string          `json:"decidedAt,omitempty"`
}

// Workflow is one `state/workflow.json` snapshot, version 2 only. The state is
// the machine's current state; the status is running, suspended or terminal.
// Terminality is declared by status plus the terminal object, never by the
// state name or state kind.
type Workflow struct {
	V          int                 `json:"v"`
	TS         string              `json:"ts"`
	Issue      string              `json:"issue,omitempty"`
	Run        string              `json:"run"`
	Step       string              `json:"step,omitempty"`
	Instance   string              `json:"instance,omitempty"`
	State      string              `json:"state"`
	StateKind  StateKind           `json:"stateKind"`
	Status     Status              `json:"status"`
	Suspension *Suspension         `json:"suspension,omitempty"`
	Terminal   *TerminalCompletion `json:"terminal,omitempty"`
}

// DecodeWorkflow decodes one version-2 workflow snapshot. An unknown field,
// version, state kind, status, suspension reason or terminal outcome is refused;
// there is no legacy mapping, alias or coercion.
func DecodeWorkflow(raw []byte) (Workflow, error) {
	var row Workflow
	if err := strictFields(raw, &row); err != nil {
		return Workflow{}, fmt.Errorf("decode workflow: %w", err)
	}
	if row.V != 2 {
		return Workflow{}, fmt.Errorf("decode workflow: version %d is not 2", row.V)
	}
	if strings.TrimSpace(row.State) == "" || strings.TrimSpace(row.Run) == "" {
		return Workflow{}, fmt.Errorf("decode workflow: state and run are required")
	}
	if !row.StateKind.Known() {
		return Workflow{}, fmt.Errorf("decode workflow: stateKind %q is not work, holding or terminal", row.StateKind)
	}
	if row.Status != StatusRunning && row.Status != StatusSuspended && row.Status != StatusTerminal {
		return Workflow{}, fmt.Errorf("decode workflow: status %q is not running, suspended or terminal", row.Status)
	}
	if err := validateExecution(row.Status, row.Suspension, row.Terminal); err != nil {
		return Workflow{}, fmt.Errorf("decode workflow: %w", err)
	}
	return row, nil
}

// validateExecution enforces the presence rules shared by workflow snapshots,
// queue rows and the current-attempt projection. It deliberately does not tie
// status to state kind: a refused question suspends at the current state, which
// can be a terminal state.
func validateExecution(status Status, suspension *Suspension, terminal *TerminalCompletion) error {
	switch status {
	case StatusRunning:
		if suspension != nil || terminal != nil {
			return fmt.Errorf("a running record carries no suspension or terminal")
		}
	case StatusSuspended:
		if suspension == nil || terminal != nil {
			return fmt.Errorf("a suspended record needs a suspension and no terminal")
		}
		if err := validateSuspension(suspension); err != nil {
			return err
		}
	case StatusTerminal:
		if terminal == nil || suspension != nil {
			return fmt.Errorf("a terminal record needs a terminal and no suspension")
		}
		if err := ValidateTerminalCompletion(*terminal); err != nil {
			return err
		}
	}
	return nil
}

func validateSuspension(suspension *Suspension) error {
	if suspension == nil {
		return nil
	}
	if !suspension.Reason.Known() {
		return fmt.Errorf("suspension reason %q is not question, decision, failure, lease, dependency or completion", suspension.Reason)
	}
	if strings.TrimSpace(suspension.Since) == "" {
		return fmt.Errorf("a suspension needs since")
	}
	if _, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(suspension.Since)); err != nil {
		return fmt.Errorf("suspension since %q is not RFC3339: %v", suspension.Since, err)
	}
	if suspension.Lease != nil {
		if suspension.Lease.Position < 0 {
			return fmt.Errorf("lease position must not be negative")
		}
		if suspension.Lease.WaitersAhead < 0 {
			return fmt.Errorf("lease waitersAhead must not be negative")
		}
		if strings.TrimSpace(suspension.Lease.TicketExpiresAt) != "" {
			if _, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(suspension.Lease.TicketExpiresAt)); err != nil {
				return fmt.Errorf("lease ticketExpiresAt %q is not RFC3339: %v", suspension.Lease.TicketExpiresAt, err)
			}
		}
	}
	if suspension.Dependency != nil {
		if strings.TrimSpace(suspension.Dependency.DependsOn) == "" ||
			strings.TrimSpace(suspension.Dependency.WakeWhen) == "" {
			return fmt.Errorf("a dependency suspension needs dependsOn and wakeWhen")
		}
	}
	return nil
}

// ValidateTerminal enforces the completion contract: delivered, or a
// non-delivery outcome backed by an authorised decision.
func ValidateTerminalCompletion(terminal TerminalCompletion) error {
	if !terminal.Outcome.Known() {
		return fmt.Errorf("terminal outcome %q is not recognised", terminal.Outcome)
	}
	if terminal.Delivered {
		if terminal.Outcome != TerminalDelivered {
			return fmt.Errorf("a delivered completion must have outcome %q, not %q", TerminalDelivered, terminal.Outcome)
		}
		return validateOptionalAuthority(terminal.AuthorizedBy, terminal.DecidedAt)
	}
	if terminal.Outcome == TerminalDelivered {
		return fmt.Errorf("a non-delivered completion cannot have outcome %q", TerminalDelivered)
	}
	return validateAuthority(terminal.AuthorizedBy, terminal.Reason, terminal.DecidedAt)
}

func validateAuthority(actor, reason, decidedAt string) error {
	actor = strings.TrimSpace(actor)
	if !strings.HasPrefix(actor, "human:") && !strings.HasPrefix(actor, "policy:") {
		return fmt.Errorf("authorizedBy %q must be human:<identity> or policy:<name>", actor)
	}
	if strings.TrimSpace(reason) == "" {
		return fmt.Errorf("reason is required for a non-delivery completion")
	}
	if _, err := time.Parse(time.RFC3339, strings.TrimSpace(decidedAt)); err != nil {
		return fmt.Errorf("decidedAt %q is not RFC3339: %v", decidedAt, err)
	}
	return nil
}

func validateOptionalAuthority(actor, decidedAt string) error {
	if strings.TrimSpace(actor) == "" && strings.TrimSpace(decidedAt) == "" {
		return nil
	}
	if strings.TrimSpace(actor) == "" {
		return fmt.Errorf("decidedAt needs authorizedBy")
	}
	if !strings.HasPrefix(strings.TrimSpace(actor), "human:") &&
		!strings.HasPrefix(strings.TrimSpace(actor), "policy:") {
		return fmt.Errorf("authorizedBy %q must be human:<identity> or policy:<name>", actor)
	}
	if strings.TrimSpace(decidedAt) != "" {
		if _, err := time.Parse(time.RFC3339, strings.TrimSpace(decidedAt)); err != nil {
			return fmt.Errorf("decidedAt %q is not RFC3339: %v", decidedAt, err)
		}
	}
	return nil
}

// SuspensionSummary is the human-readable cause a suspension records. The
// technical reason stays in Suspension.Reason.
func SuspensionSummary(suspension *Suspension) string {
	if suspension == nil {
		return ""
	}
	if strings.TrimSpace(suspension.Question) != "" {
		if strings.TrimSpace(suspension.Finding) != "" {
			return suspension.Question + "\n" + suspension.Finding
		}
		return suspension.Question
	}
	if strings.TrimSpace(suspension.Finding) != "" {
		return suspension.Finding
	}
	return string(suspension.Reason)
}
