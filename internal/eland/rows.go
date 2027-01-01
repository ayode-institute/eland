// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import "time"

// Verdict is what Eland concludes from one instance's records. It is not a
// replacement for @liveness.verdict: it says how Eland read that verdict and the
// independent process record together.
type Verdict string

const (
	Healthy      Verdict = "healthy"
	Paused       Verdict = "paused"
	Stalled      Verdict = "stalled"
	Dead         Verdict = "dead"
	Unobservable Verdict = "unobservable"
)

// SessionStorage is the storage-v2 reference a ready @session row adds. Old
// leaves have no storage block; Eland then derives the state directory from
// --storage-root and the issue.
type SessionStorage struct {
	Root        string `json:"root,omitempty"`
	IssueDir    string `json:"issueDir,omitempty"`
	RunDir      string `json:"runDir,omitempty"`
	LogDir      string `json:"logDir,omitempty"`
	PlansDir    string `json:"plansDir,omitempty"`
	EvidenceDir string `json:"evidenceDir,omitempty"`
	StateDir    string `json:"stateDir,omitempty"`
}

// SessionRow is the part of a Klipspringer/Blesbok @session row Eland needs.
// The ready row is the one that carries readyFile; bound and stop rows do not.
type SessionRow struct {
	V         int             `json:"v"`
	TS        string          `json:"ts"`
	Issue     string          `json:"issue"`
	Run       string          `json:"run"`
	Host      string          `json:"host"`
	Step      string          `json:"step"`
	Instance  string          `json:"instance"`
	Agent     string          `json:"agent"`
	Kind      string          `json:"kind"`
	PID       int             `json:"pid,omitempty"`
	Leaf      string          `json:"leaf"`
	ReadyFile string          `json:"readyFile,omitempty"`
	LiveKey   string          `json:"liveKey,omitempty"`
	LiveLink  bool            `json:"liveLink"`
	Storage   *SessionStorage `json:"storage,omitempty"`
}

// ModelRef is the resolved provider/model/effort on a liveness row.
type ModelRef struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Effort   string `json:"effort,omitempty"`
}

// LivenessRow is the progress verdict Blesbok publishes every ten seconds.
type LivenessRow struct {
	V              int       `json:"v"`
	TS             string    `json:"ts"`
	Issue          string    `json:"issue"`
	Run            string    `json:"run"`
	Host           string    `json:"host"`
	Step           string    `json:"step"`
	Instance       string    `json:"instance"`
	Agent          string    `json:"agent"`
	PID            int       `json:"pid,omitempty"`
	SessionID      string    `json:"sessionId,omitempty"`
	State          string    `json:"state"`
	Verdict        string    `json:"verdict"`
	ProgressSeq    uint64    `json:"progressSeq"`
	LastProgressAt string    `json:"lastProgressAt"`
	Model          *ModelRef `json:"model,omitempty"`
	IdleMs         int64     `json:"idleMs"`
	LogFailures    int64     `json:"logFailures"`
}

// ProgressRow is Hartebeest's canonical semantic progress record at
// <stateDir>/progress.json. It counts changed artifacts, completed tool calls,
// completed turns and transitions; heartbeats and tool starts never advance it.
type ProgressRow struct {
	V                  int    `json:"v"`
	TS                 string `json:"ts"`
	Issue              string `json:"issue,omitempty"`
	Run                string `json:"run,omitempty"`
	Host               string `json:"host,omitempty"`
	Step               string `json:"step,omitempty"`
	State              string `json:"state,omitempty"`
	Instance           string `json:"instance,omitempty"`
	Agent              string `json:"agent,omitempty"`
	ProgressSeq        uint64 `json:"progressSeq"`
	LastProgressAt     string `json:"lastProgressAt"`
	LastProgressKind   string `json:"lastProgressKind,omitempty"`
	LastProgressDetail string `json:"lastProgressDetail,omitempty"`
	LastActivityAt     string `json:"lastActivityAt,omitempty"`
	OpenTool           string `json:"openTool,omitempty"`
	OpenToolStartedAt  string `json:"openToolStartedAt,omitempty"`
	OpenToolAgeMs      int64  `json:"openToolAgeMs,omitempty"`
	IdleTimeoutMs      int64  `json:"idleTimeoutMs,omitempty"`
	ToolTimeoutMs      int64  `json:"toolTimeoutMs,omitempty"`
	TimeoutAt          string `json:"timeoutAt,omitempty"`
	TimeoutReason      string `json:"timeoutReason,omitempty"`
	MaxDurationAt      string `json:"maxDurationAt,omitempty"`
}

// SupervisionRow is Klipspringer's independent process-table observation.
type SupervisionRow struct {
	V                int    `json:"v"`
	TS               string `json:"ts"`
	Issue            string `json:"issue"`
	Run              string `json:"run"`
	Host             string `json:"host"`
	Step             string `json:"step"`
	Instance         string `json:"instance"`
	Agent            string `json:"agent"`
	PID              int    `json:"pid"`
	Alive            bool   `json:"alive"`
	LastJournalSeq   int64  `json:"lastJournalSeq"`
	LastJournalAgeMs int64  `json:"lastJournalAgeMs"`
}

// InterventionRow is one Eland action, appended to <leaf>/@interventions.
// Action is what Eland did or observed; Outcome is how the wake ended.
type InterventionRow struct {
	V               int    `json:"v"`
	TS              string `json:"ts"`
	Issue           string `json:"issue"`
	Run             string `json:"run"`
	Host            string `json:"host"`
	Step            string `json:"step"`
	Instance        string `json:"instance"`
	Agent           string `json:"agent"`
	Action          string `json:"action"`
	Verdict         string `json:"verdict,omitempty"`
	IdleMs          int64  `json:"idleMs,omitempty"`
	LastProgressAt  string `json:"lastProgressAt,omitempty"`
	TargetRun       string `json:"targetRun,omitempty"`
	TargetHost      string `json:"targetHost,omitempty"`
	TargetPID       int    `json:"targetPid,omitempty"`
	ReadyFile       string `json:"readyFile,omitempty"`
	TargetSessionID string `json:"targetSessionId,omitempty"`
	Outcome         string `json:"outcome,omitempty"`
	Message         string `json:"message,omitempty"`
	WakeText        string `json:"wakeText,omitempty"`
	Reason          string `json:"reason,omitempty"`
	Source          string `json:"source,omitempty"`
	// Semantic progress and watchdog diagnostic fields, kept on the same
	// append-only intervention row for later analysis and tuning.
	ProgressSeq        uint64 `json:"progressSeq,omitempty"`
	LastProgressKind   string `json:"lastProgressKind,omitempty"`
	LastProgressDetail string `json:"lastProgressDetail,omitempty"`
	OpenTool           string `json:"openTool,omitempty"`
	OpenToolAgeMs      int64  `json:"openToolAgeMs,omitempty"`
	TimeoutAt          string `json:"timeoutAt,omitempty"`
	SuspendReason      string `json:"suspendReason,omitempty"`
	Ticket             uint64 `json:"ticket,omitempty"`
	StopOutcome        string `json:"stopOutcome,omitempty"`
}

// ControlRow is one append-only Sassaby @control state transition. The newest
// row for an instance is its authoritative control status.
type ControlRow struct {
	V               int                      `json:"v"`
	EventID         string                   `json:"eventId,omitempty"`
	TS              string                   `json:"ts"`
	Issue           string                   `json:"issue,omitempty"`
	Run             string                   `json:"run,omitempty"`
	Host            string                   `json:"host,omitempty"`
	Step            string                   `json:"step,omitempty"`
	Instance        string                   `json:"instance,omitempty"`
	Agent           string                   `json:"agent,omitempty"`
	Event           string                   `json:"event"`
	State           string                   `json:"state"`
	PreviousState   string                   `json:"previousState,omitempty"`
	PendingOn       []string                 `json:"pendingOn,omitempty"`
	ActiveRequests  int                      `json:"activeRequests"`
	ActiveToolCalls []ReportedActiveToolCall `json:"activeToolCalls,omitempty"`
	RequestID       string                   `json:"requestId,omitempty"`
	Source          string                   `json:"source,omitempty"`
	Reason          string                   `json:"reason,omitempty"`
}

// Version is the Eland release reported by the MCP handshake and list_state.
const Version = "0.5.0"

// formatInstant is the fleet's row timestamp form.
func formatInstant(at time.Time) string {
	return at.UTC().Format(time.RFC3339Nano)
}
