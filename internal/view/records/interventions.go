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

// InterventionKind is what was attempted.
type InterventionKind string

const (
	// InterventionNudge is the harness prompting a step that stopped checkpointing.
	InterventionNudge InterventionKind = "nudge"
	// InterventionSteer is a correction delivered into the running session.
	InterventionSteer InterventionKind = "steer"
	// InterventionInterrupt stops the turn.
	InterventionInterrupt InterventionKind = "interrupt"
)

// Known reports whether k is a kind this contract defines.
func (k InterventionKind) Known() bool {
	switch k {
	case InterventionNudge, InterventionSteer, InterventionInterrupt:
		return true
	}
	return false
}

// InterventionSource is who attempted it. One record covers both, so a failure
// is attributable without a second collection.
type InterventionSource string

const (
	SourceHarness  InterventionSource = "harness"
	SourceOperator InterventionSource = "operator"
)

// Known reports whether s is a source this contract defines.
func (s InterventionSource) Known() bool {
	switch s {
	case SourceHarness, SourceOperator:
		return true
	}
	return false
}

// DeliveryMode is the inbox mode the attempt used. A `steer` is delivered before
// the next model call; a `queue` waits behind current work.
type DeliveryMode string

const (
	DeliverySteer DeliveryMode = "steer"
	DeliveryQueue DeliveryMode = "queue"
)

// Known reports whether d is a delivery mode this contract defines.
func (d DeliveryMode) Known() bool {
	switch d {
	case DeliverySteer, DeliveryQueue:
		return true
	}
	return false
}

// InterventionOutcome is whether the attempt reached the session.
type InterventionOutcome string

const (
	// OutcomeDelivered means the item reached the session.
	OutcomeDelivered InterventionOutcome = "delivered"
	// OutcomeRefused means something declined the attempt before it reached the
	// session: no live instance, a 409, an inbox item never accepted.
	OutcomeRefused InterventionOutcome = "refused"
	// OutcomeUndelivered means the attempt was accepted but never arrived.
	OutcomeUndelivered InterventionOutcome = "undelivered"
)

// Known reports whether o is an outcome this contract defines.
func (o InterventionOutcome) Known() bool {
	switch o {
	case OutcomeDelivered, OutcomeRefused, OutcomeUndelivered:
		return true
	}
	return false
}

// Delivered reports whether the attempt reached the session. Every other
// outcome means the step was never helped.
func (o InterventionOutcome) Delivered() bool { return o == OutcomeDelivered }

// Intervention is one `@interventions` row: one attempt to correct a running
// step, recorded whatever the result.
//
// A refusal is a record, not an absence. An attempted intervention that never
// arrived is the explanation for a stall that persisted, and it is
// indistinguishable from no attempt at all unless it is written down.
type Intervention struct {
	Common
	Kind        InterventionKind    `json:"kind"`
	Source      InterventionSource  `json:"source"`
	Delivery    DeliveryMode        `json:"delivery,omitempty"`
	Outcome     InterventionOutcome `json:"outcome"`
	Reason      string              `json:"reason,omitempty"`
	InboxID     string              `json:"inboxID,omitempty"`
	Text        string              `json:"text,omitempty"`
	TextDigest  string              `json:"textDigest,omitempty"`
	Interrupted bool                `json:"interrupted,omitempty"`
}

// InterventionLog is the union the writers of `@interventions` have produced: the
// contract's nudge/steer/interrupt row and Eland's own action row
// (wake-issued, wake-refused, start-issued, stop-issued, adopted, ...).
//
// A log reader reads this union because a row that chose the other vocabulary is
// still a real attempt or a real lifecycle action, and reporting it unreadable
// would hide the one record that says what was tried. The distinction that
// matters is whether the row is an attempt to HELP a running step: a contract
// nudge/steer/interrupt, or Eland's wake-issued/wake-refused. Other Eland actions
// are lifecycle facts and are displayed without being counted as a nudge/steer.
type InterventionLog struct {
	Common
	Kind     string `json:"kind,omitempty"`
	Action   string `json:"action,omitempty"`
	Source   string `json:"source,omitempty"`
	Outcome  string `json:"outcome,omitempty"`
	Delivery string `json:"delivery,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// DecodeInterventionLog decodes either spelling of an `@interventions` row.
func DecodeInterventionLog(raw []byte) (InterventionLog, error) {
	var row InterventionLog
	if err := json.Unmarshal(raw, &row); err != nil {
		return InterventionLog{}, fmt.Errorf("decode @interventions: %w", err)
	}
	return row, nil
}

// Eland's help actions. `wake-issued` means the wake reached the session;
// `wake-refused` means it did not. The other action names are lifecycle facts
// and are not help attempts.
const (
	ActionWakeIssued  = "wake-issued"
	ActionWakeRefused = "wake-refused"
)

// Label names the row's vocabulary: its `kind` when it carries the contract's
// spelling, otherwise its `action`.
func (r InterventionLog) Label() string {
	if r.Kind != "" {
		return r.Kind
	}
	return r.Action
}

// IsHelp reports whether the row is an attempt to help a running step.
//
// A contract `nudge`, `steer` or `interrupt` is a help attempt. Eland's
// `wake-issued` and `wake-refused` are help attempts. `start-issued`,
// `stop-issued`, `adopted` and the other lifecycle actions are not: they say what
// Eland did to the session, not that the step was helped.
func (r InterventionLog) IsHelp() bool {
	switch InterventionKind(r.Kind) {
	case InterventionNudge, InterventionSteer, InterventionInterrupt:
		return true
	}
	switch r.Action {
	case ActionWakeIssued, ActionWakeRefused:
		return true
	}
	return false
}

// Delivered reports whether the help attempt reached the session.
//
// A contract row's `outcome` is authoritative. An Eland wake row's action name is
// authoritative, because that vocabulary records the result as the action itself.
func (r InterventionLog) Delivered() bool {
	if InterventionKind(r.Kind).Known() {
		return InterventionOutcome(r.Outcome).Delivered()
	}
	return r.Action == ActionWakeIssued
}

// Failed reports whether the row is a help attempt that did not reach the session.
func (r InterventionLog) Failed() bool { return r.IsHelp() && !r.Delivered() }

// NewestHelp returns the newest help row in file order, or nil when the rows hold
// no help attempt. Lifecycle action rows are skipped, so a newer start/stop/adopt
// row cannot hide the nudge/steer/wake the refusal must cite.
func NewestHelp(rows []InterventionLog) *InterventionLog {
	for index := len(rows) - 1; index >= 0; index-- {
		if rows[index].IsHelp() {
			row := rows[index]
			return &row
		}
	}
	return nil
}

// OutcomeText returns the outcome to display: the recorded outcome when the row
// has one, otherwise the outcome an Eland wake action implies.
func (r InterventionLog) OutcomeText() string {
	if r.Outcome != "" {
		return r.Outcome
	}
	switch r.Action {
	case ActionWakeIssued:
		return "delivered"
	case ActionWakeRefused:
		return "refused"
	}
	return ""
}

// DecodeIntervention decodes one `@interventions` row.
//
// The decode refuses a row whose vocabulary it does not know, and a row that
// failed without saying why. Both are the row's defects, not the reader's
// uncertainty: coercing a new kind into a known one, or reporting a refusal with
// no reason, would hide exactly the fact the collection exists to preserve.
func DecodeIntervention(raw []byte) (Intervention, error) {
	var row Intervention
	if err := strict(raw, &row); err != nil {
		return Intervention{}, fmt.Errorf("decode @interventions: %w", err)
	}
	if !row.Kind.Known() {
		return Intervention{}, fmt.Errorf("decode @interventions: unrecognized kind %q", row.Kind)
	}
	if !row.Source.Known() {
		return Intervention{}, fmt.Errorf("decode @interventions: unrecognized source %q", row.Source)
	}
	if row.Delivery != "" && !row.Delivery.Known() {
		return Intervention{}, fmt.Errorf("decode @interventions: unrecognized delivery %q", row.Delivery)
	}
	if !row.Outcome.Known() {
		return Intervention{}, fmt.Errorf("decode @interventions: unrecognized outcome %q", row.Outcome)
	}
	if !row.Outcome.Delivered() && strings.TrimSpace(row.Reason) == "" {
		return Intervention{}, fmt.Errorf("decode @interventions: outcome %q without a reason; a refusal must say why", row.Outcome)
	}
	return row, nil
}

// Validate reports the first rule the row breaks, or "" when it keeps all of
// them. It is the check verification uses, so a defect can be reported against a
// leaf instead of aborting the whole pass.
func (i Intervention) Validate() string {
	if !i.Kind.Known() {
		return fmt.Sprintf("kind %q is not one of nudge, steer or interrupt", i.Kind)
	}
	if !i.Source.Known() {
		return fmt.Sprintf("source %q is not one of harness or operator", i.Source)
	}
	if i.Delivery != "" && !i.Delivery.Known() {
		return fmt.Sprintf("delivery %q is not one of steer or queue", i.Delivery)
	}
	if !i.Outcome.Known() {
		return fmt.Sprintf("outcome %q is not one of delivered, refused or undelivered", i.Outcome)
	}
	if !i.Outcome.Delivered() && strings.TrimSpace(i.Reason) == "" {
		return fmt.Sprintf("outcome %q carries no reason, so a later reader cannot tell whether to retry", i.Outcome)
	}
	if i.Text != "" && i.TextDigest == "" {
		return "text without textDigest: the digest is the identity, the text is the explanation"
	}
	return ""
}
