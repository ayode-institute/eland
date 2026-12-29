// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package decide applies the contract's liveness decision to rows that are
// already on disk.
//
// The package contains no threshold, no timer and no heuristic. Every question
// it could be tempted to answer by inference — is the process alive, has enough
// time passed, is a socket busy — is answered by the writer's own `verdict`
// field. This package's whole job is to read that field honestly, in the
// declared order, and to say which record the answer came from.
//
// # Three refusals to guess
//
// A missing record is not a negative record. The package therefore distinguishes
// three states the contract states more compactly:
//
//   - no liveness record and no supervisor record → **unmeasured**. A missing
//     record is not a negative record; calling silence a death would be the
//     reader inventing a conclusion;
//   - no liveness record but a supervisor reporting the process alive →
//     **unmeasured**. Nothing recorded whether it is working;
//   - a supervisor reporting the process gone → **dead**, whichever half is
//     missing;
//   - no `@interventions` collection at all → the reader cannot say whether the
//     step was helped. That is different from an empty collection, or one holding
//     only lifecycle actions, which says nothing helped.
package decide

import (
	"fmt"
	"strings"
	"time"

	"github.com/ayode-institute/eland/internal/view/records"
)

// Reason names the record and rule a verdict came from, so every report can
// cite its evidence instead of asserting a conclusion.
type Reason string

const (
	// ReasonWorking is the writer's verdict, with no contrary supervision record.
	ReasonWorking Reason = "verdict-working"
	// ReasonStalled is the writer's verdict that no progress was made.
	ReasonStalled Reason = "verdict-stalled"
	// ReasonDead is the writer's own verdict that the instance is dead.
	ReasonDead Reason = "verdict-dead"
	// ReasonSupervisorNotAlive is a supervisor reporting the process gone. The
	// supervisor wins: a process it reports gone is gone, whatever the instance's
	// last progress row said.
	ReasonSupervisorNotAlive Reason = "supervisor-not-alive"
	// ReasonNoLiveness is a leaf with no liveness record at all: no local
	// `state/liveness.json` and no legacy `@liveness` row, and no supervision
	// record either. Nothing measured the instance, and a missing record is not a
	// death.
	ReasonNoLiveness Reason = "no-liveness-record"
	// ReasonUnmeasured is a leaf with no `@liveness` row whose supervisor reports
	// the process alive. Nothing recorded progress, and nothing recorded a death.
	ReasonUnmeasured Reason = "liveness-absent-supervisor-alive"
	// ReasonLeasePending is the writer's recorded route state: acquisition is
	// blocked by another holder. It is not a liveness measurement.
	ReasonLeasePending Reason = "lease-pending-recorded"
)

// InterventionState is what a leaf's `@interventions` collection says about the
// newest attempt to help the step.
//
// Recorded is separate from Newest on purpose: a collection that exists and
// holds no help row states that nothing tried to help, and a collection that does
// not exist states nothing at all. Lifecycle action rows (start-issued,
// stop-issued, adopted) are recorded in the collection but do not populate
// Newest: they are not nudge/steer help attempts.
type InterventionState struct {
	Recorded bool
	Newest   *records.InterventionLog
}

// InterventionVerdict is what the intervention record says about the step.
type InterventionVerdict string

const (
	// InterventionUnrecorded means the leaf has no `@interventions` collection.
	// The reader cannot say whether anything was attempted.
	InterventionUnrecorded InterventionVerdict = "unrecorded"
	// InterventionAbsent means the collection exists and holds no row: nothing
	// tried to help.
	InterventionAbsent InterventionVerdict = "absent"
	// InterventionDelivered means an attempt reached the session. The step was
	// helped and did not respond.
	InterventionDelivered InterventionVerdict = "delivered"
	// InterventionFailed means the newest attempt never reached the session.
	InterventionFailed InterventionVerdict = "failed"
)

// RefusalSubject is what a refusal is about, and is the whole reason the
// intervention record is read: the same idleness means something different
// depending on whether anyone tried to help.
type RefusalSubject string

const (
	// SubjectAgent means the refusal is about the agent: either nothing tried to
	// help, or it was helped and did not respond.
	SubjectAgent RefusalSubject = "agent"
	// SubjectAttempt means the refusal is about the attempt: the step was never
	// helped, so the idleness is not evidence that the agent would not respond.
	SubjectAttempt RefusalSubject = "attempt"
	// SubjectUnknown means the leaf records no interventions at all, so the
	// refusal cannot be attributed either way.
	SubjectUnknown RefusalSubject = "unknown"
)

// Decision is the outcome of applying the contract to one leaf.
type Decision struct {
	// Verdict is the conclusion. It is a writer's verdict, or the reader's
	// explicit "unmeasured".
	Verdict records.Verdict
	// Reason names the record and rule behind the verdict.
	Reason Reason
	// Refusal is the refusal text the contract requires, set for a stalled
	// verdict, and for dead and unmeasured where a caller needs the statement.
	Refusal string
	// Liveness is the row the verdict was read from, absent only when there was
	// none.
	Liveness *records.Liveness
	// Supervision is the supervisor row that was read, when the leaf had one. It
	// is evidence for every verdict, not only the one it overrules: the process
	// table is the only record a wedged agent cannot write for itself.
	Supervision *records.Supervision
	// Intervention is the newest help row (`nudge`/`steer`/`interrupt`, or
	// Eland's `wake-issued`/`wake-refused`), absent when there was none.
	Intervention *records.InterventionLog
	// InterventionVerdict says whether an attempt landed, for every verdict.
	InterventionVerdict InterventionVerdict
	// Subject says what a stalled refusal is about; empty for other verdicts.
	Subject RefusalSubject
	// Lease is the writer's route-level lease snapshot, when one was recorded.
	// It is evidence, not a second liveness measurement.
	Lease *records.Lease
	// LeaseError is a snapshot that exists but cannot be read. It never changes
	// the verdict: the liveness row is still the writer's answer.
	LeaseError string
	// Workflow is the writer's canonical workflow snapshot, when the writer
	// published one. It is separate from the liveness verdict.
	Workflow *records.Workflow
	// WorkflowError is a workflow snapshot that exists but cannot be read.
	WorkflowError string
}

// WithLease applies the writer's lease snapshot to a liveness decision. A
// pending acquisition is a recorded route status that outranks liveness: the
// route is waiting for a resource and no step is running, so "unmeasured" or a
// stale working verdict would misstate it. Every other lease state leaves the
// liveness decision unchanged and only carries the snapshot for display.
func WithLease(decision Decision, lease *records.Lease) (Decision, error) {
	if lease == nil {
		return decision, nil
	}
	if !lease.State.Known() {
		return Decision{}, fmt.Errorf("lease: state %q is not recognized", lease.State)
	}
	decision.Lease = lease
	if lease.State != records.LeasePending {
		return decision, nil
	}
	decision.Verdict = records.VerdictLeasePending
	decision.Reason = ReasonLeasePending
	decision.Refusal = LeasePendingText(lease)
	return decision, nil
}

// pendingQueueFields returns the pending writer's queue ticket detail, preferring
// the top-level summary and falling back to the first recorded ticket.
func pendingQueueFields(pending *records.LeasePendingDetail) (ticketID string, position, waitersAhead int, expires string) {
	if pending == nil {
		return "", 0, 0, ""
	}
	ticketID = pending.TicketID
	position = pending.Position
	waitersAhead = pending.WaitersAhead
	expires = pending.TicketExpiresAt
	if ticketID == "" && len(pending.Tickets) > 0 {
		ticket := pending.Tickets[0]
		ticketID = ticket.TicketID
		position = ticket.Position
		waitersAhead = ticket.WaitersAhead
		expires = ticket.ExpiresAt
	}
	return ticketID, position, waitersAhead, expires
}

// leaseQueueDetail states the writer's queue ticket attributes in one line.
func leaseQueueDetail(ticketID string, position, waitersAhead int, expires string) string {
	if ticketID == "" && position == 0 && waitersAhead == 0 && expires == "" {
		return ""
	}
	parts := make([]string, 0, 4)
	if ticketID != "" {
		parts = append(parts, "ticket "+ticketID)
	} else {
		parts = append(parts, "queue ticket not recorded")
	}
	if position > 0 {
		parts = append(parts, fmt.Sprintf("position %d", position))
	}
	if waitersAhead > 0 {
		parts = append(parts, fmt.Sprintf("waiters ahead %d", waitersAhead))
	}
	if expires != "" {
		parts = append(parts, "expires "+expires)
	}
	return "queued " + strings.Join(parts, ", ")
}

// LeasePendingText states why a route is waiting, in the writer's own terms. A
// missing key or holder is reported as missing; it is never filled from another
// source or omitted. When the writer recorded Kudu queue ticket detail, it is
// reported alongside the held-lease blockers.
func LeasePendingText(lease *records.Lease) string {
	if lease == nil || lease.Pending == nil {
		return "lease pending: the writer recorded no pending detail"
	}
	pending := lease.Pending
	lines := []string{}
	if len(pending.Keys) == 0 {
		lines = append(lines, "lease pending: the writer recorded no pending key")
	} else {
		lines = append(lines, "lease pending: "+strings.Join(pending.Keys, ", "))
	}
	ticketID, position, waitersAhead, ticketExpires := pendingQueueFields(pending)
	queueDetail := leaseQueueDetail(ticketID, position, waitersAhead, ticketExpires)
	if len(pending.Blockers) == 0 {
		if queueDetail == "" {
			lines = append(lines, "held by another instance; the writer recorded no holder")
		}
	} else {
		for _, blocker := range pending.Blockers {
			who := blocker.Producer
			if who == "" {
				who = "another instance"
			}
			detail := fmt.Sprintf("%s held by %s", blocker.Resource, who)
			if blocker.LeaseID != "" {
				detail += " (lease " + blocker.LeaseID
				if blocker.ExpiresAt != "" {
					detail += ", expires " + blocker.ExpiresAt
				}
				detail += ")"
			}
			lines = append(lines, detail)
		}
	}
	if queueDetail != "" {
		lines = append(lines, queueDetail)
	}
	if pending.Attempt > 0 {
		line := fmt.Sprintf("attempt %d", pending.Attempt)
		if pending.Deadline != "" {
			line += ", deadline " + pending.Deadline
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// Decide applies the contract to one leaf's rows.
//
// liveness is nil when the leaf has no liveness record (local or legacy).
// supervision is nil when the leaf has no supervision record (local or legacy).
// interventions carries what the leaf's intervention collection says, including
// whether it exists. The parameters are the reader's evidence, not inputs to a
// calculation.
func Decide(liveness *records.Liveness, supervision *records.Supervision, interventions InterventionState) (Decision, error) {
	decision := Decision{
		Intervention:        interventions.Newest,
		InterventionVerdict: interventionVerdict(interventions),
	}

	if liveness == nil {
		decision.Verdict = records.VerdictDead
		switch {
		case supervision != nil && supervision.Alive != nil && *supervision.Alive:
			// Nothing recorded progress, and the process is alive. That is an
			// absence of measurement, not a death.
			decision.Verdict = records.VerdictUnmeasured
			decision.Reason = ReasonUnmeasured
			decision.Supervision = supervision
			decision.Refusal = fmt.Sprintf(
				"unmeasured: no liveness record, and @supervision reports alive:true at %s — the instance is not dead, but nothing recorded whether it is making progress",
				Clock(supervision.TS))
		case supervision != nil && supervision.Alive != nil:
			decision.Reason = ReasonSupervisorNotAlive
			decision.Supervision = supervision
			decision.Refusal = fmt.Sprintf(
				"dead: no liveness record, and @supervision reports alive:false at %s", Clock(supervision.TS))
		default:
			// A missing local snapshot and a missing legacy row together are an
			// absence of measurement, not a death. The reader says so and exits
			// unmeasured; only a supervisor reporting the process gone may turn
			// silence into a death.
			decision.Verdict = records.VerdictUnmeasured
			decision.Reason = ReasonNoLiveness
			decision.Refusal = "unmeasured: no liveness record (state/liveness.json or @liveness) and no supervision record (state/supervision.json or @supervision) — the instance is not dead, but nothing measured it"
		}
		return decision, nil
	}

	if !liveness.Verdict.Known() {
		return Decision{}, fmt.Errorf("unrecognized verdict %q: this reader will not coerce a verdict it does not know", liveness.Verdict)
	}
	decision.Verdict = liveness.Verdict
	decision.Liveness = liveness
	decision.Supervision = supervision

	switch liveness.Verdict {
	case records.VerdictWorking:
		if supervision != nil && supervision.Alive != nil && !*supervision.Alive {
			decision.Verdict = records.VerdictDead
			decision.Reason = ReasonSupervisorNotAlive
			decision.Supervision = supervision
			decision.Refusal = "dead: @supervision reports alive:false — the supervisor wins over the instance's own verdict"
			return decision, nil
		}
		decision.Reason = ReasonWorking
		return decision, nil

	case records.VerdictStalled:
		decision.Reason = ReasonStalled
		decision.Subject = subjectOf(interventions)
		decision.Refusal = RefusalText(liveness, interventions)
		return decision, nil

	case records.VerdictDead:
		decision.Reason = ReasonDead
		decision.Refusal = fmt.Sprintf("dead: the instance declared itself dead at %s (idle %s)",
			liveness.LastProgressAt, Idleness(liveness.IdleMs))
		return decision, nil
	}

	return Decision{}, fmt.Errorf("unrecognized verdict %q", liveness.Verdict)
}

func interventionVerdict(interventions InterventionState) InterventionVerdict {
	if !interventions.Recorded {
		return InterventionUnrecorded
	}
	if interventions.Newest == nil {
		return InterventionAbsent
	}
	if interventions.Newest.Delivered() {
		return InterventionDelivered
	}
	return InterventionFailed
}

// subjectOf applies the contract's table: only a delivered attempt makes the
// refusal about the agent, and only a recorded attempt makes it about the
// attempt. An unrecorded collection supports neither.
func subjectOf(interventions InterventionState) RefusalSubject {
	switch interventionVerdict(interventions) {
	case InterventionFailed:
		return SubjectAttempt
	case InterventionUnrecorded:
		return SubjectUnknown
	default:
		return SubjectAgent
	}
}

// RefusalText renders the refusal the contract requires for a stalled verdict:
// the idleness, the instant a refusal may cite, every progress counter, and what
// was done to help.
//
// The instant is omitted when the writer did not record it, rather than rendered
// as an empty string: a refusal that cites nothing looks like a formatting bug,
// and a refusal that cites an invented time is worse.
func RefusalText(l *records.Liveness, interventions InterventionState) string {
	progress := l.Progress()
	idle := "idle " + Idleness(l.IdleMs)
	if clock := Clock(l.LastProgressAt); clock != "" {
		idle += " since " + clock
	}
	return fmt.Sprintf(
		"refused: agent declared stalled — %s\n (reasoning %d, content %d, toolArgs %d, endedToolCalls %d, turns %d)\n %s",
		idle,
		progress.ReasoningChars,
		progress.ContentChars,
		progress.ToolArgChars,
		progress.EndedToolCalls,
		progress.Turns,
		InterventionLine(interventions),
	)
}

// InterventionLine states what was done to help, in the terms the contract uses
// for each case, and quotes the reason whenever the step was never helped.
func InterventionLine(interventions InterventionState) string {
	newest := interventions.Newest
	if newest == nil {
		if !interventions.Recorded {
			return "tried: not recorded — this leaf has no @interventions collection, so nothing here says whether the step was helped"
		}
		return "tried: nothing — no intervention was attempted, so the refusal is about the agent"
	}
	when := Clock(newest.TS)
	if newest.Delivered() {
		return fmt.Sprintf(
			"tried: %s (%s) at %s — delivered, so the agent was helped and did not respond: the refusal is about the agent",
			newest.Label(), valueOrDash(newest.Source), when,
		)
	}
	return fmt.Sprintf(
		"tried: %s (%s) at %s — %s: %s — the step was never helped, so the refusal is about the attempt",
		newest.Label(), valueOrDash(newest.Source), when, valueOrDash(newest.OutcomeText()), newest.Reason,
	)
}

// valueOrDash renders a field, or a dash when the row did not record it.
func valueOrDash(text string) string {
	if strings.TrimSpace(text) == "" {
		return "-"
	}
	return text
}

// Idleness renders a millisecond idleness as a rounded-down duration, so a
// report never overstates how long the agent has been idle.
func Idleness(ms int64) string {
	if ms < 0 {
		return "unknown"
	}
	return (time.Duration(ms) * time.Millisecond).Truncate(time.Second).String()
}

// Clock renders an instant as a time of day.
//
// The contract's refusal shape cites a time of day, while the row carries a full
// instant. This renders the quotable form and returns "" for an absent or
// unparseable value, so a caller can omit the clause instead of printing
// nothing where a time belongs.
func Clock(rfc3339 string) string {
	if rfc3339 == "" {
		return ""
	}
	parsed, err := time.Parse(time.RFC3339Nano, rfc3339)
	if err != nil {
		return rfc3339
	}
	return parsed.UTC().Format("15:04:05Z")
}
