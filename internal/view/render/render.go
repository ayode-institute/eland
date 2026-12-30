// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package render turns conclusions into output.
//
// Every document carries the root it was read from and the instant it was read
// at, so a report can never be mistaken for a statement about another tree or
// another moment. Nothing is truncated silently: a document that omits rows says
// so, and the omission is a field the caller can test.
package render

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/ayode-institute/eland/internal/view/decide"
	"github.com/ayode-institute/eland/internal/view/records"
	"github.com/ayode-institute/eland/internal/view/verify"
)

// Instance is one live instance's conclusion.
type Instance struct {
	Key          string              `json:"key"`
	Issue        string              `json:"issue,omitempty"`
	Title        string              `json:"title,omitempty"`
	Description  string              `json:"description,omitempty"`
	IssueError   string              `json:"issueError,omitempty"`
	Agent        string              `json:"agent,omitempty"`
	Step         string              `json:"step,omitempty"`
	Instance     string              `json:"instance,omitempty"`
	State        string              `json:"state,omitempty"`
	Verdict      string              `json:"verdict"`
	Reason       string              `json:"reason"`
	Idle         string              `json:"idle,omitempty"`
	LastProgress string              `json:"lastProgressAt,omitempty"`
	ProgressSeq  uint64              `json:"progressSeq,omitempty"`
	SinceStart   *records.SinceStart `json:"sinceStart,omitempty"`
	Refusal      string              `json:"refusal,omitempty"`
	Error        string              `json:"error,omitempty"`
	// InterventionVerdict says whether an attempt reached the session: absent,
	// delivered or failed.
	InterventionVerdict string `json:"interventionVerdict,omitempty"`
	// Subject says what a stalled refusal is about: the agent or the attempt.
	Subject string `json:"subject,omitempty"`
	// Intervention is the newest help attempt, absent when nothing tried to help.
	Intervention *records.InterventionLog `json:"intervention,omitempty"`
	// LogFailures is how many writes this instance could not keep. A non-zero
	// value means the record itself is incomplete, so a reader must say so.
	LogFailures int64 `json:"logFailures,omitempty"`
	// Model is the model identity the writer recorded, as provenance.
	Model string `json:"model,omitempty"`
	// Message is the message shape the writer recorded, not a measurement.
	Message string `json:"message,omitempty"`
	// SessionID is the OpenCode session the instance is speaking to, when the
	// writer recorded one.
	SessionID string `json:"sessionId,omitempty"`
	// Process is the supervisor's view of the instance, when one published it.
	// It is the only record a wedged agent cannot write for itself.
	Process *Process `json:"process,omitempty"`
	// Lease is the writer's route-level lease snapshot, when one was recorded.
	// It is absent when the writer recorded nothing, which is not "no lease held".
	Lease *records.Lease `json:"lease,omitempty"`
	// LeaseError is a snapshot that exists but cannot be read. The liveness
	// verdict is unaffected; the lease question is reported as refused.
	LeaseError string `json:"leaseError,omitempty"`
	// Queue is Eland's newest pending-launch row for the issue, when one was
	// recorded. It is scheduling evidence, not a liveness verdict.
	Queue *records.PendingLease `json:"pendingLease,omitempty"`
	// Attempt is Eland's newest current-attempt projection for the issue. It is
	// the ticket that is queued or running now, which the leaf's `@state` is not.
	Attempt *records.Attempt `json:"attempt,omitempty"`
	// AttemptError is a projection row that exists but cannot be read.
	AttemptError string `json:"attemptError,omitempty"`
	// Workflow is the writer-read canonical workflow state, separate from the
	// liveness verdict.
	Workflow *records.Workflow `json:"workflow,omitempty"`
	// WorkflowSource names which writer record supplied the canonical current
	// state: snapshot, queue or attempt. The newest writer record wins.
	WorkflowSource string `json:"workflowSource,omitempty"`
	// PreviousWorkflow is the superseded leaf snapshot when a newer queue or
	// attempt record is current. It is history only and never drives status,
	// questions or actions.
	PreviousWorkflow *records.Workflow `json:"previousWorkflow,omitempty"`
	// PreviousWorkflowSource names the superseded record's source.
	PreviousWorkflowSource string `json:"previousWorkflowSource,omitempty"`
	// WorkflowError is a workflow snapshot that exists but cannot be read.
	WorkflowError string `json:"workflowError,omitempty"`
	// Control is the newest Sassaby @control row for the current instance. It is
	// authoritative for the pause/resume control state.
	Control *records.Control `json:"control,omitempty"`
	// ControlError is a @control collection that exists but cannot be read.
	ControlError string `json:"controlError,omitempty"`
}

// Process is what the process table says about one instance.
type Process struct {
	PID          int    `json:"pid"`
	Alive        bool   `json:"alive"`
	RSSBytes     int64  `json:"rssBytes,omitempty"`
	CPUTicks     int64  `json:"cpuTicks,omitempty"`
	OpenFiles    int    `json:"openFiles,omitempty"`
	JournalSeq   int64  `json:"lastJournalSeq,omitempty"`
	JournalAgeMs int64  `json:"lastJournalAgeMs,omitempty"`
	Agent        string `json:"agent,omitempty"`
	Step         string `json:"step,omitempty"`
	Instance     string `json:"instance,omitempty"`
	Issue        string `json:"issue,omitempty"`
	// Run is the supervisor's run key: <host>/<date>/<time>-<pid>-<role>, which
	// names Klipspringer's own run directory. It is not Hartebeest's route id.
	Run              string `json:"run,omitempty"`
	SupervisingAgent string `json:"supervisingAgent,omitempty"`
}

// SuspendedVerdict is the board status of a route whose execution status is
// suspended. It is a status about the route, not a liveness verdict from a
// writer's row: the route is halted in its current state, waiting for a
// question, decision, failure, completion, lease or dependency.
const SuspendedVerdict = "suspended"

// SucceededVerdict is the board status of a terminal route whose outcome is
// delivered.
const SucceededVerdict = "succeeded"

// ClosedVerdict is the board status of a terminal route with an authorised
// non-delivery outcome. It is a decided closure, never a failure to report.
const ClosedVerdict = "closed"

// QueuedVerdict is Eland's pending-launch status for a run or route that has not
// started yet. Like SuspendedVerdict it is a route status, not a liveness verdict.
const QueuedVerdict = "queued"

// FailedVerdict is Eland's terminal launch failure. It is distinct from the
// liveness verdict "dead": the queue could not start the route.
const FailedVerdict = "failed"

// DisplayVerdict renders a verdict or route status for a human reader. The JSON
// vocabulary stays the writer's (`lease-pending`); only the display carries the
// space the prose states.
func DisplayVerdict(verdict string) string {
	if verdict == string(records.VerdictLeasePending) {
		return "lease pending"
	}
	return verdict
}

// Live is the document `oribi live` prints.
type Live struct {
	Root      string `json:"root"`
	ReadAt    string `json:"readAt"`
	Links     int    `json:"links"`
	Succeeded int    `json:"succeeded"`
	Closed    int    `json:"closed"`
	Suspended int    `json:"suspended"`
	Attention int    `json:"attention"`
	Waiting   int    `json:"waiting"`
	// Stale counts index entries whose workflow record is absent, unreadable or
	// says the route is still running. They are reported, never silently dropped.
	Stale     int        `json:"stale,omitempty"`
	Instances []Instance `json:"instances"`
	// QueueError reports an unreadable _index/@pendingLeases collection. The
	// live rows still stand; the queue question is refused, not omitted.
	QueueError string `json:"queueError,omitempty"`
}

// Show is the document `oribi show` prints for one issue.
type Show struct {
	Root          string                    `json:"root"`
	ReadAt        string                    `json:"readAt"`
	Issue         string                    `json:"issue"`
	Leaf          string                    `json:"leaf"`
	Via           *records.Pointer          `json:"via,omitempty"`
	Found         bool                      `json:"found"`
	Decision      *Instance                 `json:"decision,omitempty"`
	Session       *records.Session          `json:"session,omitempty"`
	Tools         *records.Tools            `json:"tools,omitempty"`
	Summary       *records.Summary          `json:"summary,omitempty"`
	Turn          *Turn                     `json:"turn,omitempty"`
	Supervision   *records.Supervision      `json:"supervision,omitempty"`
	Interventions []records.InterventionLog `json:"interventions,omitempty"`
	// InterventionsRecorded distinguishes an empty collection from an absent one.
	InterventionsRecorded bool     `json:"interventionsRecorded"`
	Collections           []string `json:"collections,omitempty"`

	// State is the `@state` route history, newest first, bounded to the report's
	// limit. StateTotal is the whole collection's count, so a bounded report can
	// say what it left out.
	State      []records.RouteState `json:"state,omitempty"`
	StateTotal int                  `json:"stateTotal,omitempty"`
	// Route is the newest `@state` row: the current route state and result.
	Route *records.RouteState `json:"route,omitempty"`
	// StateDir is the local state directory the reader resolved, whether or not
	// the local snapshots exist.
	StateDir string `json:"stateDir,omitempty"`
	// TelemetryDir is the local telemetry directory the reader resolved, when
	// one exists. Provider/summary/tool detail below may come from it.
	TelemetryDir string `json:"telemetryDir,omitempty"`
	// Queue is Eland's newest pending-launch row for this issue, when one was
	// recorded.
	Queue *records.PendingLease `json:"pendingLease,omitempty"`
	// QueueError is an unreadable _index/@pendingLeases collection.
	QueueError string `json:"queueError,omitempty"`
	// Attempt is Eland's newest current-attempt projection for this issue.
	Attempt *records.Attempt `json:"attempt,omitempty"`
	// AttemptError is a projection row that exists but cannot be read.
	AttemptError string `json:"attemptError,omitempty"`
	// Workflow is the writer-read canonical workflow state for this issue.
	Workflow *records.Workflow `json:"workflow,omitempty"`
	// Escalation is the versioned record a human-decision suspension points at,
	// when it can be read.
	Escalation *records.Escalation `json:"escalation,omitempty"`
	// EscalationRef is the record path the suspension names.
	EscalationRef string `json:"escalationRef,omitempty"`
	// EscalationError is a named escalation record that exists but cannot be read.
	EscalationError string `json:"escalationError,omitempty"`
	// Arbiter is the selected step's recorded arbiter decisions, newest first.
	Arbiter []string `json:"arbiter,omitempty"`
	// WorkflowSource names which writer record supplied the canonical current
	// state: snapshot, queue or attempt.
	WorkflowSource string `json:"workflowSource,omitempty"`
	// PreviousWorkflow is the superseded leaf snapshot when a newer queue or
	// attempt record is current.
	PreviousWorkflow *records.Workflow `json:"previousWorkflow,omitempty"`
	// PreviousWorkflowSource names the superseded record's source.
	PreviousWorkflowSource string `json:"previousWorkflowSource,omitempty"`
	// WorkflowError is a workflow snapshot that exists but cannot be read.
	WorkflowError string `json:"workflowError,omitempty"`
	// LivenessSource and SupervisionSource say whether each current record came
	// from the local file or from the legacy collection.
	LivenessSource    string `json:"livenessSource,omitempty"`
	SupervisionSource string `json:"supervisionSource,omitempty"`
}

// Question is one recorded question, escalation or response. It is a display
// row: every field comes from a step record or a queue row, and an absent field
// stays absent.
type Question struct {
	Key            string   `json:"key,omitempty"`
	Issue          string   `json:"issue"`
	CorrelationID  string   `json:"correlationId,omitempty"`
	Ticket         uint64   `json:"ticket,omitempty"`
	Step           string   `json:"step,omitempty"`
	State          string   `json:"state,omitempty"`
	Kind           string   `json:"kind,omitempty"`
	Status         string   `json:"status"`
	Actor          string   `json:"actor,omitempty"`
	At             string   `json:"at,omitempty"`
	Owner          string   `json:"owner,omitempty"`
	Question       string   `json:"question,omitempty"`
	Finding        string   `json:"finding,omitempty"`
	Decision       string   `json:"decision,omitempty"`
	Answer         string   `json:"answer,omitempty"`
	Outcome        string   `json:"outcome,omitempty"`
	Artifacts      []string `json:"artifacts,omitempty"`
	Reason         string   `json:"reason,omitempty"`
	AuthorizedBy   string   `json:"authorizedBy,omitempty"`
	DecidedAt      string   `json:"decidedAt,omitempty"`
	Record         string   `json:"record,omitempty"`
	QuestionRecord string   `json:"questionRecord,omitempty"`
	ResponseRecord string   `json:"responseRecord,omitempty"`
	RunDir         string   `json:"runDir,omitempty"`
	StepDir        string   `json:"stepDir,omitempty"`
	LaunchFile     string   `json:"launchFile,omitempty"`
	DecisionRef    string   `json:"decisionRef,omitempty"`
	DecisionFile   string   `json:"decisionFile,omitempty"`
	Error          string   `json:"error,omitempty"`
	Open           bool     `json:"open"`
	Answerable     bool     `json:"answerable"`
	// Actionable is true only when the canonical current ticket is suspended for
	// a human decision. A superseded snapshot decision is never actionable.
	Actionable bool `json:"actionable,omitempty"`
}

// Questions is the document `oribi questions` prints.
type Questions struct {
	Root        string     `json:"root"`
	ReadAt      string     `json:"readAt"`
	Count       int        `json:"count"`
	Open        int        `json:"open"`
	Escalations int        `json:"escalations,omitempty"`
	Answered    int        `json:"answered"`
	Decisions   int        `json:"decisions,omitempty"`
	Resolved    int        `json:"resolved,omitempty"`
	Rows        []Question `json:"rows"`
}

// Interventions is the document `oribi interventions` prints.
type Interventions struct {
	Root     string                    `json:"root"`
	ReadAt   string                    `json:"readAt"`
	Issue    string                    `json:"issue"`
	Leaf     string                    `json:"leaf"`
	Count    int                       `json:"count"`
	Recorded bool                      `json:"recorded"`
	Rows     []records.InterventionLog `json:"rows"`
	// Newest is the newest help row over the whole collection, even when Rows is
	// bounded for display. It is the row a refusal cites.
	Newest *records.InterventionLog `json:"newest,omitempty"`
}

// Turn is the classification of a leaf's last provider finish.
type Turn struct {
	Outcome string `json:"outcome"`
	Basis   string `json:"basis"`
	Request string `json:"reqId,omitempty"`
}

// Row is one index row, printed verbatim because the index is the launcher's
// statement and not the reader's conclusion.
type Row struct {
	Values []string `json:"values"`
}

// Index is the document `oribi agents` and `oribi runs` print.
type Index struct {
	Root   string     `json:"root"`
	ReadAt string     `json:"readAt"`
	Name   string     `json:"index"`
	Rows   [][]string `json:"rows"`
}

// Verify is the document `oribi verify` prints.
type Verify struct {
	Root       string           `json:"root"`
	ReadAt     string           `json:"readAt"`
	Leaves     int              `json:"leaves"`
	Worst      string           `json:"worst"`
	AnyFinding bool             `json:"anyFinding"`
	Findings   []verify.Finding `json:"findings"`
}

// StateText is the full state phrase shown on the selected record's state line,
// matching the ST code table: queued, author routing, executing, holding, the
// suspension phrase, terminal or unknown.
func StateText(status, kind, stateKind, suspensionReason, verdict, outcome string) string {
	if status == "" {
		status = verdict
	}
	switch status {
	case "queued":
		return "queued"
	case "running":
		if kind == "author" {
			return "author routing"
		}
		if stateKind == "holding" {
			return "holding"
		}
		return "executing"
	case "suspended":
		if phrase := SuspensionPhrase(suspensionReason); phrase != "" {
			return phrase
		}
		return "suspended"
	case "lease-pending":
		return SuspensionPhrase("lease")
	case "terminal":
		return "terminal"
	case "working", "stalled", "dead":
		return "executing"
	case "succeeded", "closed":
		return "terminal"
	default:
		return "unknown"
	}
}

// ControlCode is the compact ST cell for an active pause/resume control state:
// pr for pause-requested, p for paused (pause-effective) and rr for
// resume-requested. The running state and an absent row return "", leaving the
// route's ordinary code unchanged.
func ControlCode(state string) string {
	switch state {
	case string(records.ControlStatePauseRequested):
		return "pr"
	case string(records.ControlStatePauseEffective):
		return "p"
	case string(records.ControlStateResumeRequested):
		return "rr"
	default:
		return ""
	}
}

// ControlPhrase is the full human description shown on the selected record's
// state line for an active control state.
func ControlPhrase(state string) string {
	switch state {
	case string(records.ControlStatePauseRequested):
		return "pause requested"
	case string(records.ControlStatePauseEffective):
		return "paused"
	case string(records.ControlStateResumeRequested):
		return "resume requested"
	default:
		return ""
	}
}

// SuspensionCode is the compact ST cell for a suspended route: sq, sf, sl, sd
// or se for question, failure, lease, decision and external dependency. Other
// or absent reasons keep the generic suspended marker.
func SuspensionCode(reason string) string {
	switch reason {
	case "question":
		return "sq"
	case "failure":
		return "sf"
	case "lease":
		return "sl"
	case "decision":
		return "sd"
	case "dependency":
		return "se"
	default:
		return "s"
	}
}

// SuspensionPhrase is the full human text of a suspension reason, shown as the
// first line of the selected record.
func SuspensionPhrase(reason string) string {
	switch reason {
	case "question":
		return "suspended because of question"
	case "failure":
		return "suspended because of failure"
	case "lease":
		return "suspended because awaiting lease"
	case "decision":
		return "suspended because of decision"
	case "dependency":
		return "suspended because of external dependency"
	case "completion":
		return "suspended because of completion"
	default:
		return ""
	}
}

// DisplayWorkflow renders a version-2 workflow record for a reader. Running is
// the current state. Suspended is `suspended <elapsed>`, with `holding: <state>`
// when the state kind is holding; the elapsed time is display-only and never
// changes the status. Terminal is `<state> <outcome>`.
func DisplayWorkflow(workflow *records.Workflow, at time.Time) string {
	if workflow == nil {
		return "not recorded"
	}
	switch workflow.Status {
	case records.StatusQueued:
		return "queued"
	case records.StatusSuspended:
		text := "suspended"
		if elapsed, ok := suspensionElapsed(workflow.Suspension, at); ok {
			text += " " + elapsed
		}
		if workflow.StateKind == records.StateKindHolding && workflow.State != "" {
			text += " · holding: " + workflow.State
		}
		return text
	case records.StatusTerminal:
		outcome := ""
		if workflow.Terminal != nil {
			outcome = string(workflow.Terminal.Outcome)
		}
		switch {
		case workflow.State != "" && outcome != "":
			return workflow.State + " " + outcome
		case workflow.State != "":
			return workflow.State
		default:
			return "terminal " + outcome
		}
	case records.StatusRunning:
		if workflow.State == "" {
			return "running"
		}
		return workflow.State
	}
	if workflow.State != "" {
		return workflow.State
	}
	return "not recorded"
}

// suspensionElapsed renders how long a suspension has lasted. A missing or
// unparseable timestamp has no age to show: the caller says `suspended` alone
// rather than inventing a duration. The decoder refuses such a row, so this
// branch is a last line of defense for a hand-built record, never a second
// meaning.
func suspensionElapsed(suspension *records.Suspension, at time.Time) (string, bool) {
	if suspension == nil || strings.TrimSpace(suspension.Since) == "" {
		return "", false
	}
	since, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(suspension.Since))
	if err != nil || at.Before(since) {
		return "", false
	}
	return compactElapsed(at.Sub(since)), true
}

// compactElapsed states a suspension's age in at most two units. It is display
// only: no caller may use it to decide a status.
func compactElapsed(d time.Duration) string {
	total := int64(d / time.Second)
	hours := total / 3600
	minutes := (total % 3600) / 60
	seconds := total % 60
	switch {
	case hours > 0 && minutes > 0:
		return fmt.Sprintf("%dh %dm", hours, minutes)
	case hours > 0:
		return fmt.Sprintf("%dh", hours)
	case minutes > 0 && seconds > 0:
		return fmt.Sprintf("%dm %ds", minutes, seconds)
	case minutes > 0:
		return fmt.Sprintf("%dm", minutes)
	default:
		return fmt.Sprintf("%ds", seconds)
	}
}

// WorkflowLines renders the writer's version-2 workflow record. A missing field
// is stated as not recorded, never inferred from liveness, a lease or a route.
func WorkflowLines(workflow *records.Workflow, at time.Time) []string {
	if workflow == nil {
		return []string{"workflow   not recorded"}
	}
	lines := []string{"workflow   " + DisplayWorkflow(workflow, at)}
	if workflow.Status != records.StatusQueued {
		lines = append(lines, "           status "+string(workflow.Status))
		lines = append(lines, "           state kind "+string(workflow.StateKind))
	}
	if workflow.Status == records.StatusSuspended && workflow.Suspension != nil {
		suspension := workflow.Suspension
		lines = append(lines, "           reason "+string(suspension.Reason))
		lines = append(lines, "           since "+workflowValue(suspension.Since, "not recorded"))
		if suspension.Question != "" {
			lines = append(lines, "           question "+suspension.Question)
		}
		if suspension.Finding != "" {
			lines = append(lines, "           finding "+suspension.Finding)
		}
		if suspension.DecisionRef != "" {
			lines = append(lines, "           decision "+suspension.DecisionRef)
		}
		if suspension.Lease != nil {
			keys := "not recorded"
			if len(suspension.Lease.Pending) > 0 {
				keys = strings.Join(suspension.Lease.Pending, ", ")
			}
			lines = append(lines, "           pending lease "+keys)
			lines = append(lines, "           held by "+workflowValue(suspension.Lease.HeldBy, "not recorded"))
			lines = append(lines, "           expires "+workflowValue(suspension.Lease.ExpiresAt, "not recorded"))
			lines = append(lines, fmt.Sprintf("           retry count %d", suspension.Lease.RetryCount))
			lines = append(lines, leaseQueueLines("           ", suspension.Lease)...)
		}
		if suspension.Dependency != nil {
			lines = append(lines, "           parked on "+workflowValue(suspension.Dependency.DependsOn, "not recorded"))
			lines = append(lines, "           wake when "+workflowValue(suspension.Dependency.WakeWhen, "not recorded"))
		}
	}
	if workflow.Status == records.StatusTerminal && workflow.Terminal != nil {
		terminal := workflow.Terminal
		lines = append(lines, "           outcome "+string(terminal.Outcome))
		lines = append(lines, fmt.Sprintf("           delivered %t", terminal.Delivered))
		if terminal.AuthorizedBy != "" {
			lines = append(lines, "           authorized by "+terminal.AuthorizedBy)
		}
		if terminal.Reason != "" {
			lines = append(lines, "           reason "+terminal.Reason)
		}
		if terminal.DecidedAt != "" {
			lines = append(lines, "           decided at "+terminal.DecidedAt)
		}
	}
	return lines
}

// AttemptSummary is the one-line current-attempt statement, cited to Eland's
// `@attempts` projection. It names the ticket a reader should show, separately
// from the leaf's last completed step.
func AttemptSummary(attempt *records.Attempt, at time.Time) string {
	if attempt == nil {
		return ""
	}
	status := DisplayWorkflow(&records.Workflow{
		Status: attempt.Status, State: attempt.State, StateKind: attempt.StateKind,
		Suspension: attempt.Suspension, Terminal: attempt.Terminal,
	}, at)
	parts := []string{
		fmt.Sprintf("current attempt ticket %d", attempt.Ticket),
		attempt.Kind, status,
	}
	parts = append(parts, "requested "+attempt.RequestedAt)
	if attempt.TS != "" && attempt.TS != attempt.RequestedAt {
		parts = append(parts, "updated "+attempt.TS)
	}
	return strings.Join(parts, " · ")
}

// WorkflowSummary is the one-line workflow statement used by the console view.
func WorkflowSummary(workflow *records.Workflow, at time.Time) string {
	if workflow == nil {
		return "workflow not recorded"
	}
	parts := []string{DisplayWorkflow(workflow, at)}
	if workflow.Status == records.StatusSuspended && workflow.Suspension != nil {
		suspension := workflow.Suspension
		parts = append(parts, "reason "+string(suspension.Reason))
		if suspension.Question != "" {
			parts = append(parts, "question "+suspension.Question)
		}
		if suspension.Finding != "" {
			parts = append(parts, "finding "+suspension.Finding)
		}
		if suspension.Lease != nil {
			if len(suspension.Lease.Pending) > 0 {
				parts = append(parts, "pending "+strings.Join(suspension.Lease.Pending, ", "))
			}
			if suspension.Lease.HeldBy != "" {
				parts = append(parts, "held by "+suspension.Lease.HeldBy)
			}
			if suspension.Lease.ExpiresAt != "" {
				parts = append(parts, "expires "+suspension.Lease.ExpiresAt)
			}
			parts = appendLeaseQueueSummary(parts, suspension.Lease)
		}
		if suspension.Dependency != nil {
			parts = append(parts, "parked on "+workflowValue(suspension.Dependency.DependsOn, "not recorded"))
			parts = append(parts, "wake when "+workflowValue(suspension.Dependency.WakeWhen, "not recorded"))
		}
	}
	if workflow.Status == records.StatusTerminal && workflow.Terminal != nil {
		terminal := workflow.Terminal
		parts = append(parts, fmt.Sprintf("delivered %t", terminal.Delivered))
		if terminal.AuthorizedBy != "" {
			parts = append(parts, "authorized by "+terminal.AuthorizedBy)
		}
		if terminal.Reason != "" {
			parts = append(parts, "reason "+terminal.Reason)
		}
	}
	return strings.Join(parts, " · ")
}

func workflowValue(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

// leaseQueueLines renders the queue ticket attributes carried by a lease
// suspension, one labelled line per recorded attribute.
func leaseQueueLines(prefix string, lease *records.LeaseSuspension) []string {
	if lease == nil {
		return nil
	}
	if lease.TicketID == "" && lease.Position == 0 && lease.WaitersAhead == 0 && lease.TicketExpiresAt == "" {
		return nil
	}
	var lines []string
	if lease.TicketID != "" {
		lines = append(lines, prefix+"queue ticket "+lease.TicketID)
	} else {
		lines = append(lines, prefix+"queue ticket not recorded")
	}
	if lease.Position > 0 {
		lines = append(lines, prefix+fmt.Sprintf("queue position %d", lease.Position))
	}
	if lease.WaitersAhead > 0 {
		lines = append(lines, prefix+fmt.Sprintf("waiters ahead %d", lease.WaitersAhead))
	}
	if lease.TicketExpiresAt != "" {
		lines = append(lines, prefix+"ticket expires "+lease.TicketExpiresAt)
	}
	return lines
}

// appendLeaseQueueSummary adds the lease suspension's queue ticket attributes to
// a one-line summary.
func appendLeaseQueueSummary(parts []string, lease *records.LeaseSuspension) []string {
	if lease == nil {
		return parts
	}
	if lease.TicketID != "" {
		parts = append(parts, "queue ticket "+lease.TicketID)
	}
	if lease.Position > 0 {
		parts = append(parts, fmt.Sprintf("position %d", lease.Position))
	}
	if lease.WaitersAhead > 0 {
		parts = append(parts, fmt.Sprintf("waiters ahead %d", lease.WaitersAhead))
	}
	if lease.TicketExpiresAt != "" {
		parts = append(parts, "ticket expires "+lease.TicketExpiresAt)
	}
	return parts
}

// QueueSummary is the one-line queue statement used by the console view.
func QueueSummary(entry *records.PendingLease, at time.Time) string {
	if entry == nil {
		return "queue not recorded"
	}
	parts := []string{fmt.Sprintf("ticket %d", entry.Ticket)}
	if entry.Status == records.StatusQueued && entry.State == "" {
		parts = append(parts, "queued")
	} else {
		parts = append(parts, DisplayWorkflow(queueWorkflow(entry), at))
	}
	if entry.Suspension != nil {
		parts = append(parts, "reason "+string(entry.Suspension.Reason))
	}
	if entry.Suspension != nil && entry.Suspension.Dependency != nil {
		parts = append(parts, "parked on "+entry.Suspension.Dependency.DependsOn)
		parts = append(parts, "wake when "+entry.Suspension.Dependency.WakeWhen)
	}
	if entry.Suspension != nil && entry.Suspension.Lease != nil {
		if len(entry.Suspension.Lease.Pending) > 0 {
			parts = append(parts, "pending "+strings.Join(entry.Suspension.Lease.Pending, ", "))
		}
		if entry.Suspension.Lease.HeldBy != "" {
			parts = append(parts, "held by "+entry.Suspension.Lease.HeldBy)
		}
		parts = appendLeaseQueueSummary(parts, entry.Suspension.Lease)
	}
	if len(entry.RequiredResources) > 0 {
		parts = append(parts, "resources "+strings.Join(entry.RequiredResources, ", "))
	}
	if len(entry.Blockers) > 0 {
		parts = append(parts, "blocked by "+strings.Join(entry.Blockers, ", "))
	}
	if entry.Attempts > 0 {
		parts = append(parts, fmt.Sprintf("attempts %d", entry.Attempts))
	}
	return strings.Join(parts, " · ")
}

// QueueLines renders Eland's newest pending-launch row in the reader's terms.
// It states the recorded ticket, status and suspension or terminal attributes,
// then the resources and blockers the row names; it never computes a queue
// position the writer did not record.
func QueueLines(entry *records.PendingLease, at time.Time) []string {
	if entry == nil {
		return []string{"queue   not recorded"}
	}
	line := fmt.Sprintf("queue   ticket %d", entry.Ticket)
	if entry.Status == records.StatusQueued && entry.State == "" {
		line += " queued"
	} else {
		line += " " + DisplayWorkflow(queueWorkflow(entry), at)
	}
	if entry.Position > 0 {
		line += fmt.Sprintf(" position %d", entry.Position)
	}
	lines := []string{line}
	if entry.Issue != "" {
		lines = append(lines, "        issue "+entry.Issue)
	}
	if entry.State != "" {
		lines = append(lines, "        state "+entry.State)
		lines = append(lines, "        state kind "+string(entry.StateKind))
	}
	if entry.Suspension != nil {
		suspension := entry.Suspension
		lines = append(lines, "        reason "+string(suspension.Reason))
		lines = append(lines, "        since "+workflowValue(suspension.Since, "not recorded"))
		if suspension.Question != "" {
			lines = append(lines, "        question "+suspension.Question)
		}
		if suspension.Finding != "" {
			lines = append(lines, "        finding "+suspension.Finding)
		}
		if suspension.DecisionRef != "" {
			lines = append(lines, "        decision "+suspension.DecisionRef)
		}
		if suspension.Dependency != nil {
			lines = append(lines, "        parked on "+suspension.Dependency.DependsOn)
			lines = append(lines, "        wake when "+suspension.Dependency.WakeWhen)
		}
		if suspension.Lease != nil {
			if len(suspension.Lease.Pending) > 0 {
				lines = append(lines, "        pending lease "+strings.Join(suspension.Lease.Pending, ", "))
			}
			lines = append(lines, "        held by "+workflowValue(suspension.Lease.HeldBy, "not recorded"))
			lines = append(lines, "        expires "+workflowValue(suspension.Lease.ExpiresAt, "not recorded"))
			lines = append(lines, fmt.Sprintf("        retry count %d", suspension.Lease.RetryCount))
			lines = append(lines, leaseQueueLines("        ", suspension.Lease)...)
		}
	}
	if entry.Terminal != nil {
		terminal := entry.Terminal
		lines = append(lines, "        outcome "+string(terminal.Outcome))
		lines = append(lines, fmt.Sprintf("        delivered %t", terminal.Delivered))
		if terminal.AuthorizedBy != "" {
			lines = append(lines, "        authorized by "+terminal.AuthorizedBy)
		}
		if terminal.Reason != "" {
			lines = append(lines, "        reason "+terminal.Reason)
		}
		if terminal.DecidedAt != "" {
			lines = append(lines, "        decided at "+terminal.DecidedAt)
		}
	}
	if len(entry.RequiredResources) > 0 {
		lines = append(lines, "        resources "+strings.Join(entry.RequiredResources, ", "))
	}
	if len(entry.Blockers) > 0 {
		lines = append(lines, "        blocked by "+strings.Join(entry.Blockers, ", "))
	}
	if entry.Attempts > 0 {
		lines = append(lines, fmt.Sprintf("        attempts %d", entry.Attempts))
	}
	if entry.LastError != "" {
		lines = append(lines, "        error "+entry.LastError)
	}
	return lines
}

// queueWorkflow renders a queue row as the workflow record the display
// functions take. It copies only what the row recorded.
func queueWorkflow(entry *records.PendingLease) *records.Workflow {
	if entry == nil {
		return nil
	}
	return &records.Workflow{
		V: entry.Version, TS: entry.UpdatedAt, Issue: entry.Issue,
		State: entry.State, StateKind: entry.StateKind, Status: entry.Status,
		Suspension: entry.Suspension, Terminal: entry.Terminal,
	}
}

// LeaseLines renders the writer's lease snapshot in the reader's terms. A
// pending state names its keys and blockers; a held state names its id, keys and
// expiry; a none state says no lease is held. The reader adds no value the row
// did not carry.
func LeaseLines(lease *records.Lease) []string {
	if lease == nil {
		return []string{"lease   not recorded"}
	}
	switch lease.State {
	case records.LeaseNone:
		return []string{"lease   no lease held"}
	case records.LeaseHeld:
		line := "lease   held"
		if lease.LeaseID != "" {
			line += " id=" + lease.LeaseID
		}
		if len(lease.Keys) > 0 {
			line += " keys=" + strings.Join(lease.Keys, ",")
		}
		if lease.AcquiredAt != "" {
			line += " acquired=" + lease.AcquiredAt
		}
		if lease.ExpiresAt != "" {
			line += " expires=" + lease.ExpiresAt
		}
		return []string{line}
	case records.LeasePending:
		text := strings.Split(decide.LeasePendingText(lease), "\n")
		lines := []string{"lease   " + text[0]}
		for _, line := range text[1:] {
			lines = append(lines, "        "+line)
		}
		return lines
	default:
		return []string{"lease   refused: state " + string(lease.State) + " is not recognized"}
	}
}

// WriteJSON encodes a document.
func WriteJSON(w io.Writer, document any) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	return encoder.Encode(document)
}

// WriteLive prints the default fleet view: one line per live instance.
func WriteLive(w io.Writer, document Live) {
	fmt.Fprintf(w, "root %s at %s — %d live link(s), %d suspended (%d attention, %d waiting), %d succeeded, %d closed",
		document.Root, document.ReadAt, document.Links, document.Suspended, document.Attention, document.Waiting,
		document.Succeeded, document.Closed)
	if document.Stale > 0 {
		fmt.Fprintf(w, ", %d stale", document.Stale)
	}
	fmt.Fprintln(w)
	if len(document.Instances) == 0 {
		fmt.Fprintln(w, "no live or finished instances")
		return
	}
	at := displayInstant(document.ReadAt)
	fmt.Fprintf(w, "%-42s %-20s %-13s %-8s %-11s %s\n", "KEY", "WORKFLOW", "VERDICT", "IDLE", "STATE", "AGENT/STEP")
	var refusals []string
	for _, instance := range document.Instances {
		if instance.Error != "" {
			fmt.Fprintf(w, "%-42s %-9s %-8s %-11s %s\n", instance.Key, "?", "-", "-", instance.Error)
			continue
		}
		fmt.Fprintf(w, "%-42s %-20s %-13s %-8s %-11s %s/%s\n",
			instance.Key, DisplayWorkflow(instance.Workflow, at), DisplayVerdict(instance.Verdict),
			orDash(instance.Idle), orDash(instance.State), orDash(instance.Agent), orDash(instance.Step))
		if instance.Refusal != "" {
			refusals = append(refusals, instance.Key+": "+instance.Refusal)
		}
	}
	// A refusal is printed in full, never folded into the column.
	for _, refusal := range refusals {
		fmt.Fprintf(w, "\n%s\n", refusal)
	}
	// A lease row that exists but cannot be read is its own refusal. It does not
	// change the instance's verdict: the liveness row is still the writer's answer.
	for _, instance := range document.Instances {
		if instance.LeaseError != "" {
			fmt.Fprintf(w, "\n%s: lease refused: %s\n", instance.Key, instance.LeaseError)
		}
		if instance.Queue != nil {
			fmt.Fprintf(w, "\n%s: %s\n", instance.Key, QueueSummary(instance.Queue, at))
		}
		if instance.AttemptError != "" {
			fmt.Fprintf(w, "\n%s: attempt refused: %s\n", instance.Key, instance.AttemptError)
		} else if instance.Attempt != nil {
			fmt.Fprintf(w, "\n%s: %s\n", instance.Key, AttemptSummary(instance.Attempt, at))
		}
		if instance.WorkflowError != "" {
			fmt.Fprintf(w, "\n%s: workflow refused: %s\n", instance.Key, instance.WorkflowError)
		}
		if instance.Workflow != nil {
			fmt.Fprintf(w, "\n%s: %s\n", instance.Key, WorkflowSummary(instance.Workflow, at))
		}
	}
	if document.QueueError != "" {
		fmt.Fprintf(w, "\n_pendingLeases: unreadable: %s\n", document.QueueError)
	}
	// An instance that could not keep its own writes is reported separately: its
	// record is incomplete, so every verdict about it is provisional.
	var lost []string
	for _, instance := range document.Instances {
		if instance.LogFailures > 0 {
			lost = append(lost, fmt.Sprintf("%s could not write %d record(s)", instance.Key, instance.LogFailures))
		}
	}
	for _, line := range lost {
		fmt.Fprintf(w, "\nwarning: %s\n", line)
	}
}

// WriteShow prints one issue's leaf.
func WriteShow(w io.Writer, document Show) {
	at := displayInstant(document.ReadAt)
	fmt.Fprintf(w, "issue %s\n", document.Issue)
	fmt.Fprintf(w, "root  %s at %s\n", document.Root, document.ReadAt)
	if document.Queue != nil {
		for _, line := range QueueLines(document.Queue, at) {
			fmt.Fprintln(w, line)
		}
	}
	if document.QueueError != "" {
		fmt.Fprintf(w, "queue   refused: %s\n", document.QueueError)
	}
	if document.AttemptError != "" {
		fmt.Fprintf(w, "attempt refused: %s\n", document.AttemptError)
	}
	if document.Attempt != nil {
		fmt.Fprintln(w, AttemptSummary(document.Attempt, at))
	}
	if document.WorkflowError != "" {
		fmt.Fprintf(w, "workflow refused: %s\n", document.WorkflowError)
	}
	for _, line := range WorkflowLines(document.Workflow, at) {
		fmt.Fprintln(w, line)
	}
	if document.Escalation != nil {
		escalation := document.Escalation
		fmt.Fprintln(w, "escalation correlation "+escalation.CorrelationID)
		if escalation.Owner != "" {
			fmt.Fprintln(w, "           owner "+escalation.Owner)
		}
		fmt.Fprintln(w, "           decision "+escalation.Decision)
		fmt.Fprintln(w, "           question "+escalation.Question)
		if escalation.Reason != "" {
			fmt.Fprintln(w, "           reason "+escalation.Reason)
		}
		if escalation.Step != "" {
			fmt.Fprintln(w, "           step "+escalation.Step)
		}
		if escalation.At != "" {
			fmt.Fprintln(w, "           at "+escalation.At)
		}
		if document.EscalationRef != "" {
			fmt.Fprintln(w, "           record "+document.EscalationRef)
		}
	}
	if document.EscalationError != "" {
		fmt.Fprintf(w, "escalation refused: %s\n", document.EscalationError)
	}
	for _, line := range document.Arbiter {
		fmt.Fprintln(w, line)
	}
	if !document.Found {
		fmt.Fprintf(w, "leaf  (no data for this issue)\n")
		return
	}
	fmt.Fprintf(w, "leaf  %s\n", document.Leaf)
	if document.Via != nil {
		fmt.Fprintf(w, "via   @pointer %s → %s (umbrella %s)\n", document.Via.Issue, document.Via.Leaf, document.Via.Umbrella)
	}
	if decision := document.Decision; decision != nil {
		fmt.Fprintf(w, "verdict %s (%s)\n", DisplayVerdict(string(decision.Verdict)), decision.Reason)
		if decision.Error != "" {
			fmt.Fprintf(w, "error   %s\n", decision.Error)
		}
		if decision.Refusal != "" {
			fmt.Fprintf(w, "        %s\n", decision.Refusal)
		}
		if decision.Lease != nil {
			for _, line := range LeaseLines(decision.Lease) {
				fmt.Fprintln(w, line)
			}
		}
		if decision.LeaseError != "" {
			fmt.Fprintf(w, "        lease refused: %s\n", decision.LeaseError)
		}
	}
	if document.StateDir != "" {
		fmt.Fprintf(w, "local  stateDir=%s liveness=%s supervision=%s\n",
			document.StateDir, orDash(document.LivenessSource), orDash(document.SupervisionSource))
	}
	if document.TelemetryDir != "" {
		fmt.Fprintf(w, "telemetry %s\n", document.TelemetryDir)
	}
	if route := document.Route; route != nil {
		text := fmt.Sprintf("route  run=%s %s → %s (%s) seq=%d",
			orDash(route.Run), orDash(route.From), orDash(route.To), orDash(string(route.Outcome)), route.Seq)
		if route.Decision != "" {
			text += " decision=" + route.Decision
		}
		if route.Reason != "" {
			text += " reason=" + route.Reason
		}
		if route.Terminal {
			text += " terminal"
		}
		fmt.Fprintln(w, text)
	}
	if len(document.State) > 0 {
		fmt.Fprintf(w, "state  %d route transition(s), newest first\n", document.StateTotal)
		for _, row := range document.State {
			line := fmt.Sprintf("       run=%s seq=%d %s %s → %s outcome=%s",
				orDash(row.Run), row.Seq, decide.Clock(row.Timestamp()), orDash(row.From), orDash(row.To), orDash(string(row.Outcome)))
			if row.Decision != "" {
				line += " decision=" + row.Decision
			}
			if row.Reason != "" {
				line += " reason=" + row.Reason
			}
			if row.DurationMs > 0 {
				line += fmt.Sprintf(" durationMs=%d", row.DurationMs)
			}
			if row.Terminal {
				line += " terminal"
			}
			fmt.Fprintln(w, line)
		}
		if document.StateTotal > len(document.State) {
			fmt.Fprintf(w, "       … %d older\n", document.StateTotal-len(document.State))
		}
	}
	if document.Session != nil {
		session := document.Session
		fmt.Fprintf(w, "session %s", session.Kind)
		if issues := session.CoveredIssues(); len(issues) > 0 {
			fmt.Fprintf(w, " covers %s", strings.Join(issues, ", "))
		}
		if collections := session.CoveredCollections(); len(collections) > 0 {
			fmt.Fprintf(w, " (records %s)", strings.Join(collections, ", "))
		}
		if session.LiveKey != "" {
			fmt.Fprintf(w, " liveKey=%s", session.LiveKey)
		}
		if session.PID != 0 {
			fmt.Fprintf(w, " pid=%d", session.PID)
		}
		fmt.Fprintln(w)
		if session.Storage != nil {
			fmt.Fprintf(w, "       storage root=%s stateDir=%s\n",
				orDash(session.Storage.Root), orDash(session.Storage.StateDir))
		}
		if session.Kind == records.SessionStop {
			// How the instance ended, which the stop row records and a reader that
			// reads only kind would discard.
			fmt.Fprintf(w, "       ended %s exit=%d wall=%s treeKilled=%s logFailures=%d\n",
				orDash(session.Reason), session.ExitCode,
				(time.Duration(session.WallMs) * time.Millisecond).Truncate(time.Second),
				orDash(session.TreeKilled.String()), session.LogFailures)
		}
		if session.InstructionDigest != "" || len(session.EnvNames) > 0 {
			fmt.Fprintf(w, "       instructions=%s envNames=%s\n",
				orDash(short(session.InstructionDigest)), orDash(strings.Join(session.EnvNames, ",")))
		}
		if session.Step != "" || session.Instance != "" {
			// The leaf's liveness row may carry no attribution; the ready row does,
			// and it is where the step and instance are recorded.
			fmt.Fprintf(w, "       step=%s instance=%s run=%s\n",
				orDash(session.Step), orDash(session.Instance), orDash(session.Run))
		}
	}
	if decision := document.Decision; decision != nil {
		if decision.Model != "" {
			fmt.Fprintf(w, "model  %s\n", decision.Model)
		}
		if progress := decision.SinceStart; progress != nil {
			fmt.Fprintf(w, "progress reasoning=%d content=%d toolArgs=%d endedToolCalls=%d turns=%d frames=%d seq=%d\n",
				progress.ReasoningChars, progress.ContentChars, progress.ToolArgChars,
				progress.EndedToolCalls, progress.Turns, progress.Frames, decision.ProgressSeq)
		}
		if decision.Message != "" {
			fmt.Fprintf(w, "message %s\n", decision.Message)
		}
	}
	if document.Tools != nil {
		tools := document.Tools
		fmt.Fprintf(w, "tools  %s phase=%s callId=%s inputCharsSoFar=%d",
			orDash(tools.Tool), tools.Phase, orDash(tools.CallID), tools.InputCharsSoFar)
		if tools.Source != "" {
			fmt.Fprintf(w, " source=%s", tools.Source)
		}
		fmt.Fprintln(w)
		if tools.Status != "" || tools.DurationMs != 0 || tools.OutputBytes != 0 || tools.ExitText() != "" {
			fmt.Fprintf(w, "       status=%s durationMs=%d outputBytes=%d exit=%s truncated=%s\n",
				orDash(tools.Status), tools.DurationMs, tools.OutputBytes,
				orDash(tools.ExitText()), boolText(tools.Truncated))
		}
	}
	if document.Turn != nil {
		fmt.Fprintf(w, "turn   %s — %s\n", document.Turn.Outcome, document.Turn.Basis)
	}
	if document.Summary != nil {
		summary := document.Summary
		var parts []string
		if summary.Turn != 0 {
			parts = append(parts, fmt.Sprintf("turn=%d", summary.Turn))
		}
		if summary.Turns != 0 {
			parts = append(parts, fmt.Sprintf("turns=%d", summary.Turns))
		}
		if summary.ModelCalls != 0 {
			parts = append(parts, fmt.Sprintf("modelCalls=%d", summary.ModelCalls))
		}
		if summary.ToolCalls != 0 {
			parts = append(parts, fmt.Sprintf("toolCalls=%d", summary.ToolCalls))
		}
		if summary.LongestTurnMs != 0 {
			parts = append(parts, fmt.Sprintf("longestTurnMs=%d", summary.LongestTurnMs))
		}
		if summary.LongestGapMs != 0 {
			parts = append(parts, fmt.Sprintf("longestGapMs=%d", summary.LongestGapMs))
		}
		if summary.ReqID != "" {
			parts = append(parts, "reqId="+summary.ReqID)
		}
		chars := summary.Chars
		if chars != (records.Counts{}) {
			parts = append(parts, fmt.Sprintf("chars{reasoning %d, content %d, toolArgs %d}",
				chars.Reasoning, chars.Content, chars.ToolArgs))
		}
		if summary.Verdict != "" {
			parts = append(parts, "verdict="+string(summary.Verdict))
		}
		// Only what the writer recorded is printed: a field it did not write is
		// absent, not zero.
		fmt.Fprintf(w, "summary %s\n", strings.Join(parts, " "))
		if counts := summary.Tokens.Counts; len(counts) > 0 {
			fmt.Fprintf(w, "        tokens %s\n", pairs(counts))
		} else if summary.Tokens.Marker != "" {
			fmt.Fprintf(w, "        tokens %s\n", summary.Tokens.Marker)
		}
	}
	if liveness := document.Decision; liveness != nil && liveness.LogFailures > 0 {
		fmt.Fprintf(w, "lost   logFailures=%d — registrations this instance could not write\n", liveness.LogFailures)
	}
	if supervision := document.Supervision; supervision != nil {
		fmt.Fprintf(w, "process pid=%d alive=%t rss=%s cpu=%s openFiles=%d\n",
			supervision.PID, supervision.Alive != nil && *supervision.Alive,
			records.Mebibytes(supervision.RSSBytes), records.CPUTime(supervision.CPUTicks), supervision.OpenFiles)
		fmt.Fprintf(w, "        journal seq=%d age=%s\n",
			supervision.LastJournalSeq, (time.Duration(supervision.LastJournalAgeMs) * time.Millisecond).Truncate(time.Second))
		if supervision.Issue != "" || supervision.Run != "" {
			fmt.Fprintf(w, "        observes issue=%s run=%s step=%s instance=%s\n",
				orDash(supervision.Issue), orDash(supervision.Run),
				orDash(supervision.Step), orDash(supervision.Instance))
		}
	}
	switch {
	case len(document.Interventions) > 0:
		fmt.Fprintf(w, "tried  %d row(s):\n", len(document.Interventions))
		for _, attempt := range document.Interventions {
			fmt.Fprintf(w, "       %s  %-12s %-8s %-11s %s\n",
				decide.Clock(attempt.TS), attempt.Label(), attempt.Source, attempt.OutcomeText(), orDash(attempt.Reason))
		}
	case document.InterventionsRecorded:
		fmt.Fprintln(w, "tried  nothing — the collection exists and holds no attempt")
	default:
		fmt.Fprintln(w, "tried  not recorded — this leaf has no @interventions collection")
	}
}

// WriteQuestions prints every recorded question, escalation and response.
func WriteQuestions(w io.Writer, document Questions) {
	resolved := document.Resolved
	if resolved == 0 && document.Answered > 0 {
		// Preserve the pre-Resolved counter for callers that filled only Answered.
		resolved = document.Answered
	}
	fmt.Fprintf(w, "root %s at %s — %d question(s) pending, %d escalation(s) pending, %d decision(s) pending, %d resolved\n",
		document.Root, document.ReadAt, document.Open, document.Escalations, document.Decisions, resolved)
	if len(document.Rows) == 0 {
		fmt.Fprintln(w, "no questions recorded for the live rows")
		return
	}
	for index, row := range document.Rows {
		if index > 0 {
			fmt.Fprintln(w)
		}
		header := row.Status
		if header == "" {
			header = "unknown"
		}
		parts := []string{row.Issue}
		if row.Ticket > 0 {
			parts = append(parts, fmt.Sprintf("ticket %d", row.Ticket))
		}
		if row.Step != "" {
			parts = append(parts, "step "+row.Step)
		}
		if row.State != "" && row.State != row.Step {
			parts = append(parts, "state "+row.State)
		}
		if row.At != "" {
			parts = append(parts, "at "+row.At)
		}
		if row.Actor != "" {
			parts = append(parts, "actor "+row.Actor)
		}
		if row.Owner != "" {
			parts = append(parts, "owner "+row.Owner)
		}
		fmt.Fprintf(w, "%-9s %s\n", header, strings.Join(parts, " · "))
		writeQuestionField(w, "question", row.Question)
		writeQuestionField(w, "finding", row.Finding)
		writeQuestionField(w, "decision", row.Decision)
		writeQuestionField(w, "reason", row.Reason)
		writeQuestionField(w, "actor", row.Actor)
		switch {
		case row.Answer != "":
			label := "answer"
			if row.Decision == "revise" {
				label = "revise"
			}
			writeQuestionField(w, "response", label+": "+row.Answer)
		case row.Open || row.Status == "OPEN" || row.Status == "waiting" ||
			row.Status == "asked" || row.Status == "arbiter":
			writeQuestionField(w, "response", "not recorded")
		case row.Decision == "repair" || row.Decision == "disposition":
			writeQuestionField(w, "response", row.Decision+": "+row.Reason)
		}
		if len(row.Artifacts) > 0 {
			writeQuestionField(w, "artifacts", strings.Join(row.Artifacts, ", "))
		}
		writeQuestionField(w, "outcome", row.Outcome)
		writeQuestionField(w, "authorized", row.AuthorizedBy)
		writeQuestionField(w, "decided", row.DecidedAt)
		if row.QuestionRecord == "" && row.ResponseRecord == "" && row.DecisionRef == "" && row.DecisionFile == "" {
			writeQuestionField(w, "record", row.Record)
		} else {
			writeQuestionField(w, "questionRecord", row.QuestionRecord)
			writeQuestionField(w, "escalation", row.DecisionRef)
			writeQuestionField(w, "responseRecord", row.ResponseRecord)
			writeQuestionField(w, "decisionFile", row.DecisionFile)
		}
		writeQuestionField(w, "error", row.Error)
	}
}

func writeQuestionField(w io.Writer, name, value string) {
	if strings.TrimSpace(value) == "" {
		return
	}
	fmt.Fprintf(w, "          %-9s %s\n", name, value)
}

// WriteInterventions prints every attempt to correct a step.
//
// A failure is printed in full, because a failed intervention is the explanation
// for a stall that persisted and is indistinguishable from no attempt at all
// unless the reason is shown.
func WriteInterventions(w io.Writer, document Interventions) {
	fmt.Fprintf(w, "issue %s\n", document.Issue)
	fmt.Fprintf(w, "leaf  %s\n", document.Leaf)
	fmt.Fprintf(w, "root  %s at %s — %d row(s)\n", document.Root, document.ReadAt, document.Count)
	if len(document.Rows) == 0 {
		if !document.Recorded {
			fmt.Fprintln(w, "not recorded: this leaf has no @interventions collection, so nothing here says whether anything tried to help")
			return
		}
		fmt.Fprintln(w, "nothing tried to help: the collection exists and holds no attempt, so any refusal is about the agent")
		return
	}
	fmt.Fprintf(w, "%-13s %-14s %-9s %-12s %s\n", "AT", "KIND/ACTION", "SOURCE", "OUTCOME", "REASON")
	for _, attempt := range document.Rows {
		fmt.Fprintf(w, "%-13s %-14s %-9s %-12s %s\n",
			decide.Clock(attempt.TS), attempt.Label(), attempt.Source, attempt.OutcomeText(), orDash(attempt.Reason))
	}
	// The newest HELP row is the one the contract says a refusal must cite.
	// Lifecycle action rows may be newer, and a bounded list may omit an older
	// help row, so the document carries the answer computed over the whole
	// collection.
	newest := document.Newest
	if newest == nil {
		newest = records.NewestHelp(document.Rows)
	}
	if newest == nil {
		fmt.Fprintln(w, "\nnewest: no help attempt — the recorded rows are lifecycle actions, not nudges or wakes")
		return
	}
	fmt.Fprintf(w, "\nnewest: %s\n", decide.InterventionLine(decide.InterventionState{Recorded: true, Newest: newest}))
}

// WriteIndex prints an index table.
func WriteIndex(w io.Writer, document Index, headers []string) {
	fmt.Fprintf(w, "%s — %d row(s) at %s\n", document.Name, len(document.Rows), document.ReadAt)
	if len(document.Rows) == 0 {
		fmt.Fprintln(w, "(no rows)")
		return
	}
	fmt.Fprintln(w, strings.Join(headers, "\t"))
	for _, row := range document.Rows {
		fmt.Fprintln(w, strings.Join(row, "\t"))
	}
}

// WriteVerify prints the invariant report.
//
// Findings that decided the result and findings that could not be checked are
// printed in separate sections, because an invariant nobody could establish is
// information, not a pass and not a failure.
func WriteVerify(w io.Writer, document Verify) {
	fmt.Fprintf(w, "root %s at %s — %d leaf(leaves), worst %s\n",
		document.Root, document.ReadAt, document.Leaves, document.Worst)

	var decided, advisories []verify.Finding
	for _, finding := range document.Findings {
		if finding.Advisory {
			advisories = append(advisories, finding)
			continue
		}
		decided = append(decided, finding)
	}
	var fails, indeterminate int
	for _, finding := range decided {
		switch finding.Status {
		case verify.Fail:
			fails++
		case verify.Indeterminate:
			indeterminate++
		}
	}
	fmt.Fprintf(w, "%d checked: %d fail, %d indeterminate, %d pass\n\n",
		len(decided), fails, indeterminate, len(decided)-fails-indeterminate)
	for _, finding := range decided {
		leaf := finding.Leaf
		if leaf == "" {
			leaf = "(root)"
		}
		fmt.Fprintf(w, "%-11s %-28s %-42s %s\n", finding.Status, finding.Invariant, leaf, finding.Detail)
	}
	if len(advisories) > 0 {
		fmt.Fprintf(w, "\n%d not checkable by a reader (never counted as a pass):\n", len(advisories))
		for _, finding := range advisories {
			fmt.Fprintf(w, "%-11s %-28s %s\n", "advisory", finding.Invariant, finding.Detail)
		}
	}
}

// VerdictSummary renders a decision in one line, for `oribi check`.
func VerdictSummary(decision decide.Decision) string {
	return fmt.Sprintf("%s (%s)", decision.Verdict, decision.Reason)
}

func orDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}

// displayInstant parses a document's read instant for a time-relative display.
// A document whose stamp cannot be parsed is displayed at the process's current
// instant; the elapsed text is display-only, so this cannot change a status.
func displayInstant(stamp string) time.Time {
	at, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(stamp))
	if err != nil {
		return time.Now()
	}
	return at
}

// short trims a digest to its first twelve characters, enough to recognise.
func short(value string) string {
	if len(value) <= 12 {
		return value
	}
	return value[:12] + "…"
}

// boolText renders a nullable boolean, saying so when it was not recorded.
func boolText(value *bool) string {
	if value == nil {
		return "-"
	}
	if *value {
		return "true"
	}
	return "false"
}

// pairs renders a small string→number map in a stable order.
func pairs(values map[string]int64) string {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, fmt.Sprintf("%s=%d", name, values[name]))
	}
	return strings.Join(parts, " ")
}
